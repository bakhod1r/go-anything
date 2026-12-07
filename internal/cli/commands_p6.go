package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/fuzz"
	"github.com/bakhod1r/go-anything/internal/goflow"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/profile"
)

type profileFlags struct{ top int }

func bindProfile(fs *flag.FlagSet) any {
	f := &profileFlags{}
	fs.IntVar(&f.top, "top", 10, "functions to print (text output)")
	return f
}

func runProfile(ctx context.Context, c *call) error {
	if len(c.args) != 1 || len(c.rest) == 0 {
		return usagef("usage: profile <repo> -- <workload command>")
	}
	rep, err := profile.Run(ctx, c.env.registry(), profile.Options{Repo: c.args[0], Cmd: c.rest, Lang: c.g.Lang})
	if err != nil {
		return err
	}
	if c.g.JSON {
		return writeJSON(c.stdout, rep)
	}
	return rep.WriteText(c.stdout, c.opts.(*profileFlags).top)
}

type goFlags struct {
	agent, unit, inputs, endState string
	rounds                        int
	acceptSlower, noEnable        bool
	pinClock                      bool
	jobs                          int
}

func bindGo(fs *flag.FlagSet) any {
	f := &goFlags{}
	fs.StringVar(&f.agent, "agent", "", "command that writes the port, run once per round; it gets GO_ANYTHING_TASK and GO_ANYTHING_UNIT_DIR")
	fs.IntVar(&f.rounds, "rounds", 1, "agent rounds before the flow gives up")
	fs.StringVar(&f.unit, "unit", "", "port this unit (repo-relative path) instead of the hottest one")
	fs.StringVar(&f.inputs, "inputs", "", "JSON-lines file of extra calls to record")
	fs.StringVar(&f.endState, "end-state", "replace", "replace, bindings or scaffold")
	fs.BoolVar(&f.acceptSlower, "accept-slower", false, "enable a port that bench finds slower (the user's call)")
	fs.BoolVar(&f.noEnable, "no-enable", false, "stop after the gate and bench; do not edit the original")
	fs.BoolVar(&f.pinClock, "pin-clock", false, "record with the clock and random numbers pinned")
	fs.IntVar(&f.jobs, "jobs", 0, "concurrent diff workers (default: number of CPUs)")
	return f
}

func runGo(ctx context.Context, c *call) error {
	repo := "."
	switch len(c.args) {
	case 0:
	case 1:
		repo = c.args[0]
	default:
		return usagef("usage: go [repo] [--agent cmd] [--rounds n] [--unit path] -- <workload command>")
	}
	f := c.opts.(*goFlags)
	switch f.endState {
	case "replace", "bindings", "scaffold":
	default:
		return usagef("--end-state %q must be replace, bindings or scaffold", f.endState)
	}
	lg := &audit.Log{Path: layout.AuditFile(repo), Now: c.env.now, Version: versionString()}
	res, err := goflow.Run(ctx, c.env.registry(), goflow.Options{
		Repo: repo, Workload: c.rest, Lang: c.g.Lang, Unit: f.unit, EndState: f.endState, Inputs: f.inputs, PinClock: f.pinClock,
		Agent: f.agent, Rounds: f.rounds, AcceptSlower: f.acceptSlower, NoEnable: f.noEnable,
		Environ: c.env.environ(), Jobs: f.jobs, Audit: lg,
	})
	if err != nil && res != nil && res.Stage == goflow.StageProfile && errors.Is(err, goflow.ErrNoWorkload) {
		return usagef("%v", err)
	}
	if res != nil {
		if werr := writeGo(c, res); werr != nil {
			return werr
		}
	}
	if err != nil {
		return err
	}
	if res.Failed {
		return ErrVerdict
	}
	return nil
}

func writeGo(c *call, res *goflow.Result) error {
	if c.g.JSON {
		return writeJSON(c.stdout, res)
	}
	var b strings.Builder
	if res.Profile != nil {
		fmt.Fprintf(&b, "profile: hottest unit is %s\n", res.Profile.Hottest)
	}
	if res.Unit != "" {
		fmt.Fprintf(&b, "unit: %s (%s)\n", res.Unit, res.UnitDir)
	}
	if res.Diff != nil {
		fmt.Fprintf(&b, "diff: %d/%d passed\n", res.Diff.Passed, res.Diff.Total)
	}
	if res.Gate != nil {
		verdict := "passed"
		if !res.Gate.Pass {
			verdict = "failed: " + strings.Join(res.Gate.Failed(), ", ")
		}
		fmt.Fprintf(&b, "gate: %s\n", verdict)
	}
	if res.Bench != nil {
		fmt.Fprintf(&b, "bench: %s\n", res.Bench.SummaryString)
	}
	if res.Rounds > 0 {
		fmt.Fprintf(&b, "agent rounds used: %d\n", res.Rounds)
	}
	if res.Task != "" {
		fmt.Fprintf(&b, "task: %s\n", res.Task)
	}
	for _, n := range res.Notes {
		fmt.Fprintf(&b, "note: %s\n", n)
	}
	if res.Done {
		fmt.Fprintf(&b, "stage: done\n")
	} else {
		fmt.Fprintf(&b, "stage: %s (stopped", res.Stage)
		if res.Reason != "" {
			fmt.Fprintf(&b, ": %s", res.Reason)
		}
		b.WriteString(")\n")
	}
	_, err := c.stdout.Write([]byte(b.String()))
	return err
}

type fuzzFlags struct {
	rounds  int
	seed    uint64
	save    bool
	sandbox string
}

func bindFuzz(fs *flag.FlagSet) any {
	f := &fuzzFlags{}
	fs.IntVar(&f.rounds, "rounds", fuzz.DefaultRounds, "fresh inputs per export")
	fs.Uint64Var(&f.seed, "seed", 1, "seed of the input generator")
	fs.BoolVar(&f.save, "save", false, "append mismatching inputs to cases.jsonl, with the original's answer")
	bindSandbox(fs, &f.sandbox)
	return f
}

func runFuzz(ctx context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: fuzz <unit-dir> [--rounds n] [--seed n] [--save]")
	}
	f := c.opts.(*fuzzFlags)
	lg, err := c.auditLog(c.args[0])
	if err != nil {
		return err
	}
	if ctx, err = c.withSandbox(ctx, "fuzz", f.sandbox, lg, c.args[0]); err != nil {
		return err
	}
	res, err := fuzz.Run(ctx, c.env.registry(), fuzz.Options{UnitDir: c.args[0], Rounds: f.rounds, Seed: f.seed, Save: f.save, Environ: c.env.environ(), Audit: lg})
	if err != nil {
		return err
	}
	if c.g.JSON {
		err = writeJSON(c.stdout, res)
	} else {
		err = res.WriteText(c.stdout)
	}
	if err != nil {
		return err
	}
	if !res.Pass {
		return ErrVerdict
	}
	return nil
}
