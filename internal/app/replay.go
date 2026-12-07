package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/obligations"
)

// Failure is one case that did not match.
type Failure struct {
	ID    string   `json:"id"`
	Diffs []string `json:"diffs"`
}

// ReplayResult is the outcome of replaying a recording.
type ReplayResult struct {
	Target       string    `json:"target"` // front-door, lifted or original
	Cases        int       `json:"cases"`
	Passed       int       `json:"passed"`
	Failures     []Failure `json:"failures,omitempty"`
	Fallbacks    int       `json:"fallbacks"`
	FallbackRate float64   `json:"fallback_rate"`
}

// OK reports whether every case matched.
func (r *ReplayResult) OK() bool { return r.Cases > 0 && r.Passed == r.Cases }

// ReplayOptions configure Replay, Drift and Lift.
type ReplayOptions struct {
	Repo    string
	Environ []string
	Audit   *audit.Log
}

func inputsOf(cs []Case) []Case {
	out := make([]Case, len(cs))
	for i, c := range cs {
		out[i] = Case{Format: CaseFormat, Kind: c.Kind, Args: c.Args, Stdin: c.Stdin, Env: c.Env, Request: c.Request}
	}
	return out
}

func compareAll(ids []string, want, got []Case) ([]Failure, int) {
	var fails []Failure
	passed := 0
	for i := range want {
		if d := Differences(want[i], got[i]); len(d) > 0 {
			fails = append(fails, Failure{ID: ids[i], Diffs: d})
			continue
		}
		passed++
	}
	return fails, passed
}

func countLines(path string) (int, error) {
	f, err := os.Open(path) //nolint:gosec // our own log
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 8<<20)
	for sc.Scan() {
		n++
	}
	return n, sc.Err()
}

func (o ReplayOptions) load() (*Config, []string, []Case, error) {
	cfg, err := ReadConfig(o.Repo)
	if err != nil {
		return nil, nil, nil, err
	}
	ids, cs, err := ReadCases(o.Repo)
	if err != nil {
		return nil, nil, nil, err
	}
	return cfg, ids, cs, nil
}

// Replay runs the front-door (or, when lifted, the lifted program with no original reachable)
// over the recorded inputs and compares every case with the recording.
func Replay(ctx context.Context, o ReplayOptions, lifted bool) (*ReplayResult, error) {
	cfg, ids, want, err := o.load()
	if err != nil {
		return nil, err
	}
	bin, name := BinPath(o.Repo), "front-door"
	t := Target{}
	if lifted {
		bin, name = LiftedBinPath(o.Repo), "lifted"
	}
	if _, err = os.Stat(bin); err != nil {
		return nil, fmt.Errorf("%s is not built: run `go-anything app front-door` first", filepath.Base(bin))
	}
	logPath := FallbacksPath(o.Repo)
	if err = os.WriteFile(logPath, nil, 0o644); err != nil {
		return nil, fmt.Errorf("fallback log: %w", err)
	}
	t.Cmd = []string{bin}
	t.Env = []string{"GO_ANYTHING_FALLBACK_LOG=" + logPath}
	if lifted {
		empty, merr := os.MkdirTemp("", "go-anything-nopath-")
		if merr != nil {
			return nil, merr
		}
		defer func() { _ = os.RemoveAll(empty) }()
		t.Path = empty
		t.Env = append(t.Env, "GO_ANYTHING_NO_ORIGINAL=1")
	}
	r := &Runner{Repo: o.Repo, Cfg: cfg, Environ: o.Environ}
	got, err := r.Run(ctx, inputsOf(want), t)
	if err != nil {
		return nil, err
	}
	res := &ReplayResult{Target: name, Cases: len(want)}
	res.Failures, res.Passed = compareAll(ids, want, got)
	if res.Fallbacks, err = countLines(logPath); err != nil {
		return nil, err
	}
	res.FallbackRate = float64(res.Fallbacks) / float64(res.Cases)
	o.audit("app replay", res.OK(), fmt.Sprintf("%s: %d/%d cases, %d fallbacks", name, res.Passed, res.Cases, res.Fallbacks))
	return res, nil
}

// Drift runs the original again over the recorded inputs and compares it with the recording.
func Drift(ctx context.Context, o ReplayOptions) (*ReplayResult, error) {
	cfg, ids, want, err := o.load()
	if err != nil {
		return nil, err
	}
	r := &Runner{Repo: o.Repo, Cfg: cfg, Environ: o.Environ}
	got, err := r.Run(ctx, inputsOf(want), Target{Cmd: cfg.Cmd})
	if err != nil {
		return nil, err
	}
	res := &ReplayResult{Target: "original", Cases: len(want)}
	res.Failures, res.Passed = compareAll(ids, want, got)
	o.audit("app drift", len(res.Failures) == 0, fmt.Sprintf("%d of %d cases drifted", len(res.Failures), res.Cases))
	return res, nil
}

// ErrLiftBlocked reports a lift that a precondition stopped.
var ErrLiftBlocked = errors.New("lift is blocked")

// LiftResult is the outcome of a lift.
type LiftResult struct {
	Binary string        `json:"binary"`
	Replay *ReplayResult `json:"replay"`
}

// Lift builds the program without any way to run the original and replays the recording against
// it with the original unavailable. It requires a full, fallback-free replay of the front-door and
// no open obligation.
func Lift(ctx context.Context, o ReplayOptions) (*LiftResult, error) {
	pre, err := Replay(ctx, o, false)
	if err != nil {
		return nil, err
	}
	switch {
	case !pre.OK():
		return nil, fmt.Errorf("%w: the front-door replays %d of %d cases", ErrLiftBlocked, pre.Passed, pre.Cases)
	case pre.Fallbacks > 0:
		return nil, fmt.Errorf("%w: %d of %d cases still fall back to the original (wire more routes)", ErrLiftBlocked, pre.Fallbacks, pre.Cases)
	}
	reg, err := obligations.Refresh(o.Repo, true)
	if err != nil {
		return nil, err
	}
	if open := reg.Blocking(); len(open) > 0 {
		return nil, fmt.Errorf("%w: %d obligations are open, first %s (run `go-anything obligations --check`)", ErrLiftBlocked, len(open), open[0].ID)
	}
	bin, err := BuildFrontDoor(ctx, o.Repo, true)
	if err != nil {
		return nil, err
	}
	res, err := Replay(ctx, o, true)
	if err != nil {
		return nil, err
	}
	if !res.OK() {
		return &LiftResult{Binary: bin, Replay: res}, fmt.Errorf("%w: the lifted program replays %d of %d cases", ErrLiftBlocked, res.Passed, res.Cases)
	}
	o.audit("app lift", true, fmt.Sprintf("lifted %s: %d cases replay with the original unavailable", filepath.Base(bin), res.Cases))
	return &LiftResult{Binary: bin, Replay: res}, nil
}

func (o ReplayOptions) audit(cmd string, pass bool, detail string) {
	if o.Audit != nil {
		_ = o.Audit.Append(audit.Event{Cmd: cmd, Unit: "app", Pass: pass, Detail: detail})
	}
}
