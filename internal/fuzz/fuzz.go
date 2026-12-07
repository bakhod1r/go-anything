package fuzz

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/record"
	"github.com/bakhod1r/go-anything/internal/secrets"
	"github.com/bakhod1r/go-anything/internal/value"
	"github.com/bakhod1r/go-anything/internal/worker"
)

// DefaultRounds is how many fresh inputs each export gets.
const DefaultRounds = 200

// maxSaved caps how many distinct mismatching inputs --save appends.
const maxSaved = 25

// ErrRecording reports a recording that no longer matches the original, so a
// fuzz run could not tell which side moved.
var ErrRecording = errors.New("the recording is not valid")

// Options configure Run.
type Options struct {
	UnitDir string
	Rounds  int    // fresh inputs per export; zero means DefaultRounds
	Seed    uint64 // zero means 1
	Save    bool   // append the mismatching inputs, with the original's answer, to cases.jsonl
	Environ []string
	Audit   *audit.Log
}

// Result is the verdict of one fuzz run.
type Result struct {
	Unit             string          `json:"unit"`
	Pass             bool            `json:"pass"`
	Seed             uint64          `json:"seed"`
	Rounds           int             `json:"rounds"`
	Calls            int             `json:"calls"`
	Dropped          int             `json:"dropped"`
	Nondeterministic int             `json:"nondeterministic"`
	Mismatches       int             `json:"mismatches"`
	Groups           []compare.Group `json:"groups"`
	Saved            int             `json:"saved"`
	Header           string          `json:"comparison"`
}

// Run fuzzes the unit in o.UnitDir.
func Run(ctx context.Context, reg *lang.Registry, o Options) (*Result, error) {
	unitDir, err := filepath.Abs(o.UnitDir)
	if err != nil {
		return nil, fmt.Errorf("fuzz: %w", err)
	}
	name := filepath.Base(unitDir)
	res, err := run(ctx, reg, unitDir, name, o)
	if err != nil {
		return nil, fmt.Errorf("fuzz %s: %w", name, err)
	}
	return res, nil
}

type finding struct {
	in   cases.Input
	want compare.Observed
}

func run(ctx context.Context, reg *lang.Registry, unitDir, name string, o Options) (*Result, error) {
	m, err := bridge.LoadManifest(unitDir)
	if err != nil {
		return nil, err
	}
	repo := filepath.Clean(filepath.Join(unitDir, filepath.FromSlash(m.Repo)))
	l, err := reg.ByID(lang.ID(m.Lang))
	if err != nil {
		return nil, err
	}
	fp, _, err := record.Fingerprint(ctx, l, repo, m.Unit)
	if err != nil {
		return nil, err
	}
	if _, verr := cases.Verify(os.DirFS(unitDir), fp); verr != nil {
		return nil, fmt.Errorf("%w: %w (run `go-anything record %s` again)", ErrRecording, verr, filepath.ToSlash(unitDir))
	}
	bin, err := bridge.Build(ctx, unitDir)
	if err != nil {
		return nil, err
	}
	runner, err := l.Runner(ctx, repo, unitDir, m, lang.RunOptions{PinClock: m.PinClock})
	if err != nil {
		return nil, err
	}
	orig, err := runner.Serve(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = orig.Close() }()
	var env []string
	if m.PinClock {
		env = append(os.Environ(), "GO_ANYTHING_PIN_CLOCK=2026-01-01T00:00:00Z;seed=1")
	}
	port, err := worker.Start(ctx, bin, worker.Options{Dir: unitDir, Env: env})
	if err != nil {
		return nil, err
	}
	defer func() { _ = port.Close() }()

	rounds := o.Rounds
	if rounds <= 0 {
		rounds = DefaultRounds
	}
	seed := o.Seed
	if seed == 0 {
		seed = 1
	}
	opts := compare.Options{Messages: m.Messages, IgnoreKeyOrder: m.IgnoreKeyOrder}
	if m.FloatTolerance != nil {
		opts.FloatTolerance = *m.FloatTolerance
	}
	g := newGen(seed, m.Lang == "js")
	res := &Result{Unit: name, Seed: seed, Rounds: rounds, Groups: []compare.Group{}}
	var mismatches []compare.Mismatch
	var found []finding
	seen := map[string]bool{}
	for _, e := range m.Exports {
		fn := e.FullName()
		for i := 0; i < rounds; i++ {
			if cerr := ctx.Err(); cerr != nil {
				return nil, cerr
			}
			in := cases.Input{Fn: fn, Args: g.args(e), Source: cases.SourceFuzz}
			want, status, aerr := askOriginal(ctx, orig, in)
			if aerr != nil {
				return nil, aerr
			}
			switch status {
			case statusOK:
			case statusDropped:
				res.Dropped++
				continue
			case statusNondeterministic:
				res.Nondeterministic++
				continue
			}
			res.Calls++
			resp, callErr := port.Call(ctx, fn, in.Args)
			got := resp.Observed()
			if callErr != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				got = compare.Observed{Panic: callErr.Error()}
				_ = port.Close()
				if port, err = worker.Start(ctx, bin, worker.Options{Dir: unitDir, Env: env}); err != nil {
					return nil, err
				}
			}
			if at := compare.Compare(want, got, opts); at != nil {
				id := fmt.Sprintf("fuzz-%s-%d", fn, i)
				mismatches = append(mismatches, compare.Mismatch{Fn: fn, CaseID: id, At: at})
				if key := fn + "\x00" + value.Canonical(value.List(in.Args)); !seen[key] {
					seen[key] = true
					found = append(found, finding{in: in, want: want})
				}
			}
		}
	}
	res.Mismatches = len(mismatches)
	if gs := compare.Groups(mismatches); gs != nil {
		res.Groups = gs
	}
	res.Pass = res.Mismatches == 0
	res.Header = compare.Loosening{Options: opts}.Header()
	if o.Save && len(found) > 0 {
		if res.Saved, err = save(unitDir, m, found, o.Environ); err != nil {
			return nil, err
		}
	}
	if o.Audit != nil {
		detail := fmt.Sprintf("%d calls, %d mismatches, %d saved, seed %d", res.Calls, res.Mismatches, res.Saved, seed)
		if err := o.Audit.Append(audit.Event{Cmd: "fuzz", Unit: name, Pass: res.Pass, Detail: detail}); err != nil {
			return nil, err
		}
	}
	return res, nil
}

