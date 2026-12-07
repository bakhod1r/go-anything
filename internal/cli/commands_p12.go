package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/bakhod1r/go-anything/internal/app"
	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/brand"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/obligations"
)

// repeated is a flag that may be given more than once.
type repeated []string

func (r *repeated) String() string     { return strings.Join(*r, ",") }
func (r *repeated) Set(v string) error { *r = append(*r, v); return nil }

type appFlags struct {
	cli, http, fresh, text          bool
	fixture, cases, start, requests string
	port, pace, status              int
	effects, db                     string
	effectEnv                       repeated
	id, unit, fn, argv, route       string
	stdout, body, jsonKey, ctype    string
}

func bindApp(fs *flag.FlagSet) any {
	f := &appFlags{}
	fs.BoolVar(&f.cli, "cli", false, "record: the original is a command-line program")
	fs.BoolVar(&f.http, "http", false, "record: the original is an HTTP server")
	fs.StringVar(&f.fixture, "fixture", "", "record: directory copied fresh for every case (default: the repo)")
	fs.StringVar(&f.cases, "cases", "", "record --cli: file with one case per line (arguments, or a JSON object)")
	fs.StringVar(&f.start, "start", "", "record --http: the command that starts the server (it gets PORT)")
	fs.IntVar(&f.port, "port", 0, "record --http: the port the server listens on (default: a free one)")
	fs.StringVar(&f.requests, "requests", "", "record --http: file with one JSON request per line")
	fs.BoolVar(&f.fresh, "fresh", false, "record --http: a fresh copy and a fresh server for every request")
	fs.IntVar(&f.pace, "pace", 0, "record --http: milliseconds to wait after each request")
	fs.StringVar(&f.effects, "effects", "", "record: effect sinks to run, comma separated: http, smtp")
	fs.Var(&f.effectEnv, "effect-env", "record: NAME=http-url or NAME=smtp-host, pointing the original at a sink (repeatable)")
	fs.StringVar(&f.db, "db-dump", "", "record: a command whose output is stored after each case")
	fs.StringVar(&f.id, "id", "", "wire: the route id (default unit.fn)")
	fs.StringVar(&f.unit, "unit", "", "wire: the unit directory name under go/")
	fs.StringVar(&f.fn, "fn", "", "wire: the exported function, as named in the original")
	fs.StringVar(&f.argv, "argv", "", `wire a CLI: the command line to match, such as "slug {}"`)
	fs.StringVar(&f.route, "route", "", `wire a server: the request to match, such as "GET /slug/{}"`)
	fs.StringVar(&f.stdout, "stdout", "", `wire a CLI: the output, {result} is the function's result (default "{result}\n")`)
	fs.StringVar(&f.body, "body", "", "wire a server: JSON body fields passed as arguments, comma separated")
	fs.StringVar(&f.jsonKey, "json-key", "", "wire a server: answer {key: result} as JSON")
	fs.BoolVar(&f.text, "text", false, "wire a server: answer the result as plain text")
	fs.StringVar(&f.ctype, "content-type", "", "wire a server: the Content-Type of the answer")
	fs.IntVar(&f.status, "status", 0, "wire a server: the status of the answer")
	return f
}

func (c *call) repoAudit(repo string) *audit.Log {
	return &audit.Log{Path: layout.AuditFile(repo), Now: c.env.now, Version: brand.Version}
}

const appUsage = "usage: app record|front-door|wire|replay|drift|lift <repo> [flags]"

