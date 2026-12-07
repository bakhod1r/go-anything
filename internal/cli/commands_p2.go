package cli

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"
	"time"

	"github.com/bakhod1r/go-anything/internal/analyze"
	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/brand"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/diff"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/record"
)

// auditLog returns the audit log of the repo that owns unitDir.
func (c *call) auditLog(unitDir string) (*audit.Log, error) {
	m, err := bridge.LoadManifest(unitDir)
	if err != nil {
		return nil, err
	}
	repo := filepath.Clean(filepath.Join(unitDir, filepath.FromSlash(m.Repo)))
	return &audit.Log{Path: layout.AuditFile(repo), Now: c.env.now, Version: brand.Version}, nil
}

func auditPath(repo string) string { return layout.AuditFile(repo) }

func versionString() string { return brand.Version }

type analyzeFlags struct{ out string }

func bindAnalyze(fs *flag.FlagSet) any {
	f := &analyzeFlags{}
	fs.StringVar(&f.out, "o", "", "write the plan to this file")
	return f
}

func runAnalyze(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: analyze <repo> [-o plan.md] [--json]")
	}
	f := c.opts.(*analyzeFlags)
	rep, err := analyze.Analyze(ctx, c.env.registry(), c.args[0])
	if err != nil {
		return err
	}
	var data []byte
	if c.g.JSON {
		if data, err = rep.JSON(); err != nil {
			return err
		}
	} else {
		data = []byte(rep.Markdown())
	}
	if f.out != "" {
		if xerr := fsutil.WriteFileAtomic(f.out, data, 0o644); xerr != nil {
			return xerr
		}
		_, err = fmt.Fprintf(c.stdout, "wrote %s\n", f.out)
		return err
	}
	_, err = c.stdout.Write(data)
	return err
}

type bridgeFlags struct{ endState string }

func bindBridge(fs *flag.FlagSet) any {
	f := &bridgeFlags{}
	fs.StringVar(&f.endState, "end-state", "replace", "replace, bindings or scaffold")
	return f
}

func runBridge(ctx context.Context, c *call) error {
	if len(c.args) != 2 {
		return usagef("usage: bridge <repo> <unit> --end-state replace|bindings|scaffold")
	}
	f := c.opts.(*bridgeFlags)
	switch f.endState {
	case "replace", "bindings", "scaffold":
	default:
		return usagef("--end-state %q must be replace, bindings or scaffold", f.endState)
	}
	res, err := bridge.Bridge(ctx, c.env.registry(), bridge.Options{Repo: c.args[0], Unit: c.args[1], Lang: c.g.Lang, EndState: f.endState})
	if err != nil {
		return err
	}
	if lg, err := c.auditLog(res.UnitDir); err == nil {
		_ = lg.Append(audit.Event{Cmd: "bridge", Unit: filepath.Base(res.UnitDir), Pass: true, Detail: fmt.Sprintf("%d exports, %d kept", len(res.Manifest.Exports), len(res.Manifest.Kept))})
	}
	if c.g.JSON {
		return writeJSON(c.stdout, map[string]any{"unit_dir": res.UnitDir, "manifest": res.Manifest})
	}
	_, _ = fmt.Fprintf(c.stdout, "bridged %s into %s: %d exports, %d kept\n", res.Manifest.Unit, res.UnitDir, len(res.Manifest.Exports), len(res.Manifest.Kept))
	for _, k := range res.Manifest.Kept {
		_, _ = fmt.Fprintf(c.stdout, "  kept %s: %s\n", k.Name, k.Reason)
	}
	return nil
}

func runRefresh(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: refresh <unit-dir>")
	}
	res, err := bridge.Refresh(ctx, c.env.registry(), c.args[0])
	if err != nil {
		return err
	}
	if c.g.JSON {
		return writeJSON(c.stdout, map[string]any{"unit_dir": res.UnitDir, "notes": res.Notes})
	}
	_, _ = fmt.Fprintf(c.stdout, "refreshed %s: %d exports, %d kept\n", res.UnitDir, len(res.Manifest.Exports), len(res.Manifest.Kept))
	for _, n := range res.Notes {
		_, _ = fmt.Fprintf(c.stdout, "  todo: %s\n", n)
	}
	return nil
}

func runBuild(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: build <unit-dir>")
	}
	bin, err := bridge.Build(ctx, c.args[0])
	if err != nil {
		return err
	}
	if c.g.JSON {
		return writeJSON(c.stdout, map[string]string{"worker": bin})
	}
	_, err = fmt.Fprintf(c.stdout, "built %s\n", bin)
	return err
}

func runMap(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: map <repo>")
	}
	entries, err := analyze.MapUnits(ctx, c.env.registry(), c.args[0])
	if err != nil {
		return err
	}
	if c.g.JSON {
		return writeJSON(c.stdout, entries)
	}
	return analyze.WriteMap(c.stdout, entries)
}

type recordFlags struct {
	inputs, build            string
	fromTests                bool
	messages, ignoreKeyOrder bool
	pinClock, allowLarge     bool
	tolerance                float64
	maxCases, allowDropped   int
	timeout                  time.Duration
	sandbox                  string
	exclude                  repeated
}

