package record

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/brand"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/gen"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/process"
	"github.com/bakhod1r/go-anything/internal/secrets"
	"github.com/bakhod1r/go-anything/internal/value"
)

// Errors, matchable with errors.Is.
var (
	// ErrManifestStale reports that the original's exports differ from the manifest.
	ErrManifestStale = errors.New("the original's exports differ from the manifest")
	// ErrDropped reports more dropped inputs than --allow-dropped permits.
	ErrDropped = errors.New("inputs were dropped")
	// ErrNoCases reports a run that recorded nothing.
	ErrNoCases = errors.New("no cases were recorded")
	// ErrUnknownExport reports an --exclude name that is not an export of the unit.
	ErrUnknownExport = errors.New("no such export")
)

// Options configure Run.
type Options struct {
	UnitDir        string
	InputsFile     string   // record --inputs: lines {"fn","args"}, source "given"
	Messages       bool     // compare error messages from now on
	FloatTolerance *float64 // compare floats within this tolerance from now on
	AllowLarge     bool     // permit a tolerance above 1e-6
	IgnoreKeyOrder bool
	PinClock       bool
	MaxCases       int      // per export; zero means the generator default
	AllowDropped   int      // inputs that may be dropped without failing
	Exclude        []string // exports left out of the recording; the gate reads the list from recorded-from.json
	Environ        []string // environment the secret scan compares values with
	Timeout        time.Duration
	// Build is a command that compiles the original (mvn -q compile, gradle
	// classes, kotlinc ...). It runs in the repo before recording; the driver
	// then finds the classes in the usual output directories.
	Build string
	// FromTests, when not empty, is a test command (such as node --test). The
	// calls it makes to the unit's exports are added as cases with source "tests".
	FromTests []string
	Audit     *audit.Log // nil skips the audit event
}

// Stats says what a run recorded.
type Stats struct {
	Cases            int
	Generated        int
	Given            int
	Tests            int // inputs captured from the test command
	Dropped          int
	Nondeterministic int
	Files            int
	Fingerprint      string
	CasesHash        string
	DropReasons      []string // one line per dropped input, sorted
}

// Run records the original of the unit in o.UnitDir.
func Run(ctx context.Context, reg *lang.Registry, o Options) (*Stats, error) {
	unitDir, err := filepath.Abs(o.UnitDir)
	if err != nil {
		return nil, fmt.Errorf("record: %w", err)
	}
	m, err := bridge.LoadManifest(unitDir)
	if err != nil {
		return nil, fmt.Errorf("record %s: %w", unitDir, err)
	}
	name := filepath.Base(unitDir)
	st, err := run(ctx, reg, unitDir, name, m, o)
	if err != nil {
		return nil, fmt.Errorf("record %s: %w", name, err)
	}
	return st, nil
}

