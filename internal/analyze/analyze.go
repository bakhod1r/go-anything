package analyze

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/manifest"
)

// Format is the "format" of the analyze report.
const Format = "go-anything/analyze@1"

//go:embed depmap.json
var depmapJSON []byte

// Fit says how well a dependency maps to Go.
type Fit string

// Fits.
const (
	FitFull    Fit = "full"
	FitPartial Fit = "partial"
	FitNone    Fit = "none"
)

// Dep is one external dependency of the repo.
type Dep struct {
	Name     string   `json:"name"`
	Registry string   `json:"registry"`
	Fit      Fit      `json:"fit"`
	Go       string   `json:"go"`
	UsedBy   []string `json:"used_by"`
}

// ExportInfo summarizes one export of a unit.
type ExportInfo struct {
	Name   string `json:"name"`
	GoName string `json:"go_name"`
	Params int    `json:"params"`
	Throws int    `json:"throws"`
}

// Unit is the analysis of one file.
type Unit struct {
	Path       string          `json:"path"`
	Lang       string          `json:"lang"`
	ModuleKind string          `json:"module_kind"`
	Lines      int             `json:"lines"`
	Readiness  float64         `json:"readiness"`
	Wave       int             `json:"wave"`
	Bridged    bool            `json:"bridged"`
	Exports    []ExportInfo    `json:"exports"`
	Kept       []manifest.Kept `json:"kept"`
	Risks      []string        `json:"risks"`
	DependsOn  []string        `json:"depends_on"`
	External   []string        `json:"external"`
	Error      string          `json:"error"`
}

// Skipped names a language whose units could not be analyzed.
type Skipped struct {
	Lang   string `json:"lang"`
	Reason string `json:"reason"`
	Files  int    `json:"files"`
}

// Report is the result of Analyze, schema go-anything/analyze@1.
type Report struct {
	Format    string     `json:"format"`
	Repo      string     `json:"repo"`
	StartHere string     `json:"start_here"`
	Units     []Unit     `json:"units"` // ranked, best first
	Waves     [][]string `json:"waves"`
	Deps      []Dep      `json:"deps"`
	Skipped   []Skipped  `json:"skipped"`
}

// skipDirs are never walked.
var skipDirs = map[string]bool{
	"node_modules": true, ".git": true, "vendor": true, "__pycache__": true, "venv": true, ".venv": true,
	"dist": true, "build": true, "coverage": true, ".go-anything": true, "test": true, "tests": true,
	"__tests__": true, "testdata": true, "site-packages": true, ".tox": true, ".mypy_cache": true,
}

func isTestFile(name string) bool {
	switch {
	case strings.Contains(name, ".test."), strings.Contains(name, ".spec."), strings.HasSuffix(name, ".d.ts"), strings.Contains(name, ".min."):
		return true
	case strings.HasSuffix(name, "_test.py"), strings.HasPrefix(name, "test_") && strings.HasSuffix(name, ".py"), name == "conftest.py", name == "setup.py":
		return true
	case isTestName(name):
		return true
	}
	return false
}

// findUnits walks repo and returns unit paths per language, sorted.
func findUnits(reg *lang.Registry, repo string) (map[lang.ID][]string, error) {
	out := map[lang.ID][]string{}
	err := filepath.WalkDir(repo, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(repo, path)
		if d.IsDir() {
			if rel == layout.GoDirName || (skipDirs[d.Name()] && rel != ".") || (strings.HasPrefix(d.Name(), ".") && rel != ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if isTestFile(d.Name()) {
			return nil
		}
		if l, err := reg.ByUnit(d.Name()); err == nil {
			out[l.ID()] = append(out[l.ID()], filepath.ToSlash(rel))
		}
		return nil
	})
	for _, v := range out {
		sort.Strings(v)
	}
	return out, err
}

// Analyze scans repo with every language plugin that has files and a runtime.
func Analyze(ctx context.Context, reg *lang.Registry, repo string) (*Report, error) {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return nil, fmt.Errorf("analyze: %w", err)
	}
	if st, xerr := os.Stat(repo); xerr != nil || !st.IsDir() {
		return nil, fmt.Errorf("analyze: %s is not a directory", repo)
	}
	found, err := findUnits(reg, repo)
	if err != nil {
		return nil, fmt.Errorf("analyze %s: %w", repo, err)
	}
	dm, err := loadDepmap()
	if err != nil {
		return nil, err
	}
	rep := &Report{Format: Format, Repo: filepath.Base(repo), Units: []Unit{}, Waves: [][]string{}, Deps: []Dep{}, Skipped: []Skipped{}}
	depUsers := map[string]*Dep{}
	for _, l := range reg.All() {
		files := found[l.ID()]
		if len(files) == 0 {
			continue
		}
		if _, err := l.Runtime(); err != nil {
			rep.Skipped = append(rep.Skipped, Skipped{Lang: string(l.ID()), Reason: err.Error(), Files: len(files)})
			continue
		}
		scans, err := l.Scan(ctx, repo, files)
		if err != nil {
			return nil, fmt.Errorf("analyze %s: %w", repo, err)
		}
		for _, s := range scans {
			u := unitOf(repo, l.ID(), s)
			registry := registryOf(l.ID())
			for _, name := range s.Imports.External {
				if strings.HasPrefix(name, "node:") {
					continue
				}
				key := registry + "/" + name
				d := depUsers[key]
				if d == nil {
					info, known := dm[registry][name]
					if !known {
						info = depInfo{Fit: FitNone, Go: "no known Go equivalent"}
					}
					d = &Dep{Name: name, Registry: registry, Fit: info.Fit, Go: info.Go}
					depUsers[key] = d
				}
				d.UsedBy = append(d.UsedBy, s.Unit)
				u.External = append(u.External, name)
			}
			u.Readiness = readiness(u, depUsers, registry)
			rep.Units = append(rep.Units, u)
		}
	}
	for _, d := range depUsers {
		sort.Strings(d.UsedBy)
		rep.Deps = append(rep.Deps, *d)
	}
	sort.Slice(rep.Deps, func(i, j int) bool {
		if rep.Deps[i].Registry != rep.Deps[j].Registry {
			return rep.Deps[i].Registry < rep.Deps[j].Registry
		}
		return rep.Deps[i].Name < rep.Deps[j].Name
	})
	assignWaves(rep)
	rank(rep)
	rep.StartHere = startHere(rep)
	return rep, nil
}

