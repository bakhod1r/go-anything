package archtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "github.com/bakhod1r/go-anything/internal/"

type layer int

const (
	layerModel layer = iota + 1
	layerInfra
	layerFeature
	layerTop
)

// modelOrder ranks model packages: a model package may import only lower ranks.
var modelOrder = map[string]int{"value": 0, "cases": 1, "compare": 2, "manifest": 3}

// layers classifies every package directly under internal/. A package that is
// missing here fails the test, so a new package forces a decision.
func layers() map[string]layer {
	m := map[string]layer{}
	for name := range modelOrder {
		m[name] = layerModel
	}
	for _, n := range []string{"brand", "fsutil", "layout", "process", "audit", "sandbox", "secrets", "goldentest"} {
		m[n] = layerInfra
	}
	for _, n := range []string{"lang", "record", "diff", "gate", "bridge", "app", "obligations", "setup", "doctor",
		"report", "gen", "worker", "selftest", "rules", "enable", "bench", "analyze", "profile", "goflow", "fuzz"} {
		m[n] = layerFeature
	}
	for _, n := range []string{"cli", "mcp"} {
		m[n] = layerTop
	}
	m["langtest"] = layerFeature // test support for plugin users
	for _, n := range []string{"archtest", "schematest", "hygiene"} {
		m[n] = layerTop // test only; no production importers
	}
	return m
}

type pkg struct {
	top     string // first element under internal/
	dir     string
	imports []string // top-level internal packages imported by non-test files
	hasDoc  bool
}

func scan(t *testing.T) map[string]*pkg {
	t.Helper()
	root := ".." // internal/
	pkgs := map[string]*pkg{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, filepath.Dir(path))
		top := strings.Split(filepath.ToSlash(rel), "/")[0]
		if top == "." || strings.Contains(path, "testdata") {
			return nil
		}
		p := pkgs[rel]
		if p == nil {
			p = &pkg{top: top, dir: rel}
			pkgs[rel] = p
		}
		if filepath.Base(path) == "doc.go" {
			p.hasDoc = true
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, im := range f.Imports {
			ip, _ := strconv.Unquote(im.Path.Value)
			if rest, ok := strings.CutPrefix(ip, modulePrefix); ok {
				p.imports = append(p.imports, strings.Split(rest, "/")[0])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) == 0 {
		t.Fatal("found no packages; test is running in the wrong directory")
	}
	return pkgs
}

func TestLayers(t *testing.T) {
	t.Parallel()
	ls := layers()
	pkgs := scan(t)
	dirs := make([]string, 0, len(pkgs))
	for d := range pkgs {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		p := pkgs[d]
		from, ok := ls[p.top]
		if !ok {
			t.Errorf("internal/%s has no layer: add it to layers() in archtest", p.top)
			continue
		}
		for _, imp := range p.imports {
			if imp == p.top {
				continue // inside one package group, e.g. internal/lang/node -> internal/lang
			}
			to, ok := ls[imp]
			if !ok {
				t.Errorf("internal/%s imports unknown internal/%s", d, imp)
				continue
			}
			if msg := violation(from, to, p.top, imp); msg != "" {
				t.Errorf("internal/%s -> internal/%s: %s", d, imp, msg)
			}
		}
	}
}

func violation(from, to layer, fromPkg, toPkg string) string {
	switch from {
	case layerModel:
		if to != layerModel {
			return "model packages may import only model packages"
		}
		if modelOrder[toPkg] >= modelOrder[fromPkg] {
			return "model packages import only lower ones in the order value, cases, compare, manifest"
		}
	case layerInfra:
		if to == layerFeature || to == layerTop {
			return "infrastructure may import only model and infrastructure packages"
		}
	case layerFeature:
		if to == layerTop {
			return "feature packages must not import cli or mcp"
		}
	case layerTop:
	}
	return ""
}

func TestEveryPackageHasDoc(t *testing.T) {
	t.Parallel()
	for d, p := range scan(t) {
		if !p.hasDoc {
			t.Errorf("internal/%s has no doc.go", d)
		}
	}
}

func TestViolationDetection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		from, to layer
		fp, tp   string
		bad      bool
	}{
		{"model up", layerModel, layerModel, "value", "cases", true},
		{"model down", layerModel, layerModel, "compare", "cases", false},
		{"model to infra", layerModel, layerInfra, "value", "fsutil", true},
		{"infra to feature", layerInfra, layerFeature, "audit", "gate", true},
		{"infra to model", layerInfra, layerModel, "secrets", "value", false},
		{"feature to top", layerFeature, layerTop, "gate", "cli", true},
		{"feature to infra", layerFeature, layerInfra, "gate", "process", false},
		{"top to anything", layerTop, layerFeature, "cli", "gate", false},
	}
	for _, tc := range tests {
		if got := violation(tc.from, tc.to, tc.fp, tc.tp) != ""; got != tc.bad {
			t.Errorf("%s: violation = %v, want %v", tc.name, got, tc.bad)
		}
	}
}

func TestMainIsTiny(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("..", "..", "cmd", "go-anything", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "\n"); n > 30 {
		t.Errorf("main.go has %d lines; keep it a thin wrapper", n)
	}
}

// TestNoCgoInTheTool keeps the binary static: no Go file of the tool imports "C".
// The cgo package that enable generates for C and C++ ports is text, written into
// the user's repo.
func TestNoCgoInTheTool(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, perr := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if perr != nil {
			return perr
		}
		for _, im := range f.Imports {
			if im.Path.Value == `"C"` {
				t.Errorf("%s imports \"C\": cgo belongs only in the generated port", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
