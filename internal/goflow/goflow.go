package goflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bench"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/diff"
	"github.com/bakhod1r/go-anything/internal/enable"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/gate"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/process"
	"github.com/bakhod1r/go-anything/internal/profile"
	"github.com/bakhod1r/go-anything/internal/record"
	"github.com/bakhod1r/go-anything/internal/rules"
)

// Stage names where the flow is, or where it stopped.
type Stage string

// The stages, in order.
const (
	StageProfile Stage = "profile"
	StageBridge  Stage = "bridge"
	StageRecord  Stage = "record"
	StagePort    Stage = "port"
	StageGate    Stage = "gate"
	StageBench   Stage = "bench"
	StageEnable  Stage = "enable"
	StageDone    Stage = "done"
)

// TaskFile is the name of the hand-off file inside the unit directory.
const TaskFile = "TASK.md"

// Errors, matchable with errors.Is.
var (
	// ErrNoHotUnit reports a profile that found no file to port.
	ErrNoHotUnit = errors.New("the profile found no portable file in the repo")
	// ErrNoWorkload reports a run with neither a workload nor a unit.
	ErrNoWorkload = errors.New("give a workload after -- or a unit with --unit")
)

// Options configure Run.
type Options struct {
	Repo     string
	Workload []string // the command after --; profiles the repo
	Lang     string
	Unit     string // skip profiling and port this unit (repo-relative)
	EndState string // for bridge; empty means replace
	Inputs   string // record --inputs file
	PinClock bool   // record with the clock and random numbers pinned
	// Agent is a command line run for each round. It gets GO_ANYTHING_TASK,
	// GO_ANYTHING_UNIT_DIR, GO_ANYTHING_REPO and GO_ANYTHING_ROUND in its
	// environment, runs in the repo, and is expected to write the port.
	Agent        string
	Rounds       int // agent rounds; zero means 1
	AcceptSlower bool
	NoEnable     bool
	Environ      []string
	Jobs         int
	Audit        *audit.Log // nil skips the audit event
}

// Result says how far the flow got.
type Result struct {
	Stage   Stage           `json:"stage"`  // the stage reached, or the one that stopped the flow
	Done    bool            `json:"done"`   // every stage passed
	Failed  bool            `json:"failed"` // the flow stopped on a verdict, not on a missing port
	Reason  string          `json:"reason"` // why it stopped, empty when done
	Unit    string          `json:"unit"`   // repo-relative path of the unit
	UnitDir string          `json:"unit_dir"`
	Task    string          `json:"task,omitempty"` // TASK.md, when written
	Rounds  int             `json:"rounds"`         // agent rounds used
	Profile *profile.Report `json:"profile,omitempty"`
	Diff    *diff.Result    `json:"diff,omitempty"`
	Gate    *gate.Outcome   `json:"gate,omitempty"`
	Bench   *bench.Result   `json:"bench,omitempty"`
	Enable  *enable.Result  `json:"enable,omitempty"`
	Notes   []string        `json:"notes,omitempty"`
}

// Run executes the flow. A stop that needs the port (no agent, or the agent ran
// out of rounds) returns a Result and no error; a verdict that fails after the
// port is written has Failed set. Errors are things that went wrong.
func Run(ctx context.Context, reg *lang.Registry, o Options) (*Result, error) {
	repo, err := filepath.Abs(o.Repo)
	if err != nil {
		return nil, fmt.Errorf("go: %w", err)
	}
	res := &Result{Stage: StageProfile}
	f := &flow{reg: reg, o: o, repo: repo, res: res}
	if err := f.run(ctx); err != nil {
		return res, fmt.Errorf("go (%s): %w", res.Stage, err)
	}
	if o.Audit != nil {
		detail := "stopped at " + string(res.Stage)
		if res.Done {
			detail = "done"
		} else if res.Reason != "" {
			detail += ": " + res.Reason
		}
		if err := o.Audit.Append(audit.Event{Cmd: "go", Unit: res.Unit, Pass: res.Done, Detail: detail}); err != nil {
			return res, err
		}
	}
	return res, nil
}

type flow struct {
	reg  *lang.Registry
	o    Options
	repo string
	res  *Result
	log  []string // lines of feedback for TASK.md
}

func (f *flow) run(ctx context.Context) error {
	if err := f.profile(ctx); err != nil {
		return err
	}
	f.res.Stage = StageBridge
	if err := f.bridge(ctx); err != nil {
		return err
	}
	f.res.Stage = StageRecord
	if err := f.record(ctx); err != nil {
		return err
	}
	f.res.Stage = StagePort
	if ok, err := f.port(ctx); err != nil || !ok {
		return err
	}
	f.res.Stage = StageBench
	if ok, err := f.bench(ctx); err != nil || !ok {
		return err
	}
	f.res.Stage = StageEnable
	if err := f.enable(ctx); err != nil {
		return err
	}
	f.res.Stage, f.res.Done = StageDone, true
	return nil
}

