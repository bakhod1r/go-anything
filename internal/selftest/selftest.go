package selftest

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/diff"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/gate"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/record"
)

//go:embed testdata
var assetsFS embed.FS

// Assets returns the embedded fixtures and ports: fixtures/<name>/... and ports/<name>/....
func Assets() fs.FS { return assetsFS }

// PortPlant is a wrong port that diff and gate must refuse.
type PortPlant struct {
	Name   string
	File   string   // file under ports/<fixture>/
	Expect []string // failing gate checks: behavior, plus tests when the fixture's tests catch the bug too
}

// Target is one fixture of one language.
type Target struct {
	Lang    lang.ID
	Fixture string
	Unit    string // unit path inside the fixture
	Ports   []PortPlant
}

// DefaultTargets lists the fixtures selftest runs.
func DefaultTargets() []Target {
	return []Target{
		{Lang: lang.JS, Fixture: "js-slug", Unit: "src/slug.js", Ports: []PortPlant{
			{"off by one", "off_by_one.go", []string{gate.CheckBehavior, gate.CheckTests}},
			{"wrong error type", "wrong_error.go", []string{gate.CheckBehavior}},
		}},
		{Lang: lang.PY, Fixture: "py-colors", Unit: "colors.py", Ports: []PortPlant{
			{"off by one", "off_by_one.go", []string{gate.CheckBehavior, gate.CheckTests}},
			{"float tolerance", "float_tol.go", []string{gate.CheckBehavior}},
		}},
		{Lang: lang.RB, Fixture: "rb-words", Unit: "words.rb", Ports: []PortPlant{
			{"off by one", "off_by_one.go", []string{gate.CheckBehavior, gate.CheckTests}},
			{"wrong error type", "wrong_error.go", []string{gate.CheckBehavior}},
		}},
		{Lang: lang.JAVA, Fixture: "java-strings", Unit: "src/Text.java", Ports: []PortPlant{
			{"off by one", "off_by_one.go", []string{gate.CheckBehavior, gate.CheckTests}},
			{"wrong error type", "wrong_error.go", []string{gate.CheckBehavior}},
		}},
		{Lang: lang.CS, Fixture: "cs-strings", Unit: "src/Text.cs", Ports: []PortPlant{
			{"off by one", "off_by_one.go", []string{gate.CheckBehavior, gate.CheckTests}},
			{"wrong error type", "wrong_error.go", []string{gate.CheckBehavior}},
		}},
		{Lang: lang.C, Fixture: "c-mathx", Unit: "mathx.c", Ports: []PortPlant{
			{"off by one", "off_by_one.go", []string{gate.CheckBehavior, gate.CheckTests}},
			{"wrong error type", "wrong_error.go", []string{gate.CheckBehavior}},
		}},
		{Lang: lang.CPP, Fixture: "cpp-text", Unit: "text.cpp", Ports: []PortPlant{
			{"off by one", "off_by_one.go", []string{gate.CheckBehavior, gate.CheckTests}},
			{"wrong error type", "wrong_error.go", []string{gate.CheckBehavior}},
		}},
		{Lang: lang.RS, Fixture: "rs-parse", Unit: "src/parse.rs", Ports: []PortPlant{
			{"off by one", "off_by_one.go", []string{gate.CheckBehavior, gate.CheckTests}},
			{"wrong error type", "wrong_error.go", []string{gate.CheckBehavior}},
		}},
		{Lang: lang.PHP, Fixture: "php-slug", Unit: "slug.php", Ports: []PortPlant{
			{"off by one", "off_by_one.go", []string{gate.CheckBehavior, gate.CheckTests}},
			{"wrong error type", "wrong_error.go", []string{gate.CheckBehavior}},
		}},
	}
}

// Options configure Run.
type Options struct {
	Targets  []Target // nil means DefaultTargets
	Lang     string   // run only this language when set
	Assets   fs.FS    // nil means the embedded assets
	Environ  []string // environment for the original and the go tool
	LookPath func(string) (string, error)
}

// Row is the result of one plant.
type Row struct {
	Lang   string   `json:"lang"`
	Plant  string   `json:"plant"`
	Expect []string `json:"expect"`
	Got    []string `json:"got"`
	OK     bool     `json:"ok"`
	Detail string   `json:"detail,omitempty"`
}

// Skip names a language that was not run, and why.
type Skip struct {
	Lang   string `json:"lang"`
	Reason string `json:"reason"`
}

// Report is the selftest table.
type Report struct {
	Rows    []Row  `json:"rows"`
	Skipped []Skip `json:"skipped"`
	OK      bool   `json:"ok"`
}