func runApp(ctx context.Context, c *call) error {
	if len(c.args) != 2 {
		return usagef("%s", appUsage)
	}
	sub := c.args[0]
	repo, err := filepath.Abs(c.args[1])
	if err != nil {
		return err
	}
	f := c.opts.(*appFlags)
	lg := c.repoAudit(repo)
	ro := app.ReplayOptions{Repo: repo, Environ: c.env.environ(), Audit: lg}
	switch sub {
	case "record":
		return appRecord(ctx, c, f, repo, lg)
	case "front-door":
		bin, err := app.BuildFrontDoor(ctx, repo, false)
		if err != nil {
			return err
		}
		return c.say(map[string]string{"binary": bin}, "built %s\n", bin)
	case "wire":
		return appWire(ctx, c, f, repo, lg)
	case "replay":
		res, err := app.Replay(ctx, ro, false)
		if err != nil {
			return err
		}
		return c.replayReport(res)
	case "drift":
		res, err := app.Drift(ctx, ro)
		if err != nil {
			return err
		}
		return c.replayReport(res)
	case "lift":
		res, err := app.Lift(ctx, ro)
		if err != nil {
			if res != nil && res.Replay != nil {
				_ = c.replayReport(res.Replay)
			}
			if errors.Is(err, app.ErrLiftBlocked) {
				return c.verdict(err)
			}
			return err
		}
		return c.say(res, "lifted: %s replays %d of %d cases with no original reachable\n", res.Binary, res.Replay.Passed, res.Replay.Cases)
	}
	return usagef("unknown app command %q: %s", sub, appUsage)
}

func appRecord(ctx context.Context, c *call, f *appFlags, repo string, lg *audit.Log) error {
	kind := app.KindCLI
	switch {
	case f.cli == f.http:
		return usagef("app record needs exactly one of --cli and --http")
	case f.http:
		kind = app.KindHTTP
	}
	var effects []string
	for _, e := range strings.Split(f.effects, ",") {
		if e = strings.TrimSpace(e); e != "" {
			effects = append(effects, e)
		}
	}
	res, err := app.Record(ctx, app.RecordOptions{
		Repo: repo, Kind: kind, Cmd: c.rest, Start: f.start, Fixture: f.fixture, CasesFile: f.cases, RequestsFile: f.requests,
		Port: f.port, Fresh: f.fresh, PaceMS: f.pace, Effects: effects, EffectEnv: f.effectEnv, DBDump: f.db,
		Environ: c.env.environ(), Audit: lg,
	})
	if err != nil {
		return err
	}
	return c.say(res, "recorded %d %s cases into %s\n", res.Cases, res.Kind, res.Dir)
}

func appWire(ctx context.Context, c *call, f *appFlags, repo string, lg *audit.Log) error {
	if f.unit == "" || f.fn == "" {
		return usagef("app wire needs --unit and --fn")
	}
	var body []string
	for _, b := range strings.Split(f.body, ",") {
		if b = strings.TrimSpace(b); b != "" {
			body = append(body, b)
		}
	}
	res, err := app.Wire(ctx, app.WireOptions{
		Repo: repo, ID: f.id, Unit: f.unit, Fn: f.fn, CLI: f.argv, HTTP: f.route, Stdout: f.stdout, BodyFields: body,
		JSONKey: f.jsonKey, Text: f.text, ContentType: f.ctype, Status: f.status, Audit: lg,
	})
	if err != nil {
		if errors.Is(err, app.ErrNotGated) {
			return c.verdict(err)
		}
		return err
	}
	return c.say(res, "wired %s: %s.%s runs in Go (%d routes)\n", res.ID, res.Unit, res.Fn, res.Routes)
}

// verdict reports a refusal on stderr and returns it as a failed verdict (exit 1).
func (c *call) verdict(err error) error {
	_, _ = fmt.Fprintf(c.stderr, "%s: %v\n", brand.Command, err)
	return ErrVerdict
}

// say writes v as JSON, or the formatted text.
func (c *call) say(v any, format string, a ...any) error {
	if c.g.JSON {
		return writeJSON(c.stdout, v)
	}
	_, err := fmt.Fprintf(c.stdout, format, a...)
	return err
}