func unitOf(repo string, id lang.ID, s lang.UnitScan) Unit {
	u := Unit{
		Path: s.Unit, Lang: string(id), ModuleKind: s.ModuleKind, Lines: s.Lines, Exports: []ExportInfo{},
		Kept: s.Kept, Risks: s.Risks, DependsOn: s.Imports.Local, External: []string{}, Error: s.Error,
	}
	if u.Kept == nil {
		u.Kept = []manifest.Kept{}
	}
	if u.Risks == nil {
		u.Risks = []string{}
	}
	if u.DependsOn == nil {
		u.DependsOn = []string{}
	}
	for _, e := range s.Exports {
		u.Exports = append(u.Exports, ExportInfo{Name: e.FullName(), GoName: e.GoName, Params: len(e.Params), Throws: len(e.Throws)})
	}
	if _, err := os.Stat(filepath.Join(layout.UnitDir(repo, layout.UnitName(s.Unit)), manifest.File)); err == nil {
		u.Bridged = true
	}
	return u
}

// readiness scores how easily a unit ports: the share of its callable surface
// that can move, minus a penalty per risk and per dependency without a Go fit.
func readiness(u Unit, deps map[string]*Dep, registry string) float64 {
	total := len(u.Exports) + len(u.Kept)
	if total == 0 || u.Error != "" {
		return 0
	}
	score := float64(len(u.Exports)) / float64(total)
	score -= 0.1 * float64(len(u.Risks))
	for _, name := range u.External {
		if d := deps[registry+"/"+name]; d != nil {
			switch d.Fit {
			case FitNone:
				score -= 0.1
			case FitPartial:
				score -= 0.05
			case FitFull:
			}
		}
	}
	return math.Round(math.Max(0, math.Min(1, score))*100) / 100
}

// assignWaves layers the units by their local imports: wave 0 imports nothing
// else in the repo. Units in a cycle share the last wave.
func assignWaves(rep *Report) {
	byPath := map[string]*Unit{}
	for i := range rep.Units {
		byPath[rep.Units[i].Path] = &rep.Units[i]
		rep.Units[i].Wave = -1
	}
	for wave := 0; ; wave++ {
		var ready []*Unit
		for i := range rep.Units {
			u := &rep.Units[i]
			if u.Wave >= 0 {
				continue
			}
			ok := true
			for _, dep := range u.DependsOn {
				if d, in := byPath[dep]; in && d.Wave < 0 {
					ok = false
					break
				}
			}
			if ok {
				ready = append(ready, u)
			}
		}
		if len(ready) == 0 {
			var rest []string
			for i := range rep.Units {
				if rep.Units[i].Wave < 0 {
					rep.Units[i].Wave = wave
					rest = append(rest, rep.Units[i].Path)
				}
			}
			if len(rest) > 0 {
				sort.Strings(rest)
				rep.Waves = append(rep.Waves, rest)
			}
			return
		}
		var names []string
		for _, u := range ready {
			u.Wave = wave
			names = append(names, u.Path)
		}
		sort.Strings(names)
		rep.Waves = append(rep.Waves, names)
	}
}

// rank orders units best first: readiness, then smaller, then path.
func rank(rep *Report) {
	sort.SliceStable(rep.Units, func(i, j int) bool {
		a, b := rep.Units[i], rep.Units[j]
		if a.Readiness != b.Readiness {
			return a.Readiness > b.Readiness
		}
		if a.Lines != b.Lines {
			return a.Lines < b.Lines
		}
		return a.Path < b.Path
	})
}