type askStatus int

const (
	statusOK askStatus = iota
	statusDropped
	statusNondeterministic
)

// askOriginal calls the original twice. Inputs it cannot encode are dropped, and
// inputs whose two answers differ are nondeterministic: neither can be compared.
func askOriginal(ctx context.Context, orig lang.Session, in cases.Input) (compare.Observed, askStatus, error) {
	var obs [2]compare.Observed
	for i := range obs {
		r, err := orig.Call(ctx, in.Fn, in.Args)
		if err != nil {
			return compare.Observed{}, statusOK, fmt.Errorf("original: %w", err)
		}
		if r.Result.IsErr() && (r.Result.Err.Type == "Unencodable" || r.Result.Err.Type == "BadRequest") {
			return compare.Observed{}, statusDropped, nil
		}
		obs[i] = r.Observed()
	}
	if !sameObserved(obs[0], obs[1]) {
		return compare.Observed{}, statusNondeterministic, nil
	}
	return obs[0], statusOK, nil
}

func sameObserved(a, b compare.Observed) bool {
	return compare.Compare(a, b, compare.Options{}) == nil
}

// save appends the findings to cases.jsonl as cases with source "fuzz", with the
// original's answer, then records the appended lines (count and sha256) in
// recorded-from.json. Verify refuses lines that are not recorded there.
func save(unitDir string, m *manifest.Manifest, found []finding, environ []string) (int, error) {
	if len(found) > maxSaved {
		found = found[:maxSaved]
	}
	var kept []cases.Case
	for _, f := range found {
		h := fnv.New32a()
		_, _ = io.WriteString(h, f.in.Fn+"\x00"+value.Canonical(value.List(f.in.Args)))
		after := f.want.ArgsAfter
		if after == nil {
			after = []value.V{}
		}
		kept = append(kept, cases.Case{
			ID: fmt.Sprintf("%s-fuzz-%08x", f.in.Fn, h.Sum32()), Fn: f.in.Fn, Args: f.in.Args, Result: f.want.Result,
			ArgsAfter: after, Stdout: f.want.Stdout, Source: cases.SourceFuzz,
		})
	}
	if err := secrets.NewScanner(environ).Check(kept); err != nil {
		return 0, err
	}
	path := filepath.Join(unitDir, cases.CasesFile)
	existing, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	have := map[string]bool{}
	for c, err := range cases.Read(bytes.NewReader(existing)) {
		if err != nil {
			return 0, err
		}
		have[c.ID] = true
	}
	var buf bytes.Buffer
	w := cases.NewWriter(&buf)
	n := 0
	for _, c := range kept {
		if have[c.ID] {
			continue
		}
		if err = w.Write(c); err != nil {
			return 0, err
		}
		n++
	}
	if err = w.Flush(); err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	if err = fsutil.AppendFile(path, buf.Bytes(), 0o644); err != nil {
		return 0, err
	}
	all, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	rfPath := filepath.Join(unitDir, cases.RecordedFromFile)
	raw, err := os.ReadFile(rfPath)
	if err != nil {
		return 0, err
	}
	rf, err := cases.ParseRecordedFrom(raw)
	if err != nil {
		return 0, err
	}
	if rf, err = rf.WithAppended(bytes.NewReader(all)); err != nil {
		return 0, err
	}
	out, err := cases.MarshalRecordedFrom(rf)
	if err != nil {
		return 0, err
	}
	if err := fsutil.WriteFileAtomic(rfPath, out, 0o644); err != nil {
		return 0, err
	}
	return n, nil
}

// WriteText prints the verdict for a terminal.
func (r *Result) WriteText(w io.Writer) error {
	var b strings.Builder
	b.WriteString(r.Header + "\n")
	fmt.Fprintf(&b, "fuzz %s: %d calls compared, seed %d, %d rounds per export", r.Unit, r.Calls, r.Seed, r.Rounds)
	if r.Dropped+r.Nondeterministic > 0 {
		fmt.Fprintf(&b, " (%d dropped, %d nondeterministic)", r.Dropped, r.Nondeterministic)
	}
	b.WriteString("\n")
	if r.Pass {
		b.WriteString("no mismatch\n")
	}
	for _, g := range r.Groups {
		fmt.Fprintf(&b, "\ngroup %s: %d x %s %s %s (%s)\n", g.ID, g.Count, g.Fn, g.Channel, g.Path, g.Kind)
		fmt.Fprintf(&b, "  first: %s\n", g.First.String())
	}
	if r.Saved > 0 {
		fmt.Fprintf(&b, "\nsaved %d cases to %s: run diff to see the port fail them\n", r.Saved, cases.CasesFile)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