func (c *call) replayReport(res *app.ReplayResult) error {
	if c.g.JSON {
		if err := writeJSON(c.stdout, res); err != nil {
			return err
		}
	} else if err := writeReplayText(c.stdout, res); err != nil {
		return err
	}
	if res.Target == "original" {
		if len(res.Failures) > 0 {
			return ErrVerdict
		}
		return nil
	}
	if !res.OK() {
		return ErrVerdict
	}
	return nil
}

func writeReplayText(w io.Writer, r *app.ReplayResult) error {
	if r.Target == "original" {
		if _, err := fmt.Fprintf(w, "drift: %d of %d recorded cases no longer match the original\n", len(r.Failures), r.Cases); err != nil {
			return err
		}
	} else if _, err := fmt.Fprintf(w, "replay (%s): %d of %d cases match (%.0f%%), fallback %d of %d (%.0f%%)\n",
		r.Target, r.Passed, r.Cases, 100*float64(r.Passed)/float64(r.Cases), r.Fallbacks, r.Cases, 100*r.FallbackRate); err != nil {
		return err
	}
	for _, f := range r.Failures {
		if _, err := fmt.Fprintf(w, "  %s: %s\n", f.ID, strings.Join(f.Diffs, "; ")); err != nil {
			return err
		}
	}
	return nil
}

type obligationFlags struct {
	evidence, check bool
	reason          string
}

func bindObligations(fs *flag.FlagSet) any {
	f := &obligationFlags{}
	fs.BoolVar(&f.evidence, "evidence", false, "link each obligation to the recorded app cases that exercise it")
	fs.BoolVar(&f.check, "check", false, "exit 1 when an obligation is still open (implies --evidence)")
	fs.StringVar(&f.reason, "reason", "", "attest, waive: why (required)")
	return f
}

const obligationsUsage = "usage: obligations <repo> [--evidence] [--check] | obligations attest|waive <repo> <id> --reason <text>"

func runObligations(_ context.Context, c *call) error {
	f := c.opts.(*obligationFlags)
	if len(c.args) > 0 && (c.args[0] == "attest" || c.args[0] == "waive") {
		if len(c.args) != 3 {
			return usagef("%s", obligationsUsage)
		}
		status := map[string]string{"attest": obligations.StatusAttested, "waive": obligations.StatusWaived}[c.args[0]]
		repo, aerr := filepath.Abs(c.args[1])
		if aerr != nil {
			return aerr
		}
		adr, err := obligations.Resolve(repo, c.args[2], status, f.reason, c.repoAudit(repo))
		if err != nil {
			if errors.Is(err, obligations.ErrNoReason) || errors.Is(err, obligations.ErrBadStatus) {
				return usagef("%v: %s", err, obligationsUsage)
			}
			return err
		}
		return c.say(map[string]string{"id": c.args[2], "status": status, "adr": adr}, "%s %s: recorded in go/%s\n", status, c.args[2], adr)
	}
	if len(c.args) != 1 {
		return usagef("%s", obligationsUsage)
	}
	repo, err := filepath.Abs(c.args[0])
	if err != nil {
		return err
	}
	reg, err := obligations.Refresh(repo, f.evidence || f.check)
	if err != nil {
		return err
	}
	open := reg.Blocking()
	if c.g.JSON {
		if err := writeJSON(c.stdout, reg); err != nil {
			return err
		}
	} else {
		for _, o := range reg.Items {
			_, _ = fmt.Fprintf(c.stdout, "%-9s %-8s %-40s %s:%d", o.Status, o.Family, o.ID, o.File, o.Line)
			if len(o.Cases) > 0 {
				_, _ = fmt.Fprintf(c.stdout, "  cases %s", strings.Join(o.Cases, ","))
			}
			_, _ = fmt.Fprintln(c.stdout)
		}
		_, _ = fmt.Fprintf(c.stdout, "%d obligations, %d open\n", len(reg.Items), len(open))
	}
	if f.check && len(open) > 0 {
		return ErrVerdict
	}
	return nil
}