func run(ctx context.Context, reg *lang.Registry, unitDir, name string, m *manifest.Manifest, o Options) (*Stats, error) {
	repo := filepath.Clean(filepath.Join(unitDir, filepath.FromSlash(m.Repo)))
	l, err := reg.ByID(lang.ID(m.Lang))
	if err != nil {
		return nil, err
	}
	opts := compare.Options{Messages: o.Messages, IgnoreKeyOrder: o.IgnoreKeyOrder}
	if o.FloatTolerance != nil {
		opts.FloatTolerance = *o.FloatTolerance
	}
	if xerr := opts.Validate(o.AllowLarge); xerr != nil {
		return nil, xerr
	}

	if o.Build != "" {
		if berr := runBuild(ctx, repo, o.Build, o.Environ); berr != nil {
			return nil, berr
		}
	}
	// Step 1: the original must still match the manifest.
	d, err := l.Discover(ctx, repo, m.Unit)
	if err != nil {
		return nil, err
	}
	if diff := surfaceDiff(m, d); diff != "" {
		return nil, fmt.Errorf("%s: run `go-anything refresh %s`: %w", diff, filepath.ToSlash(unitDir), ErrManifestStale)
	}
	scans, err := l.Scan(ctx, repo, []string{m.Unit})
	if err != nil {
		return nil, err
	}
	usesRegex := len(scans) == 1 && scans[0].Regex

	// Steps 3 and 4: inputs.
	var literals []string
	if data, rerr := os.ReadFile(filepath.Join(repo, filepath.FromSlash(m.Unit))); rerr == nil { //nolint:gosec // the unit being recorded
		literals = gen.SourceLiterals(string(StripBlock(data)))
	}
	inputs := gen.Generate(m, gen.Options{MaxCases: o.MaxCases, Regex: usesRegex, JS: m.Lang == "js", Lang: m.Lang, Literals: literals})
	generated := len(inputs)
	if o.InputsFile != "" {
		given, givenErr := readGiven(o.InputsFile, m)
		if givenErr != nil {
			return nil, givenErr
		}
		inputs = append(inputs, given...)
	}
	if len(o.FromTests) > 0 {
		captured, capErr := captureTests(ctx, l, repo, m, o.FromTests, inputs, o.MaxCases)
		if capErr != nil {
			return nil, capErr
		}
		inputs = append(inputs, captured...)
	}
	excluded, err := excludeInputs(m, o.Exclude, &inputs, &generated)
	if err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return nil, fmt.Errorf("the unit has no exports to record: %w", ErrNoCases)
	}

	// Step 5: two passes in fresh processes.
	runner, err := l.Runner(ctx, repo, unitDir, m, lang.RunOptions{PinClock: o.PinClock, Timeout: o.Timeout})
	if err != nil {
		return nil, err
	}
	first, second, err := twoPasses(ctx, runner, inputs)
	if err != nil {
		return nil, err
	}

	st := &Stats{}
	var kept []cases.Case
	counters := map[string]int{}
	reasons := map[string]int{}
	for i, in := range inputs {
		a, b := first[i], second[i]
		switch {
		case a.Drop != "" && b.Drop != "":
			st.Dropped++
			reasons[fmt.Sprintf("%s: %s", in.Fn, a.Drop)]++
			continue
		case a.Drop != "" || b.Drop != "" || !sameObserved(a.Observed, b.Observed):
			st.Nondeterministic++
			continue
		}
		counters[in.Fn]++
		c := cases.Case{
			ID: in.Fn + "-" + fmt.Sprintf("%04d", counters[in.Fn]-1), Fn: in.Fn, Args: in.Args, Result: a.Observed.Result,
			ArgsAfter: a.Observed.ArgsAfter, Stdout: a.Observed.Stdout, Source: in.Source,
		}
		if c.ArgsAfter == nil {
			c.ArgsAfter = []value.V{}
		}
		switch {
		case in.Source == cases.SourceTests:
			st.Tests++
		case i < generated:
			st.Generated++
		default:
			st.Given++
		}
		kept = append(kept, c)
	}
	for r, n := range reasons {
		st.DropReasons = append(st.DropReasons, fmt.Sprintf("%s (%d)", r, n))
	}
	sort.Strings(st.DropReasons)
	if st.Dropped > o.AllowDropped {
		return nil, fmt.Errorf("%d inputs could not be recorded (allowed %d; pass --allow-dropped %d): %s: %w", st.Dropped, o.AllowDropped, st.Dropped, strings.Join(st.DropReasons, "; "), ErrDropped)
	}
	if len(kept) == 0 {
		return nil, ErrNoCases
	}

	// Step 6: secrets. Nothing is written when one is found.
	if xerr := secrets.NewScanner(o.Environ).Check(kept); xerr != nil {
		return nil, xerr
	}

	// Step 7: write cases, then recorded-from, then the manifest and audit.
	var buf bytes.Buffer
	w := cases.NewWriter(&buf)
	for _, c := range kept {
		if err2 := w.Write(c); err2 != nil {
			return nil, err2
		}
	}
	if err2 := w.Flush(); err2 != nil {
		return nil, err2
	}
	fp, files, err := Fingerprint(ctx, l, repo, m.Unit)
	if err != nil {
		return nil, err
	}
	hash, total, err := cases.HashLines(bytes.NewReader(buf.Bytes()), -1)
	if err != nil {
		return nil, err
	}
	if err2 := fsutil.WriteFileAtomic(filepath.Join(unitDir, cases.CasesFile), buf.Bytes(), 0o644); err2 != nil {
		return nil, err2
	}
	rf, err := cases.MarshalRecordedFrom(cases.RecordedFrom{
		Fingerprint: fp, Files: files, Cases: total, CasesHash: hash, Generated: st.Generated, Excluded: excluded,
		Dropped: st.Dropped, Nondeterministic: st.Nondeterministic, ToolVersion: brand.Version,
	})
	if err != nil {
		return nil, err
	}
	if err2 := fsutil.WriteFileAtomic(filepath.Join(unitDir, cases.RecordedFromFile), rf, 0o644); err2 != nil {
		return nil, err2
	}
	next := *m
	next.Messages, next.FloatTolerance, next.IgnoreKeyOrder, next.PinClock = o.Messages, o.FloatTolerance, o.IgnoreKeyOrder, o.PinClock
	mj, err := manifest.Marshal(&next)
	if err != nil {
		return nil, err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(unitDir, manifest.File), mj, 0o644); err != nil {
		return nil, err
	}
	st.Cases, st.Files, st.Fingerprint, st.CasesHash = total, files, fp, hash
	if o.Audit != nil {
		detail := fmt.Sprintf("%d cases (%d generated, %d given), %d dropped, %d nondeterministic", total, st.Generated, st.Given, st.Dropped, st.Nondeterministic)
		if err := o.Audit.Append(audit.Event{Cmd: "record", Unit: name, Pass: true, Detail: detail, CasesHash: hash}); err != nil {
			return nil, err
		}
	}
	return st, nil
}