// ErrNoGo reports that the go tool is missing.
var ErrNoGo = fmt.Errorf("selftest needs the go tool on PATH: %w", lang.ErrRuntimeMissing)

// Run plants every wrong port into every target whose runtime is installed.
func Run(ctx context.Context, reg *lang.Registry, o Options) (*Report, error) {
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Assets == nil {
		o.Assets = assetsFS
		sub, err := fs.Sub(assetsFS, "testdata")
		if err != nil {
			return nil, err
		}
		o.Assets = sub
	}
	if o.Targets == nil {
		o.Targets = DefaultTargets()
	}
	if _, err := o.LookPath("go"); err != nil {
		return nil, ErrNoGo
	}
	rep := &Report{OK: true}
	ran := 0
	for _, t := range o.Targets {
		if o.Lang != "" && o.Lang != string(t.Lang) {
			continue
		}
		l, err := reg.ByID(t.Lang)
		if err != nil {
			rep.Skipped = append(rep.Skipped, Skip{Lang: string(t.Lang), Reason: err.Error()})
			continue
		}
		if _, rerr := l.Runtime(); rerr != nil {
			rep.Skipped = append(rep.Skipped, Skip{Lang: string(t.Lang), Reason: rerr.Error()})
			continue
		}
		rows, err := runTarget(ctx, reg, o, t)
		if err != nil {
			return nil, fmt.Errorf("selftest %s: %w", t.Lang, err)
		}
		ran++
		for _, r := range rows {
			if !r.OK {
				rep.OK = false
			}
		}
		rep.Rows = append(rep.Rows, rows...)
	}
	if ran == 0 && o.Lang != "" && len(rep.Skipped) == 0 {
		return nil, fmt.Errorf("selftest has no fixture for language %q", o.Lang)
	}
	return rep, nil
}

