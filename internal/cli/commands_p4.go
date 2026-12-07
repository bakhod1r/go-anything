package cli

import (
	"context"
	"flag"
	"fmt"
	"os/exec"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/gate"
	"github.com/bakhod1r/go-anything/internal/rules"
	"github.com/bakhod1r/go-anything/internal/selftest"
)

type gateFlags struct {
	acceptKnown, acceptSmaller bool
	acceptSize                 bool
	acceptDropped, jobs        int
	timeout                    time.Duration
}

func bindGate(fs *flag.FlagSet) any {
	f := &gateFlags{}
	fs.BoolVar(&f.acceptKnown, "accept-known-diffs", false, "accept the listed known differences (the user's call)")
	fs.IntVar(&f.acceptDropped, "accept-dropped", 0, "accept this many dropped inputs (the user's call)")
	fs.BoolVar(&f.acceptSmaller, "accept-smaller-tests", false, "accept a smaller test suite (the user's call)")
	fs.BoolVar(&f.acceptSize, "accept-size", false, "waive the size limit: the port may be larger than 3x the original (the user's call)")
	fs.IntVar(&f.jobs, "jobs", 0, "concurrent diff workers (default: number of CPUs)")
	fs.DurationVar(&f.timeout, "timeout", 0, "time limit for one call (default 10s)")
	return f
}

func runGate(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: gate <unit-dir> [--accept-known-diffs] [--accept-dropped N] [--accept-smaller-tests]")
	}
	f := c.opts.(*gateFlags)
	lg, err := c.auditLog(c.args[0])
	if err != nil {
		return err
	}
	out, err := gate.Run(ctx, c.env.registry(), gate.Options{
		UnitDir: c.args[0], AcceptKnownDiffs: f.acceptKnown, AcceptDropped: f.acceptDropped, AcceptSmallerTests: f.acceptSmaller, AcceptSize: f.acceptSize,
		Jobs: f.jobs, Timeout: f.timeout, Environ: c.env.environ(), Audit: lg,
	})
	if err != nil {
		return err
	}
	if c.g.JSON {
		err = writeJSON(c.stdout, out)
	} else {
		err = out.WriteText(c.stdout)
	}
	if err != nil {
		return err
	}
	if !out.Pass {
		return ErrVerdict
	}
	return nil
}

func runSelftest(ctx context.Context, c *call) error {
	if len(c.args) != 0 {
		return usagef("selftest takes no arguments")
	}
	rep, err := selftest.Run(ctx, c.env.registry(), selftest.Options{Lang: c.g.Lang, Environ: c.env.environ(), LookPath: exec.LookPath})
	if err != nil {
		return err
	}
	if c.g.JSON {
		err = writeJSON(c.stdout, rep)
	} else {
		err = rep.WriteText(c.stdout)
	}
	if err != nil {
		return err
	}
	if !rep.OK {
		return ErrVerdict
	}
	return nil
}

type rulesFlags struct{ add string }

func bindRules(fs *flag.FlagSet) any {
	f := &rulesFlags{}
	fs.StringVar(&f.add, "add", "", "append a rule")
	return f
}

func runRules(_ context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: rules <repo> [--add \"rule\"]")
	}
	f := c.opts.(*rulesFlags)
	repo := c.args[0]
	if f.add != "" {
		added, err := rules.Add(repo, f.add)
		if err != nil {
			return err
		}
		if added {
			lg := audit.Log{Path: auditPath(repo), Now: c.env.now, Version: versionString()}
			if aerr := lg.Append(audit.Event{Cmd: "rules", Pass: true, Detail: "added: " + f.add}); aerr != nil {
				return aerr
			}
		}
		if !c.g.JSON {
			msg := "added"
			if !added {
				msg = "already listed"
			}
			_, err = fmt.Fprintf(c.stdout, "%s: %s\n", msg, f.add)
			return err
		}
	}
	list, err := rules.List(repo)
	if err != nil {
		return err
	}
	if c.g.JSON {
		if list == nil {
			list = []string{}
		}
		return writeJSON(c.stdout, list)
	}
	if f.add != "" {
		return nil
	}
	for _, r := range list {
		if _, err := fmt.Fprintf(c.stdout, "- %s\n", r); err != nil {
			return err
		}
	}
	return nil
}