// twoPasses runs the inputs twice, each in its own fresh process.
func twoPasses(ctx context.Context, r lang.Runner, inputs []cases.Input) (first, second []lang.Outcome, err error) {
	var wg sync.WaitGroup
	var errA, errB error
	wg.Add(2)
	go func() { defer wg.Done(); first, errA = r.Record(ctx, inputs) }()
	go func() { defer wg.Done(); second, errB = r.Record(ctx, inputs) }()
	wg.Wait()
	if err := errors.Join(errA, errB); err != nil {
		return nil, nil, err
	}
	if len(first) != len(inputs) || len(second) != len(inputs) {
		return nil, nil, fmt.Errorf("driver returned %d and %d outcomes for %d inputs: %w", len(first), len(second), len(inputs), lang.ErrDriver)
	}
	return first, second, nil
}

// sameObserved reports whether two runs saw exactly the same call.
func sameObserved(a, b compare.Observed) bool {
	return observedKey(a) == observedKey(b)
}

func observedKey(o compare.Observed) string {
	var sb strings.Builder
	if o.Result.IsErr() {
		sb.WriteString("E" + o.Result.Err.Type + "\x00" + o.Result.Err.Message)
	} else {
		sb.WriteString("O" + value.Canonical(o.Result.OK))
	}
	sb.WriteString("\x01" + value.Canonical(value.List(o.ArgsAfter)) + "\x01" + o.Stdout)
	return sb.String()
}

// surfaceDiff describes the first difference between the manifest and what the
// original exports now, or "" when they agree.
func surfaceDiff(m *manifest.Manifest, d lang.Discovery) string {
	have := map[string]manifest.Export{}
	for _, e := range d.Exports {
		have[e.FullName()] = e
	}
	for _, e := range m.Exports {
		cur, ok := have[e.FullName()]
		if !ok {
			return fmt.Sprintf("export %s is gone", e.FullName())
		}
		if len(cur.Params) != len(e.Params) {
			return fmt.Sprintf("export %s has %d parameters, the manifest says %d", e.FullName(), len(cur.Params), len(e.Params))
		}
		for i, p := range e.Params {
			if cur.Params[i].Name != p.Name || cur.Params[i].Hint != p.Hint || cur.Params[i].Optional != p.Optional {
				return fmt.Sprintf("parameter %d of %s changed", i, e.FullName())
			}
		}
		delete(have, e.FullName())
	}
	if len(have) > 0 {
		names := make([]string, 0, len(have))
		for n := range have {
			names = append(names, n)
		}
		sort.Strings(names)
		return fmt.Sprintf("new export %s", names[0])
	}
	return ""
}

func readGiven(path string, m *manifest.Manifest) ([]cases.Input, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read inputs: %w", err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	var out []cases.Input
	for n := 1; sc.Scan(); n++ {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		in, err := cases.UnmarshalInput(sc.Bytes())
		if err != nil {
			return nil, fmt.Errorf("inputs line %s: %w", strconv.Itoa(n), err)
		}
		if _, ok := m.Export(in.Fn); !ok {
			return nil, fmt.Errorf("inputs line %d: %q is not an export of this unit", n, in.Fn)
		}
		out = append(out, in)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read inputs: %w", err)
	}
	return out, nil
}

// ErrBuild reports a build command that failed.
var ErrBuild = errors.New("the build command failed")

// runBuild runs the user's build command in the repo, without a shell.
func runBuild(ctx context.Context, repo, command string, environ []string) error {
	words, err := process.SplitCommand(command)
	if err != nil || len(words) == 0 {
		return fmt.Errorf("--build %q: %w", command, ErrBuild)
	}
	_, err = process.Run(ctx, process.Spec{Name: words[0], Args: words[1:], Dir: repo, Env: environ, Timeout: 30 * time.Minute})
	if err != nil {
		var ee *process.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("%s exited with code %d: %s: %w", command, ee.Code, strings.TrimSpace(ee.Stderr), ErrBuild)
		}
		return fmt.Errorf("%s: %w: %w", command, err, ErrBuild)
	}
	return nil
}

// excludeInputs removes the inputs of the excluded exports and returns the
// sorted names. The generated count shrinks by what was removed from the front.
func excludeInputs(m *manifest.Manifest, names []string, inputs *[]cases.Input, generated *int) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	skip := map[string]bool{}
	for _, n := range names {
		if _, ok := m.Export(n); !ok {
			return nil, fmt.Errorf("--exclude %q: %w (the exports are %s)", n, ErrUnknownExport, strings.Join(m.ExportNames(), ", "))
		}
		skip[n] = true
	}
	var kept []cases.Input
	removedGenerated := 0
	for i, in := range *inputs {
		if skip[in.Fn] {
			if i < *generated {
				removedGenerated++
			}
			continue
		}
		kept = append(kept, in)
	}
	*inputs, *generated = kept, *generated-removedGenerated
	out := make([]string, 0, len(skip))
	for n := range skip {
		out = append(out, n)
	}
	sort.Strings(out)
	return out, nil
}