// startHere picks the best unit of the earliest wave that has any exports.
func startHere(rep *Report) string {
	best, bestWave := "", math.MaxInt
	for _, u := range rep.Units { // already ranked
		if len(u.Exports) == 0 || u.Bridged {
			continue
		}
		if u.Wave < bestWave {
			best, bestWave = u.Path, u.Wave
		}
	}
	return best
}

type depInfo struct {
	Fit Fit    `json:"fit"`
	Go  string `json:"go"`
}

func loadDepmap() (map[string]map[string]depInfo, error) {
	var dm map[string]map[string]depInfo
	if err := json.Unmarshal(depmapJSON, &dm); err != nil {
		return nil, fmt.Errorf("depmap.json: %w", err)
	}
	return dm, nil
}

// JSON encodes the report with a trailing newline.
func (r *Report) JSON() ([]byte, error) {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Markdown renders the plan.
func (r *Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Porting plan for %s\n\n", r.Repo)
	fmt.Fprintf(&b, "%d units found.", len(r.Units))
	if r.StartHere != "" {
		fmt.Fprintf(&b, " Start here: `%s`.", r.StartHere)
	}
	b.WriteString("\n\n")
	for _, s := range r.Skipped {
		fmt.Fprintf(&b, "Skipped %d %s files: %s\n\n", s.Files, s.Lang, s.Reason)
	}
	b.WriteString("## Waves\n\nPort a wave only after the one before it: its units import nothing from later waves.\n\n")
	for i, w := range r.Waves {
		fmt.Fprintf(&b, "%d. %s\n", i+1, strings.Join(quote(w), ", "))
	}
	b.WriteString("\n## Units, best first\n\n| Unit | Lang | Readiness | Wave | Exports | Kept | Risks |\n|---|---|---|---|---|---|---|\n")
	for _, u := range r.Units {
		status := ""
		if u.Bridged {
			status = " (bridged)"
		}
		fmt.Fprintf(&b, "| `%s`%s | %s | %.2f | %d | %d | %d | %s |\n", u.Path, status, u.Lang, u.Readiness, u.Wave+1, len(u.Exports), len(u.Kept), strings.Join(u.Risks, ", "))
	}
	for _, u := range r.Units {
		fmt.Fprintf(&b, "\n### `%s`\n\n", u.Path)
		if u.Error != "" {
			fmt.Fprintf(&b, "Could not be read: %s\n", u.Error)
			continue
		}
		for _, e := range u.Exports {
			fmt.Fprintf(&b, "- `%s` (%d params, %d throw sites)\n", e.Name, e.Params, e.Throws)
		}
		for _, k := range u.Kept {
			fmt.Fprintf(&b, "- `%s` stays in the original: %s\n", k.Name, k.Reason)
		}
		if len(u.DependsOn) > 0 {
			fmt.Fprintf(&b, "- imports: %s\n", strings.Join(quote(u.DependsOn), ", "))
		}
	}
	if len(r.Deps) > 0 {
		b.WriteString("\n## Dependencies\n\n| Package | Registry | Go fit | Go option | Used by |\n|---|---|---|---|---|\n")
		for _, d := range r.Deps {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", d.Name, d.Registry, d.Fit, d.Go, strings.Join(quote(d.UsedBy), ", "))
		}
	}
	return b.String()
}

func quote(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = "`" + s + "`"
	}
	return out
}

// registryOf names the package registry whose dependencies a language's units import.
func registryOf(id lang.ID) string {
	switch id {
	case lang.PY:
		return "pypi"
	case lang.PHP:
		return "packagist"
	case lang.RB:
		return "rubygems"
	case lang.JAVA, lang.KT:
		return "maven"
	case lang.CS:
		return "nuget"
	case lang.JS, lang.C, lang.CPP, lang.RS:
		return "npm" // C, C++ and Rust have no registry here; nothing is looked up
	}
	return "npm"
}

// isTestName recognizes test files by their name in the conventions of each
// language: test.js, tests.js, spec.js, foo_spec.rb, foo_test.rb, test_foo.rb.
// Loading one of them to discover its functions would run the tests.
func isTestName(name string) bool {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	switch ext {
	case ".js", ".mjs", ".cjs", ".ts", ".mts", ".cts", ".rb", ".py":
	default:
		return false
	}
	switch {
	case base == "test" || base == "tests" || base == "spec" || base == "specs":
		return true
	case ext == ".rb" && (strings.HasSuffix(base, "_spec") || strings.HasSuffix(base, "_test") || strings.HasPrefix(base, "test_")):
		return true
	case strings.HasSuffix(base, "_test") || strings.HasSuffix(base, "-test") || strings.HasSuffix(base, ".test"):
		return ext != ".rb"
	}
	return false
}