func bindRecord(fs *flag.FlagSet) any {
	f := &recordFlags{}
	fs.StringVar(&f.inputs, "inputs", "", "JSON-lines file of extra calls: {\"fn\":...,\"args\":[...]}")
	fs.BoolVar(&f.fromTests, "from-tests", false, "add the calls a test command makes (give it after --) as cases")
	fs.StringVar(&f.build, "build", "", "command that compiles the original before recording (java and kotlin: mvn -q compile, ...)")
	fs.BoolVar(&f.messages, "messages", false, "compare error messages as well as error types")
	fs.Float64Var(&f.tolerance, "float-tolerance", 0, "match floats within this relative tolerance")
	fs.BoolVar(&f.allowLarge, "allow-large-tolerance", false, "allow a tolerance above 1e-6")
	fs.BoolVar(&f.ignoreKeyOrder, "ignore-key-order", false, "treat objects with the same entries as equal")
	fs.BoolVar(&f.pinClock, "pin-clock", false, "pin the clock and random numbers of the original")
	fs.IntVar(&f.maxCases, "max-cases", 0, "cases per export (default 256)")
	fs.IntVar(&f.allowDropped, "allow-dropped", 0, "inputs that may be dropped without failing")
	fs.DurationVar(&f.timeout, "timeout", 0, "time limit for one pass over the inputs")
	fs.Var(&f.exclude, "exclude", "leave an export out of the recording (repeatable; the gate says it has no cases)")
	bindSandbox(fs, &f.sandbox)
	return f
}

func runRecord(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: record <unit-dir> [--inputs f.jsonl] [--messages] [--float-tolerance t] [--ignore-key-order] [--pin-clock] [--max-cases n] [--allow-dropped n] [--from-tests -- <test command>]")
	}
	f := c.opts.(*recordFlags)
	switch {
	case f.fromTests && len(c.rest) == 0:
		return usagef("--from-tests needs the test command after --, for example: record <unit-dir> --from-tests -- node --test")
	case !f.fromTests && len(c.rest) > 0:
		return usagef("a command after -- is only used with --from-tests")
	}
	lg, err := c.auditLog(c.args[0])
	if err != nil {
		return err
	}
	if ctx, err = c.withSandbox(ctx, "record", f.sandbox, lg, c.args[0]); err != nil {
		return err
	}
	o := record.Options{
		UnitDir: c.args[0], InputsFile: f.inputs, Messages: f.messages, AllowLarge: f.allowLarge,
		IgnoreKeyOrder: f.ignoreKeyOrder, PinClock: f.pinClock, MaxCases: f.maxCases,
		AllowDropped: f.allowDropped, Environ: c.env.environ(), Timeout: f.timeout, Build: f.build, Audit: lg, Exclude: f.exclude,
	}
	if f.fromTests {
		o.FromTests = c.rest
	}
	if f.tolerance != 0 {
		o.FloatTolerance = &f.tolerance
	}
	st, err := record.Run(ctx, c.env.registry(), o)
	if err != nil {
		return err
	}
	if c.g.JSON {
		return writeJSON(c.stdout, st)
	}
	_, _ = fmt.Fprintf(c.stdout, "recorded %d cases (%d generated, %d given, %d from tests) from %d files\n", st.Cases, st.Generated, st.Given, st.Tests, st.Files)
	if st.Dropped > 0 || st.Nondeterministic > 0 {
		_, _ = fmt.Fprintf(c.stdout, "dropped %d inputs, %d nondeterministic\n", st.Dropped, st.Nondeterministic)
	}
	for _, r := range st.DropReasons {
		_, _ = fmt.Fprintf(c.stdout, "  dropped: %s\n", r)
	}
	return nil
}

type diffFlags struct {
	redact  bool
	jobs    int
	timeout time.Duration
	noBuild bool
}

func bindDiff(fs *flag.FlagSet) any {
	f := &diffFlags{}
	fs.BoolVar(&f.redact, "redact", false, "show only the type, length and hash of differing text")
	fs.IntVar(&f.jobs, "jobs", 0, "concurrent workers (default: number of CPUs)")
	fs.DurationVar(&f.timeout, "timeout", 0, "time limit for one call (default 10s)")
	fs.BoolVar(&f.noBuild, "no-build", false, "use the worker binary as it is")
	return f
}

func runDiff(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: diff <unit-dir> [--json] [--redact]")
	}
	f := c.opts.(*diffFlags)
	lg, err := c.auditLog(c.args[0])
	if err != nil {
		return err
	}
	res, err := diff.Run(ctx, c.env.registry(), diff.Options{UnitDir: c.args[0], Jobs: f.jobs, Timeout: f.timeout, Redact: f.redact, NoBuild: f.noBuild, Audit: lg})
	if err != nil {
		return err
	}
	if c.g.JSON {
		if err := writeJSON(c.stdout, res); err != nil {
			return err
		}
	} else if err := res.WriteText(c.stdout); err != nil {
		return err
	}
	if !res.Pass {
		return ErrVerdict
	}
	return nil
}
