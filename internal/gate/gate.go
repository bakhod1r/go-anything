package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/diff"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/process"
	"github.com/bakhod1r/go-anything/internal/record"
	"github.com/bakhod1r/go-anything/internal/worker"
)

// StateFile is the name of the gate state file in a unit directory.
const StateFile = "gate-state.json"

// StateFormat is the format tag of gate-state.json.
const StateFormat = "go-anything/gate-state@1"

// The check names, in run order.
const (
	CheckRecording = "recording"
	CheckBuild     = "build"
	CheckGofmt     = "gofmt"
	CheckVet       = "vet"
	CheckTests     = "tests"
	CheckStubs     = "stubs"
	CheckUnsafe    = "unsafe"
	CheckLiterals  = "literals"
	CheckPanics    = "panics"
	CheckErrors    = "errors"
	CheckSize      = "size"
	CheckAPI       = "api"
	CheckBehavior  = "behavior"
	CheckKnown     = "known diffs"
	CheckSpawns    = "spawns"
	CheckOverflow  = "overflow"
)

// CheckNames lists every check in run order.
func CheckNames() []string {
	return []string{CheckRecording, CheckBuild, CheckGofmt, CheckVet, CheckTests, CheckStubs, CheckUnsafe,
		CheckLiterals, CheckPanics, CheckErrors, CheckSize, CheckAPI, CheckBehavior, CheckKnown, CheckSpawns, CheckOverflow}
}

// Options configure Run.
type Options struct {
	UnitDir string
	// Loosening flags. They are the user's word, never a default.
	AcceptKnownDiffs   bool
	AcceptDropped      int
	AcceptSmallerTests bool
	AcceptSize         bool          // waive the size limit: the owner decided the port may be larger
	Jobs               int           // diff workers; zero means GOMAXPROCS
	Timeout            time.Duration // per worker call; zero means the worker default
	Environ            []string      // environment for go commands; nil means the process environment
	LookPath           func(string) (string, error)
	Audit              *audit.Log // nil skips the audit event
}

// Check is the result of one check.
type Check struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Skipped bool   `json:"skipped,omitempty"` // not run because an earlier check made it meaningless
	Detail  string `json:"detail"`
	Fix     string `json:"fix,omitempty"`
}

// Outcome is the verdict of one gate run.
type Outcome struct {
	Unit       string   `json:"unit"`
	Pass       bool     `json:"pass"`
	Loosening  string   `json:"loosening,omitempty"`
	Checks     []Check  `json:"checks"`
	Notes      []string `json:"notes,omitempty"`
	PortSHA    string   `json:"port_sha"`
	CasesHash  string   `json:"cases_hash,omitempty"`
	TestCount  int      `json:"tests"`
	AssertSeen int      `json:"asserts"`
}

// State is gate-state.json: what the last passing gate saw.
type State struct {
	Format    string `json:"format"`
	PortSHA   string `json:"port_sha"`
	CasesHash string `json:"cases_hash"`
	Tests     int    `json:"tests"`
	Asserts   int    `json:"asserts"`
}

// Failed returns the names of the checks that failed (not the skipped ones).
func (o *Outcome) Failed() []string {
	var out []string
	for _, c := range o.Checks {
		if !c.OK && !c.Skipped {
			out = append(out, c.Name)
		}
	}
	return out
}

// Check returns the named check.
func (o *Outcome) Check(name string) (Check, bool) {
	for _, c := range o.Checks {
		if c.Name == name {
			return c, true
		}
	}
	return Check{}, false
}