func (f *flow) profile(ctx context.Context) error {
	if f.o.Unit != "" {
		f.res.Unit = filepath.ToSlash(filepath.Clean(f.o.Unit))
		return nil
	}
	if len(f.o.Workload) == 0 {
		return ErrNoWorkload
	}
	rep, err := profile.Run(ctx, f.reg, profile.Options{Repo: f.repo, Cmd: f.o.Workload, Lang: f.o.Lang})
	if err != nil {
		return err
	}
	f.res.Profile = rep
	if rep.Hottest == "" {
		return ErrNoHotUnit
	}
	f.res.Unit = rep.Hottest
	return nil
}

func (f *flow) bridge(ctx context.Context) error {
	f.res.UnitDir = layout.UnitDir(f.repo, layout.UnitName(f.res.Unit))
	if _, err := bridge.LoadManifest(f.res.UnitDir); err == nil {
		f.res.Notes = append(f.res.Notes, "already bridged: "+f.res.UnitDir)
		return nil
	} else if !errors.Is(err, bridge.ErrNotBridged) {
		return err
	}
	br, err := bridge.Bridge(ctx, f.reg, bridge.Options{Repo: f.repo, Unit: f.res.Unit, Lang: f.o.Lang, EndState: f.o.EndState})
	if err != nil {
		return err
	}
	f.res.UnitDir = br.UnitDir
	if f.o.Audit != nil {
		detail := fmt.Sprintf("%d exports, %d kept", len(br.Manifest.Exports), len(br.Manifest.Kept))
		if err := f.o.Audit.Append(audit.Event{Cmd: "bridge", Unit: filepath.Base(br.UnitDir), Pass: true, Detail: detail}); err != nil {
			return err
		}
	}
	return nil
}

// record records the unit unless a recording of the current original exists.
func (f *flow) record(ctx context.Context) error {
	m, err := bridge.LoadManifest(f.res.UnitDir)
	if err != nil {
		return err
	}
	l, err := f.reg.ByID(lang.ID(m.Lang))
	if err != nil {
		return err
	}
	fp, _, err := record.Fingerprint(ctx, l, f.repo, m.Unit)
	if err != nil {
		return err
	}
	if _, verr := cases.Verify(os.DirFS(f.res.UnitDir), fp); verr == nil && f.o.Inputs == "" {
		f.res.Notes = append(f.res.Notes, "recording is current: kept")
		return nil
	}
	_, err = record.Run(ctx, f.reg, record.Options{UnitDir: f.res.UnitDir, InputsFile: f.o.Inputs, PinClock: f.o.PinClock, Environ: f.o.Environ, Audit: f.o.Audit})
	return err
}

// verify runs diff and then the gate. It returns the stage that failed, or ""
// when both passed, and fills f.log with what the next author needs to read.
func (f *flow) verify(ctx context.Context) (Stage, error) {
	f.log = nil
	d, err := diff.Run(ctx, f.reg, diff.Options{UnitDir: f.res.UnitDir, Jobs: f.o.Jobs, Audit: f.o.Audit})
	switch {
	case errors.Is(err, bridge.ErrBuild):
		f.log = append(f.log, "The port does not build:", "", fence(err.Error()))
		f.res.Reason = "the port does not build"
		return StagePort, nil
	case err != nil:
		return StagePort, err
	}
	f.res.Diff = d
	if !d.Pass {
		var b bytes.Buffer
		_ = d.WriteText(&b)
		f.log = append(f.log, "diff failed:", "", fence(b.String()))
		f.res.Reason = fmt.Sprintf("diff passed %d of %d cases", d.Passed, d.Total)
		return StagePort, nil
	}
	g, err := gate.Run(ctx, f.reg, gate.Options{UnitDir: f.res.UnitDir, Jobs: f.o.Jobs, Environ: f.o.Environ, Audit: f.o.Audit})
	if err != nil {
		return StageGate, err
	}
	f.res.Gate = g
	if !g.Pass {
		var b bytes.Buffer
		_ = g.WriteText(&b)
		f.log = append(f.log, "gate failed:", "", fence(b.String()))
		f.res.Reason = "the gate failed: " + strings.Join(g.Failed(), ", ")
		return StageGate, nil
	}
	f.res.Reason = ""
	return "", nil
}

// port makes the port pass diff and gate, asking the agent for it when it can.
// It returns false when the flow has to stop here.
func (f *flow) port(ctx context.Context) (bool, error) {
	agent, err := SplitCommand(f.o.Agent)
	if err != nil {
		return false, fmt.Errorf("--agent: %w", err)
	}
	rounds := max(f.o.Rounds, 1)
	for round := 0; ; round++ {
		failed, err := f.verify(ctx)
		if err != nil {
			return false, err
		}
		if failed == "" {
			return true, nil
		}
		f.res.Stage = failed
		task, werr := f.writeTask(ctx)
		if werr != nil {
			return false, werr
		}
		f.res.Task = task
		if len(agent) == 0 {
			f.res.Failed = failed == StageGate
			f.res.Notes = append(f.res.Notes, "write the port, then run `go-anything go` again")
			return false, nil
		}
		if round >= rounds {
			f.res.Failed = true
			f.res.Notes = append(f.res.Notes, fmt.Sprintf("the agent used %d round(s) and the port still fails", rounds))
			return false, nil
		}
		f.res.Rounds = round + 1
		if err := f.runAgent(ctx, agent, round+1); err != nil {
			return false, err
		}
		f.res.Stage = StagePort
	}
}

