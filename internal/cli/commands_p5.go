package cli

import (
	"context"
	"flag"
	"fmt"

	"github.com/bakhod1r/go-anything/internal/bench"
	"github.com/bakhod1r/go-anything/internal/enable"
	"github.com/bakhod1r/go-anything/internal/report"
)

type enableFlags struct {
	force  bool
	bridge string
}

func bindEnable(fs *flag.FlagSet) any {
	f := &enableFlags{}
	fs.BoolVar(&f.force, "force", false, "enable without a passing gate (audited; the user's call)")
	fs.StringVar(&f.bridge, "bridge", "", "Rust only: cgo (default) or subprocess")
	return f
}

func runEnable(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: enable <unit-dir> [--force]")
	}
	lg, err := c.auditLog(c.args[0])
	if err != nil {
		return err
	}
	res, err := enable.Enable(ctx, enable.Options{UnitDir: c.args[0], Force: c.opts.(*enableFlags).force, Bridge: c.opts.(*enableFlags).bridge, Audit: lg})
	if err != nil {
		return err
	}
	if c.g.JSON {
		return writeJSON(c.stdout, res)
	}
	_, _ = fmt.Fprintf(c.stdout, "enabled %s: %s now calls the Go port through %s\n", res.Unit, res.Files[0], res.Shim)
	if res.Forced {
		_, _ = fmt.Fprintln(c.stdout, "forced past the gate; the audit log says so")
	}
	_, err = fmt.Fprintln(c.stdout, "modes: GO_ANYTHING_MODE=go (default) | shadow | original; remove with `go-anything disable "+c.args[0]+"`")
	return err
}

func runDisable(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: disable <unit-dir>")
	}
	lg, err := c.auditLog(c.args[0])
	if err != nil {
		return err
	}
	res, err := enable.Disable(ctx, enable.Options{UnitDir: c.args[0], Audit: lg})
	if err != nil {
		return err
	}
	if c.g.JSON {
		return writeJSON(c.stdout, res)
	}
	msg := "restored byte for byte"
	if !res.Restored {
		msg = "block removed"
	}
	_, _ = fmt.Fprintf(c.stdout, "disabled %s: %s %s\n", res.Unit, res.Files[0], msg)
	for _, n := range res.Notes {
		_, _ = fmt.Fprintf(c.stdout, "  note: %s\n", n)
	}
	return nil
}

type benchFlags struct {
	passes  int
	sandbox string
}

func bindBench(fs *flag.FlagSet) any {
	f := &benchFlags{}
	fs.IntVar(&f.passes, "passes", bench.DefaultPasses, "timed passes over the recorded cases")
	bindSandbox(fs, &f.sandbox)
	return f
}

func runBench(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: bench <unit-dir> [--passes n]")
	}
	lg, err := c.auditLog(c.args[0])
	if err != nil {
		return err
	}
	if ctx, err = c.withSandbox(ctx, "bench", c.opts.(*benchFlags).sandbox, lg, c.args[0]); err != nil {
		return err
	}
	res, err := bench.Run(ctx, c.env.registry(), bench.Options{UnitDir: c.args[0], Passes: c.opts.(*benchFlags).passes, Audit: lg})
	if err != nil {
		return err
	}
	if c.g.JSON {
		return writeJSON(c.stdout, res)
	}
	return res.WriteText(c.stdout)
}

func runReport(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: report <unit-dir>")
	}
	lg, err := c.auditLog(c.args[0])
	if err != nil {
		return err
	}
	res, err := report.Run(ctx, report.Options{UnitDir: c.args[0], Audit: lg})
	if err != nil {
		return err
	}
	if c.g.JSON {
		return writeJSON(c.stdout, res)
	}
	_, err = fmt.Fprintf(c.stdout, "wrote %s and %s\n", res.Markdown, res.Card)
	return err
}