// ReadState reads gate-state.json. A missing file returns ok == false.
func ReadState(unitDir string) (State, bool, error) {
	data, err := os.ReadFile(filepath.Join(unitDir, StateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, fmt.Errorf("read %s: %w", StateFile, err)
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, false, fmt.Errorf("parse %s: %w", StateFile, err)
	}
	if s.Format != StateFormat {
		return State{}, false, fmt.Errorf("%s has format %q, want %q", StateFile, s.Format, StateFormat)
	}
	return s, true, nil
}

// run holds what the checks share.
type run struct {
	o        Options
	unitDir  string
	goDir    string
	name     string
	repo     string
	m        *manifest.Manifest
	lang     lang.Language
	origSrc  string
	portDirs portFiles
	env      []string
	rec      *recorded // nil when the recording is not usable
	workerOK bool
	out      *Outcome
}

// Run checks the unit in o.UnitDir.
func Run(ctx context.Context, reg *lang.Registry, o Options) (*Outcome, error) {
	unitDir, err := filepath.Abs(o.UnitDir)
	if err != nil {
		return nil, fmt.Errorf("gate: %w", err)
	}
	name := filepath.Base(unitDir)
	out, err := runUnit(ctx, reg, unitDir, name, o)
	if err != nil {
		return nil, fmt.Errorf("gate %s: %w", name, err)
	}
	return out, nil
}

func runUnit(ctx context.Context, reg *lang.Registry, unitDir, name string, o Options) (*Outcome, error) {
	m, err := bridge.LoadManifest(unitDir)
	if err != nil {
		return nil, err
	}
	l, err := reg.ByID(lang.ID(m.Lang))
	if err != nil {
		return nil, err
	}
	repo := filepath.Clean(filepath.Join(unitDir, filepath.FromSlash(m.Repo)))
	orig, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(m.Unit)))
	if err != nil {
		return nil, fmt.Errorf("read the original: %w", err)
	}
	env := o.Environ
	if env == nil {
		env = os.Environ()
	}
	env = append(slices.Clone(env), "CGO_ENABLED=0", "GOFLAGS=-buildvcs=false", "GOWORK=off")
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	r := &run{o: o, unitDir: unitDir, goDir: filepath.Dir(unitDir), name: name, repo: repo, m: m, lang: l, origSrc: string(orig), env: env,
		out: &Outcome{Unit: name, Loosening: looseningLine(o)}}
	if r.portDirs, err = findPortFiles(unitDir); err != nil {
		return nil, err
	}
	if r.out.PortSHA, err = diff.PortSHA(unitDir); err != nil {
		return nil, err
	}

	r.checkRecording(ctx)
	r.checkBuild(ctx)
	r.checkGofmt()
	r.checkVet(ctx)
	r.checkTests(ctx)
	r.checkStubs()
	r.checkUnsafe()
	r.checkLiterals()
	r.checkPanics()
	r.checkErrors()
	r.checkSize()
	r.checkAPI(ctx)
	r.checkBehaviorAndKnown(ctx)
	r.checkSpawns()
	r.checkOverflow()
	r.notes()

	r.out.Pass = len(r.out.Failed()) == 0 && !slices.ContainsFunc(r.out.Checks, func(c Check) bool { return c.Skipped })
	if r.out.Pass {
		st := State{Format: StateFormat, PortSHA: r.out.PortSHA, CasesHash: r.out.CasesHash, Tests: r.out.TestCount, Asserts: r.out.AssertSeen}
		data, merr := json.MarshalIndent(st, "", "  ")
		if merr != nil {
			return nil, merr
		}
		if werr := fsutil.WriteFileAtomic(filepath.Join(unitDir, StateFile), append(data, '\n'), 0o644); werr != nil {
			return nil, werr
		}
	}
	if o.Audit != nil {
		detail := fmt.Sprintf("%d/%d checks passed", countOK(r.out.Checks), len(r.out.Checks))
		if f := r.out.Failed(); len(f) > 0 {
			detail += "; failed: " + strings.Join(f, ", ")
		}
		if r.out.Loosening != "" {
			detail += "; " + r.out.Loosening
		}
		ev := audit.Event{Cmd: "gate", Unit: name, Pass: r.out.Pass, Detail: detail, PortSHA: r.out.PortSHA, CasesHash: r.out.CasesHash}
		if aerr := o.Audit.Append(ev); aerr != nil {
			return nil, aerr
		}
	}
	return r.out, nil
}

func countOK(cs []Check) int {
	n := 0
	for _, c := range cs {
		if c.OK {
			n++
		}
	}
	return n
}

func looseningLine(o Options) string {
	var parts []string
	if o.AcceptKnownDiffs {
		parts = append(parts, "--accept-known-diffs")
	}
	if o.AcceptDropped > 0 {
		parts = append(parts, fmt.Sprintf("--accept-dropped %d", o.AcceptDropped))
	}
	if o.AcceptSmallerTests {
		parts = append(parts, "--accept-smaller-tests")
	}
	if o.AcceptSize {
		parts = append(parts, "--accept-size")
	}
	if len(parts) == 0 {
		return ""
	}
	return "gate loosened: " + strings.Join(parts, ", ")
}

func (r *run) add(name string, ok bool, detail, fix string) {
	r.out.Checks = append(r.out.Checks, Check{Name: name, OK: ok, Detail: detail, Fix: fix})
}

func (r *run) pass(name, detail string) { r.add(name, true, detail, "") }

func (r *run) fail(name, detail, fix string) { r.add(name, false, detail, fix) }

func (r *run) skip(name, why string) {
	r.out.Checks = append(r.out.Checks, Check{Name: name, Skipped: true, Detail: "not run: " + why})
}

func (r *run) unitArg() string { return filepath.ToSlash(r.unitDir) }