func (f *flow) runAgent(ctx context.Context, agent []string, round int) error {
	env := append([]string(nil), f.o.Environ...)
	env = append(env,
		"GO_ANYTHING_TASK="+f.res.Task,
		"GO_ANYTHING_UNIT_DIR="+f.res.UnitDir,
		"GO_ANYTHING_REPO="+f.repo,
		"GO_ANYTHING_ROUND="+strconv.Itoa(round),
	)
	_, err := process.Run(ctx, process.Spec{Name: agent[0], Args: agent[1:], Dir: f.repo, Env: env})
	if err != nil {
		var ee *process.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("agent exited with code %d: %s", ee.Code, strings.TrimSpace(ee.Stderr))
		}
		return fmt.Errorf("run agent: %w", err)
	}
	return nil
}

// bench times the port and refuses a slower one unless the user accepted it.
func (f *flow) bench(ctx context.Context) (bool, error) {
	b, err := bench.Run(ctx, f.reg, bench.Options{UnitDir: f.res.UnitDir, Audit: f.o.Audit})
	if err != nil {
		return false, err
	}
	f.res.Bench = b
	if b.Verdict == bench.Slower && !f.o.AcceptSlower {
		f.res.Failed = true
		f.res.Reason = "the port is slower than the original: " + b.Advice
		f.res.Notes = append(f.res.Notes, "pass --accept-slower to enable it anyway (your call)")
		return false, nil
	}
	return true, nil
}

func (f *flow) enable(ctx context.Context) error {
	if f.o.NoEnable {
		f.res.Notes = append(f.res.Notes, "not enabled (--no-enable): run `go-anything enable "+f.res.UnitDir+"`")
		return nil
	}
	on, err := enable.Enabled(f.res.UnitDir)
	if err != nil {
		return err
	}
	if on {
		f.res.Notes = append(f.res.Notes, "already enabled")
		return nil
	}
	r, err := enable.Enable(ctx, enable.Options{UnitDir: f.res.UnitDir, Audit: f.o.Audit})
	if err != nil {
		return err
	}
	f.res.Enable = r
	return nil
}

// writeTask writes TASK.md for the port stage and returns its path.
func (f *flow) writeTask(_ context.Context) (string, error) {
	m, err := bridge.LoadManifest(f.res.UnitDir)
	if err != nil {
		return "", err
	}
	list, err := rules.List(f.repo)
	if err != nil {
		return "", err
	}
	unit := filepath.ToSlash(f.res.UnitDir)
	var b strings.Builder
	fmt.Fprintf(&b, "# Port task: %s\n\n", m.Unit)
	fmt.Fprintf(&b, "Port `%s` (%s) to Go in `%s/port.go`. Add Go tests in `%s/port_test.go`.\n", m.Unit, m.Lang, unit, unit)
	b.WriteString("The recording in `cases.jsonl` is what the original did. Make the port do the same.\n\n")
	b.WriteString("## Exports\n\n| Go function | Original | Parameters | Returns |\n|---|---|---|---|\n")
	for _, e := range m.Exports {
		var ps []string
		for _, p := range e.Params {
			ps = append(ps, p.Name+": "+p.Hint)
		}
		fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s |\n", e.GoName, e.FullName(), strings.Join(ps, ", "), e.ReturnsHint)
	}
	if len(m.Kept) > 0 {
		b.WriteString("\n## Kept in the original (do not port)\n\n")
		for _, k := range m.Kept {
			fmt.Fprintf(&b, "- `%s`: %s\n", k.Name, k.Reason)
		}
	}
	if len(list) > 0 {
		b.WriteString("\n## Rules every port keeps\n\n")
		for _, r := range list {
			fmt.Fprintf(&b, "- %s\n", r)
		}
	}
	b.WriteString("\n## How to work\n\n")
	fmt.Fprintf(&b, "1. Edit only `%s/port.go` and `%s/port_test.go`.\n", unit, unit)
	fmt.Fprintf(&b, "2. Run `go-anything diff %s` until every case passes. Fix the port, never the recording.\n", unit)
	fmt.Fprintf(&b, "3. Run `go-anything gate %s`. Do not loosen a verdict; if you think a difference is intended, stop and ask.\n", unit)
	b.WriteString("4. Read the language notes of the go-anything skill (`languages/` for this language) for the traps.\n")
	if len(f.log) > 0 {
		b.WriteString("\n## Latest result\n\n")
		b.WriteString(strings.Join(f.log, "\n"))
		b.WriteString("\n")
	}
	path := filepath.Join(f.res.UnitDir, TaskFile)
	if err := fsutil.WriteFileAtomic(path, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func fence(s string) string { return "```\n" + strings.TrimRight(s, "\n") + "\n```" }
