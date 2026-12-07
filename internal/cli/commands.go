package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/brand"
	"github.com/bakhod1r/go-anything/internal/doctor"
	"github.com/bakhod1r/go-anything/internal/layout"
)

// commands is the command table, in help order. Commands with a phase are
// planned and answer with a "not built yet" error.
func commands() []command {
	return []command{
		{name: "version", summary: "print the version", run: runVersion},
		{name: "help", summary: "list the commands", run: func(_ context.Context, c *call) error { return writeHelp(c.stdout, commands()) }},
		{name: "doctor", summary: "check runtimes and tools, with a fix for each gap", run: runDoctor},
		{name: "log", summary: "print events from go/audit.jsonl", run: runLog},
		{name: "analyze", summary: "rank the units of a repo for porting", bind: bindAnalyze, run: runAnalyze},
		{name: "bridge", summary: "create the Go package for one unit", bind: bindBridge, run: runBridge},
		{name: "refresh", summary: "regenerate files after a signature change", run: runRefresh},
		{name: "build", summary: "build a unit's package and worker", run: runBuild},
		{name: "map", summary: "list units, cases, last diff and staleness", run: runMap},
		{name: "record", summary: "record what the original does", bind: bindRecord, run: runRecord},
		{name: "diff", summary: "replay recorded cases against the port", bind: bindDiff, run: runDiff},
		{name: "gate", summary: "check the definition of done", bind: bindGate, run: runGate},
		{name: "selftest", summary: "plant wrong ports and check they are refused", run: runSelftest},
		{name: "rules", summary: "list or add corrected behavior kept by later ports", bind: bindRules, run: runRules},
		{name: "enable", summary: "switch the original's callers to Go", bind: bindEnable, run: runEnable},
		{name: "disable", summary: "switch callers back, byte for byte", run: runDisable},
		{name: "bench", summary: "time the original against Go on recorded cases", bind: bindBench, run: runBench},
		{name: "report", summary: "write REPORT.md and card.svg for a unit", run: runReport},
		{name: "profile", summary: "find hot functions under a real workload", bind: bindProfile, run: runProfile},
		{name: "go", summary: "profile, bridge, record, port, gate and enable in one flow", bind: bindGo, run: runGo},
		{name: "fuzz", summary: "feed fresh inputs to both sides", bind: bindFuzz, run: runFuzz},
		{name: "setup", summary: "install the skill and MCP entry for coding agents", bind: bindSetup, run: runSetup},
		{name: "mcp", summary: "serve the commands as MCP tools over stdio", bind: bindMCP, run: runMCP},
		{name: "app", summary: "port a whole CLI or HTTP server (record, front-door, wire, replay, drift, lift)", bind: bindApp, run: runApp},
		{name: "obligations", summary: "list what the original offers and what blocks lift", bind: bindObligations, run: runObligations},
	}
}

func runVersion(_ context.Context, c *call) error {
	if c.g.JSON {
		return writeJSON(c.stdout, map[string]string{
			"name": brand.Command, "version": brand.Version, "module": brand.Module, "go": runtime.Version(),
		})
	}
	_, err := fmt.Fprintf(c.stdout, "%s %s\n", brand.Command, brand.Version)
	return err
}

func runDoctor(ctx context.Context, c *call) error {
	if len(c.args) != 0 {
		return usagef("doctor takes no arguments")
	}
	items := doctor.Run(ctx, c.env.Doctor)
	if c.g.JSON {
		if err := writeJSON(c.stdout, items); err != nil {
			return err
		}
	} else {
		for _, it := range items {
			if it.Found {
				_, _ = fmt.Fprintf(c.stdout, "Found  %-11s %s  (%s)\n", it.Name, it.Version, it.Path)
				continue
			}
			_, _ = fmt.Fprintf(c.stdout, "Missing %-10s needed for %s\n  Fix: %s\n", it.Name, it.For, it.Fix)
		}
	}
	if doctor.MissingRequired(items) {
		return fmt.Errorf("a required tool is missing: %w", ErrEnvMissing)
	}
	return nil
}

func runLog(_ context.Context, c *call) error {
	if len(c.args) != 1 {
		return usagef("usage: log <repo>")
	}
	repo := c.args[0]
	if st, err := os.Stat(repo); err != nil || !st.IsDir() {
		return usagef("%s is not a directory", repo)
	}
	for e, err := range audit.Read(layout.AuditFile(repo)) {
		if err != nil {
			return err
		}
		if c.g.JSON {
			if err := writeJSON(c.stdout, e); err != nil {
				return err
			}
			continue
		}
		verdict := "ok  "
		if !e.Pass {
			verdict = "fail"
		}
		_, _ = fmt.Fprintf(c.stdout, "%s %-9s %-16s %s %s\n", e.TS, e.Cmd, e.Unit, verdict, e.Detail)
	}
	return nil
}

// writeJSON writes v as one compact JSON line.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