// checkRecording verifies the recording and reads its facts.
func (r *run) checkRecording(ctx context.Context) {
	fp, _, err := record.Fingerprint(ctx, r.lang, r.repo, r.m.Unit)
	if err != nil {
		r.fail(CheckRecording, err.Error(), "fix the original so it can be scanned, then record again")
		return
	}
	ver, err := cases.Verify(os.DirFS(r.unitDir), fp)
	if err != nil {
		r.fail(CheckRecording, err.Error(), "run `go-anything record "+r.unitArg()+"`")
		return
	}
	r.out.CasesHash = ver.RecordedFrom.CasesHash
	rec, err := readRecorded(r.unitDir)
	if err != nil {
		r.fail(CheckRecording, err.Error(), "run `go-anything record "+r.unitArg()+"`")
		return
	}
	var missing []string
	excluded := map[string]bool{}
	for _, n := range ver.RecordedFrom.Excluded {
		excluded[n] = true
	}
	for _, n := range r.m.ExportNames() {
		if rec.perFn[n] == 0 && !excluded[n] {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		r.fail(CheckRecording, "no recorded case for export "+strings.Join(missing, ", "), "record again with inputs for it (--inputs), or pin the clock if it is random (--pin-clock)")
		return
	}
	dropped := ver.RecordedFrom.Dropped + ver.RecordedFrom.Nondeterministic
	if dropped > r.o.AcceptDropped {
		r.fail(CheckRecording, fmt.Sprintf("%d inputs were dropped or nondeterministic and %d are accepted", dropped, r.o.AcceptDropped),
			DroppedFix(dropped))
		return
	}
	r.rec = rec
	detail := fmt.Sprintf("%d cases, recording matches the original", ver.Total)
	if dropped > 0 {
		detail += fmt.Sprintf(" (%d dropped, accepted)", dropped)
	}
	if len(excluded) > 0 {
		detail += fmt.Sprintf(" (excluded on purpose, no cases: %s)", strings.Join(ver.RecordedFrom.Excluded, ", "))
	}
	r.pass(CheckRecording, detail)
}

func (r *run) goCmd(ctx context.Context, args ...string) (stdout, stderr []byte, err error) {
	return runGo(ctx, r.goDir, r.env, args...)
}

func (r *run) checkBuild(ctx context.Context) {
	_, stderr, err := r.goCmd(ctx, "build", "./"+r.name+"/...")
	if err != nil {
		r.fail(CheckBuild, "go build failed: "+lastLines(string(stderr), err, 8), "fix the compile errors in port.go")
		return
	}
	r.pass(CheckBuild, "go build ./"+r.name+"/... succeeded")
}

func (r *run) checkVet(ctx context.Context) {
	_, stderr, err := r.goCmd(ctx, "vet", "./"+r.name+"/...")
	if err != nil {
		r.fail(CheckVet, "go vet: "+lastLines(string(stderr), err, 8), "fix what go vet reports")
		return
	}
	detail := "go vet is clean"
	if sc, lerr := r.o.LookPath("staticcheck"); lerr != nil {
		r.out.Notes = append(r.out.Notes, "staticcheck is not on PATH: only go vet ran (install it with `go install honnef.co/go/tools/cmd/staticcheck@latest`)")
	} else {
		stdout, stderr, serr := runProgram(ctx, sc, r.goDir, r.env, "./"+r.name+"/...")
		var ee *process.ExitError
		switch {
		case serr == nil:
			detail += ", staticcheck is clean"
		case errors.As(serr, &ee) && ee.Code == 1 && staticcheckFindings.Match(stdout):
			r.fail(CheckVet, "staticcheck: "+lastLines(string(stdout), serr, 8), "fix what staticcheck reports")
			return
		default: // it could not run, for example when it was built with an older Go than this one
			r.out.Notes = append(r.out.Notes, "staticcheck could not run, only go vet counted: "+truncateText(lastLines(string(stdout)+"\n"+string(stderr), serr, 1), 160))
		}
	}
	r.pass(CheckVet, detail)
}

func (r *run) checkAPI(ctx context.Context) {
	bin, err := bridge.Build(ctx, r.unitDir)
	if err != nil {
		r.fail(CheckAPI, "the worker does not build: "+err.Error(), "fix the build first")
		return
	}
	c, err := worker.Start(ctx, bin, worker.Options{Dir: r.unitDir, Timeout: r.o.Timeout})
	if err != nil {
		r.fail(CheckAPI, "the worker does not start: "+err.Error(), "run `go-anything build "+r.unitArg()+"`")
		return
	}
	defer func() { _ = c.Close() }()
	got, err := c.Exports(ctx)
	if err != nil {
		r.fail(CheckAPI, "the worker did not list its exports: "+err.Error(), "run `go-anything refresh "+r.unitArg()+"`")
		return
	}
	want := r.m.ExportNames()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		r.fail(CheckAPI, fmt.Sprintf("worker exports %v differ from the manifest %v", got, want), "run `go-anything refresh "+r.unitArg()+"` and port the new signatures")
		return
	}
	r.workerOK = true
	r.pass(CheckAPI, fmt.Sprintf("worker exports match the manifest (%d)", len(want)))
}