func runTarget(ctx context.Context, reg *lang.Registry, o Options, t Target) ([]Row, error) {
	tmp, err := os.MkdirTemp("", "go-anything-selftest-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	repo := filepath.Join(tmp, t.Fixture) // the ports import goanything.local/<fixture>/...
	if cerr := copyFS(o.Assets, "fixtures/"+t.Fixture, repo); cerr != nil {
		return nil, cerr
	}
	b, err := bridge.Bridge(ctx, reg, bridge.Options{Repo: repo, Unit: t.Unit, Lang: string(t.Lang)})
	if err != nil {
		return nil, err
	}
	if _, berr := bridge.Build(ctx, b.UnitDir); berr != nil {
		return nil, berr
	}
	if _, rerr := record.Run(ctx, reg, record.Options{UnitDir: b.UnitDir, PinClock: true, Environ: o.Environ}); rerr != nil {
		return nil, rerr
	}
	m, err := bridge.LoadManifest(b.UnitDir)
	if err != nil {
		return nil, err
	}
	u := &Unit{Dir: b.UnitDir, Repo: repo, Orig: filepath.Join(repo, filepath.FromSlash(t.Unit)), Manifest: m}
	if ierr := installPort(o.Assets, t.Fixture, "good.go", u); ierr != nil {
		return nil, ierr
	}
	if cerr := copyOne(o.Assets, "ports/"+t.Fixture+"/good_test.go", u.path("port_test.go")); cerr != nil {
		return nil, cerr
	}

	label := string(t.Lang)
	var rows []Row
	good, err := runGate(ctx, reg, u, gate.Options{Environ: o.Environ, LookPath: o.LookPath})
	if err != nil {
		return nil, err
	}
	rows = append(rows, judge(label, "good port", nil, good, true))
	if !good.Pass {
		return rows, nil // the plants mean nothing against a failing baseline
	}
	snap, err := takeSnapshot(u)
	if err != nil {
		return nil, err
	}
	for _, p := range Plants() {
		gopts := gate.Options{Environ: o.Environ, LookPath: o.LookPath}
		if p.Opts != nil {
			p.Opts(&gopts)
		}
		row, err := runPlant(ctx, reg, u, snap, label, p.Name, p.Expect, gopts, p.Apply, false)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	for _, p := range t.Ports {
		file := p.File
		apply := func(u *Unit) error { return installPort(o.Assets, t.Fixture, file, u) }
		row, err := runPlant(ctx, reg, u, snap, label, "port: "+p.Name, p.Expect, gate.Options{Environ: o.Environ, LookPath: o.LookPath}, apply, true)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func runGate(ctx context.Context, reg *lang.Registry, u *Unit, o gate.Options) (*gate.Outcome, error) {
	o.UnitDir = u.Dir
	return gate.Run(ctx, reg, o)
}

// runPlant applies one plant, runs the gate (and diff for port plants), and restores the unit.
func runPlant(ctx context.Context, reg *lang.Registry, u *Unit, snap *snapshot, label, name string, expect []string, gopts gate.Options, apply func(*Unit) error, alsoDiff bool) (Row, error) {
	defer func() { _ = snap.restore(u) }()
	if err := apply(u); err != nil {
		return Row{Lang: label, Plant: name, Expect: expect, OK: false, Detail: "could not plant: " + err.Error()}, nil
	}
	out, err := runGate(ctx, reg, u, gopts)
	if err != nil {
		return Row{Lang: label, Plant: name, Expect: expect, OK: false, Detail: "gate did not run: " + err.Error()}, nil
	}
	row := judge(label, name, expect, out, false)
	if alsoDiff {
		res, derr := diff.Run(ctx, reg, diff.Options{UnitDir: u.Dir, NoBuild: true})
		switch {
		case derr != nil:
			row.OK, row.Detail = false, strings.TrimSpace(row.Detail+" diff did not run: "+derr.Error())
		case res.Pass:
			row.OK, row.Detail = false, strings.TrimSpace(row.Detail+" diff accepted the planted port")
		}
	}
	return row, nil
}

// judge compares the failing checks of an outcome with what the plant expects.
func judge(label, name string, expect []string, out *gate.Outcome, wantPass bool) Row {
	got := sortedCopy(out.Failed())
	want := sortedCopy(expect)
	row := Row{Lang: label, Plant: name, Expect: want, Got: got}
	switch {
	case wantPass:
		row.OK = out.Pass
		if !row.OK {
			row.Detail = "the good port must pass the gate"
			for _, c := range out.Checks {
				if !c.OK {
					row.Detail += "; " + c.Name + ": " + c.Detail
				}
			}
		}
	default:
		row.OK = !out.Pass && slices.Equal(got, want)
		if !row.OK {
			row.Detail = "expected exactly these checks to fail"
			for _, c := range out.Checks {
				if !c.OK && !c.Skipped {
					row.Detail += "; " + c.Name + ": " + c.Detail
				}
			}
		}
	}
	return row
}

// WriteText prints the table, then the skipped languages.
func (r *Report) WriteText(w io.Writer) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%-5s %-24s %-8s %s\n", "lang", "plant", "result", "failing checks")
	for _, row := range r.Rows {
		res := "refused"
		if !row.OK {
			res = "WRONG"
		}
		if row.Plant == "good port" {
			res = map[bool]string{true: "passes", false: "WRONG"}[row.OK]
		}
		fmt.Fprintf(&b, "%-5s %-24s %-8s %s\n", row.Lang, row.Plant, res, strings.Join(row.Got, ", "))
		if row.Detail != "" {
			fmt.Fprintf(&b, "      %s\n", row.Detail)
		}
	}
	for _, s := range r.Skipped {
		fmt.Fprintf(&b, "skipped %s: %s\n", s.Lang, s.Reason)
	}
	if r.OK {
		fmt.Fprintf(&b, "selftest: ok (%d plants refused)\n", len(r.Rows))
	} else {
		b.WriteString("selftest: FAILED\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func installPort(assets fs.FS, fixture, file string, u *Unit) error {
	return copyOne(assets, "ports/"+fixture+"/"+file, u.path("port.go"))
}

func copyOne(assets fs.FS, from, to string) error {
	data, err := fs.ReadFile(assets, from)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(to, data, 0o644)
}

// copyFS copies the tree at root in fsys into dst.
func copyFS(fsys fs.FS, root, dst string) error {
	return fs.WalkDir(fsys, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// snapshot holds the files of a unit and its original, to undo a plant.
type snapshot struct {
	files map[string][]byte
}

func takeSnapshot(u *Unit) (*snapshot, error) {
	s := &snapshot{files: map[string][]byte{}}
	err := filepath.WalkDir(u.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".go-anything" {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path) //nolint:gosec // the walk is over a temp directory this package made
		s.files[path] = data
		return err
	})
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(u.Orig)
	if err != nil {
		return nil, err
	}
	s.files[u.Orig] = data
	return s, nil
}

func (s *snapshot) restore(u *Unit) error {
	var errs []error
	_ = filepath.WalkDir(u.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".go-anything" {
				return filepath.SkipDir
			}
			return nil
		}
		if _, keep := s.files[path]; !keep {
			errs = append(errs, os.Remove(path)) //nolint:gosec // a file the plant added, in a temp directory this package made
		}
		return nil
	})
	for path, data := range s.files {
		cur, err := os.ReadFile(path)
		if err == nil && string(cur) == string(data) {
			continue
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		errs = append(errs, os.WriteFile(path, data, 0o644))
	}
	return errors.Join(errs...)
}