func (r *run) checkBehaviorAndKnown(ctx context.Context) {
	if r.rec == nil {
		r.skip(CheckBehavior, "the recording is not usable")
		r.skip(CheckKnown, "the recording is not usable")
		return
	}
	if !r.workerOK {
		r.skip(CheckBehavior, "the worker is not usable")
		r.skip(CheckKnown, "the worker is not usable")
		return
	}
	res, err := diff.Run(ctx, lang.NewRegistry(r.lang), diff.Options{UnitDir: r.unitDir, Jobs: r.o.Jobs, Timeout: r.o.Timeout, NoBuild: true, Audit: r.o.Audit})
	if err != nil {
		r.fail(CheckBehavior, err.Error(), "run `go-anything diff "+r.unitArg()+"`")
		r.skip(CheckKnown, "diff did not run")
		return
	}
	if bad := res.Failed - res.Stale; bad > 0 {
		r.fail(CheckBehavior, fmt.Sprintf("%d of %d cases differ in %d groups", bad, res.Total, len(res.Groups)), "run `go-anything diff "+r.unitArg()+"` and fix the groups")
	} else {
		r.pass(CheckBehavior, fmt.Sprintf("%d/%d cases match (%s)", res.Passed, res.Total, res.Header))
	}
	entries, err := readKnownDiffs(r.unitDir)
	switch {
	case err != nil:
		r.fail(CheckKnown, err.Error(), "fix "+diff.KnownDiffsFile)
	case res.Stale > 0:
		r.fail(CheckKnown, fmt.Sprintf("%d known differences are stale: the port now matches the original", res.Stale), "remove the stale entries from "+diff.KnownDiffsFile)
	case entries > 0 && !r.o.AcceptKnownDiffs:
		r.fail(CheckKnown, fmt.Sprintf("%d known differences are listed and not accepted", entries), "show them to the user, then run `gate --accept-known-diffs` only on their word")
	case entries > 0:
		r.pass(CheckKnown, fmt.Sprintf("%d known differences still differ exactly (accepted)", entries))
	default:
		r.pass(CheckKnown, "no known differences")
	}
}

func readKnownDiffs(unitDir string) (int, error) {
	data, err := os.ReadFile(filepath.Join(unitDir, diff.KnownDiffsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	entries, err := compare.ReadKnownDiffs(strings.NewReader(string(data)))
	return len(entries), err
}

// staticcheckFindings matches a real finding, "file.go:12:3: message", as opposed to an internal error.
var staticcheckFindings = regexp.MustCompile(`(?m)^\S+\.go:\d+:\d+: `)

// notes adds the escape-hatch count.
func (r *run) notes() {
	counts := r.portDirs.escapeCounts()
	var parts []string
	for _, k := range []string{"recorded-literal", "INFALLIBLE", "SAFETY"} {
		if counts[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d x %s", counts[k], k))
		}
	}
	if len(parts) > 0 {
		r.out.Notes = append(r.out.Notes, "escape hatches in the port: "+strings.Join(parts, ", "))
	}
}

// WriteText prints the outcome for a terminal.
func (o *Outcome) WriteText(w io.Writer) error {
	var b strings.Builder
	if o.Loosening != "" {
		b.WriteString(o.Loosening + "\n")
	}
	for _, c := range o.Checks {
		mark := "ok  "
		switch {
		case c.Skipped:
			mark = "skip"
		case !c.OK:
			mark = "FAIL"
		}
		fmt.Fprintf(&b, "%s  %-12s %s\n", mark, c.Name, c.Detail)
		if !c.OK && !c.Skipped && c.Fix != "" {
			fmt.Fprintf(&b, "      fix: %s\n", c.Fix)
		}
	}
	for _, n := range o.Notes {
		fmt.Fprintf(&b, "note: %s\n", n)
	}
	if o.Pass {
		fmt.Fprintf(&b, "gate %s: PASS (%d checks)\n", o.Unit, len(o.Checks))
	} else {
		fmt.Fprintf(&b, "gate %s: FAIL (%s)\n", o.Unit, strings.Join(o.Failed(), ", "))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// DroppedFix is the fix hint for a recording with too many dropped or
// nondeterministic inputs.
func DroppedFix(dropped int) string {
	return "--pin-clock pins the clock only (record with it if the inputs vary by time); it does not fix other randomness such as Math.random. " +
		"Accepting the loss is the owner's decision: `gate --accept-dropped " + fmt.Sprint(dropped) + "`"
}
