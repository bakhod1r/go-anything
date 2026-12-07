package analyze

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/goldentest"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/node"
	"github.com/bakhod1r/go-anything/internal/langtest"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/record"
	"github.com/bakhod1r/go-anything/internal/value"
)

func ex(name string, throws int) manifest.Export {
	e := manifest.Export{Name: name, File: "x", Line: 1, ReturnsHint: "any", Params: []manifest.Param{{Name: "a", Hint: "any"}}}
	for i := 0; i < throws; i++ {
		e.Throws = append(e.Throws, manifest.Throw{Type: "Error", Line: i + 1})
	}
	return e
}

func scan(exports []manifest.Export, kept int, local, external, risks []string) lang.UnitScan {
	s := lang.UnitScan{Lines: 10, Imports: lang.Imports{Local: local, External: external}, Risks: risks}
	s.Exports = exports
	if s.Exports == nil {
		s.Exports = []manifest.Export{}
	}
	for i := 0; i < kept; i++ {
		s.Kept = append(s.Kept, manifest.Kept{Name: "k" + string(rune('a'+i)), Reason: "takes a callback (cb)"})
	}
	return s
}

func writeFiles(t *testing.T, root string, files ...string) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func fakeRepo(t *testing.T) (string, *langtest.Fake, *lang.Registry) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "shop")
	writeFiles(t, repo, "src/util.fake", "src/price.fake", "src/cart.fake", "src/risky.fake", "src/empty.fake",
		"src/util.test.fake", "tests/t.fake", "node_modules/x/i.fake", "go/old/x.fake", ".hidden/h.fake", "notes.txt", "src/broken.fake")
	f := &langtest.Fake{LangID: lang.JS, Extensions: []string{".fake"}, Disc: lang.Discovery{ModuleKind: "esm"}, Scans: map[string]lang.UnitScan{
		"src/util.fake":   scan([]manifest.Export{ex("pad", 1), ex("trim", 0)}, 0, nil, nil, nil),
		"src/price.fake":  scan([]manifest.Export{ex("total", 2)}, 1, []string{"src/util.fake"}, []string{"lodash"}, nil),
		"src/cart.fake":   scan([]manifest.Export{ex("add", 0), ex("remove", 0)}, 0, []string{"src/price.fake", "src/util.fake"}, []string{"lodash", "zod", "node:fs", "left-pad"}, []string{"filesystem"}),
		"src/risky.fake":  scan([]manifest.Export{ex("roll", 0)}, 3, nil, nil, []string{"randomness", "clock", "network"}),
		"src/empty.fake":  scan(nil, 0, nil, nil, nil),
		"src/broken.fake": {Lines: 3, Error: "SyntaxError: unexpected token", Discovery: lang.Discovery{Exports: []manifest.Export{}}},
	}}
	return repo, f, lang.NewRegistry(f)
}

func TestAnalyzeRanksAndLayers(t *testing.T) {
	t.Parallel()
	repo, _, reg := fakeRepo(t)
	rep, err := Analyze(context.Background(), reg, repo)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Format != Format || rep.Repo != "shop" {
		t.Fatalf("report = %+v", rep)
	}
	var paths []string
	for _, u := range rep.Units {
		paths = append(paths, u.Path)
	}
	if got := strings.Join(paths, " "); got != "src/util.fake src/cart.fake src/price.fake src/broken.fake src/empty.fake src/risky.fake" {
		t.Fatalf("ranked units = %s", got)
	}
	by := map[string]Unit{}
	for _, u := range rep.Units {
		by[u.Path] = u
	}
	if by["src/util.fake"].Readiness != 1 || by["src/cart.fake"].Readiness != 0.65 || by["src/price.fake"].Readiness != 0.45 || by["src/risky.fake"].Readiness != 0 {
		t.Errorf("readiness = util %v cart %v price %v risky %v", by["src/util.fake"].Readiness, by["src/cart.fake"].Readiness, by["src/price.fake"].Readiness, by["src/risky.fake"].Readiness)
	}
	if by["src/broken.fake"].Error == "" || by["src/broken.fake"].Readiness != 0 {
		t.Errorf("broken = %+v", by["src/broken.fake"])
	}
	waves := map[string]int{}
	for i, w := range rep.Waves {
		for _, p := range w {
			waves[p] = i
		}
	}
	if waves["src/util.fake"] != 0 || waves["src/price.fake"] != 1 || waves["src/cart.fake"] != 2 {
		t.Errorf("waves = %v", rep.Waves)
	}
	if rep.StartHere != "src/util.fake" {
		t.Errorf("start_here = %q", rep.StartHere)
	}
	fits := map[string]Fit{}
	for _, d := range rep.Deps {
		fits[d.Name] = d.Fit
		if d.Name == "lodash" && strings.Join(d.UsedBy, ",") != "src/cart.fake,src/price.fake" {
			t.Errorf("lodash used by %v", d.UsedBy)
		}
	}
	if fits["lodash"] != FitPartial || fits["zod"] != FitNone || fits["left-pad"] != FitNone || len(fits) != 3 {
		t.Errorf("deps = %v", fits)
	}
}

func TestAnalyzeSkipsFilesAndMissingRuntimes(t *testing.T) {
	t.Parallel()
	repo, f, reg := fakeRepo(t)
	f.RuntimeErr = lang.ErrRuntimeMissing
	rep, err := Analyze(context.Background(), reg, repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Units) != 0 || len(rep.Skipped) != 1 || rep.Skipped[0].Files != 6 || rep.StartHere != "" {
		t.Errorf("report = %+v", rep)
	}
	if !strings.Contains(rep.Markdown(), "Skipped 6 js files") {
		t.Errorf("markdown lacks the skip note:\n%s", rep.Markdown())
	}
	if _, err := Analyze(context.Background(), reg, filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("a missing repo was analyzed")
	}
}

func TestAnalyzeCyclesShareTheLastWave(t *testing.T) {
	t.Parallel()
	repo := filepath.Join(t.TempDir(), "r")
	writeFiles(t, repo, "a.fake", "b.fake", "c.fake")
	f := &langtest.Fake{LangID: lang.JS, Extensions: []string{".fake"}, Scans: map[string]lang.UnitScan{
		"a.fake": scan([]manifest.Export{ex("a", 0)}, 0, []string{"b.fake"}, nil, nil),
		"b.fake": scan([]manifest.Export{ex("b", 0)}, 0, []string{"a.fake"}, nil, nil),
		"c.fake": scan([]manifest.Export{ex("c", 0)}, 0, nil, nil, nil),
	}}
	rep, err := Analyze(context.Background(), lang.NewRegistry(f), repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Waves) != 2 || strings.Join(rep.Waves[0], ",") != "c.fake" || strings.Join(rep.Waves[1], ",") != "a.fake,b.fake" {
		t.Errorf("waves = %v", rep.Waves)
	}
}

func TestReportRendering(t *testing.T) {
	t.Parallel()
	repo, _, reg := fakeRepo(t)
	rep, err := Analyze(context.Background(), reg, repo)
	if err != nil {
		t.Fatal(err)
	}
	md := rep.Markdown()
	for _, want := range []string{"# Porting plan for shop", "Start here: `src/util.fake`", "## Waves", "| `src/util.fake` | js | 1.00 | 1 | 2 | 0 |", "stays in the original: takes a callback", "Could not be read: SyntaxError", "## Dependencies", "| lodash | npm | partial |"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	j, err := rep.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var back Report
	if err := json.Unmarshal(j, &back); err != nil || back.Format != Format || len(back.Units) != len(rep.Units) {
		t.Errorf("JSON round trip: %v", err)
	}
	if j2, _ := rep.JSON(); !bytes.Equal(j, j2) {
		t.Error("JSON is not deterministic")
	}
}

func TestDepmapIsValid(t *testing.T) {
	t.Parallel()
	dm, err := loadDepmap()
	if err != nil {
		t.Fatal(err)
	}
	for _, registry := range []string{"npm", "pypi", "rubygems", "packagist", "maven", "nuget"} {
		if len(dm[registry]) < 20 {
			t.Errorf("%s has only %d entries", registry, len(dm[registry]))
		}
		for name, d := range dm[registry] {
			if d.Go == "" || (d.Fit != FitFull && d.Fit != FitPartial && d.Fit != FitNone) {
				t.Errorf("%s/%s = %+v", registry, name, d)
			}
		}
	}
}

func TestAnalyzeJSSlugGolden(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	rep, err := Analyze(context.Background(), lang.NewRegistry(node.New()), filepath.Join("..", "..", "testdata", "fixtures", "js-slug"))
	if err != nil {
		t.Fatal(err)
	}
	j, err := rep.JSON()
	if err != nil {
		t.Fatal(err)
	}
	goldentest.Check(t, "analyze.json", j)
	if rep.StartHere != "src/slug.js" || len(rep.Units) != 1 || len(rep.Units[0].Exports) != 4 || len(rep.Units[0].Kept) != 1 {
		t.Errorf("report = %+v", rep)
	}
}

func TestMapUnits(t *testing.T) {
	t.Parallel()
	repo := filepath.Join(t.TempDir(), "repo")
	writeFiles(t, repo, "src/a.fake")
	f := &langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"}, Disc: lang.Discovery{ModuleKind: "py", Exports: []manifest.Export{ex("double", 0)}},
		Call: func(fn string, args []value.V, _ int64) langtest.Result { return langtest.OK(args[0]) }}
	reg := lang.NewRegistry(f)
	ctx := context.Background()
	if got, err := MapUnits(ctx, reg, repo); err != nil || len(got) != 0 {
		t.Fatalf("empty repo: %v, %v", got, err)
	}
	res, err := bridge.Bridge(ctx, reg, bridge.Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) MapEntry {
		t.Helper()
		got, mapErr := MapUnits(ctx, reg, repo)
		if mapErr != nil || len(got) != 1 {
			t.Fatalf("MapUnits = %v, %v", got, mapErr)
		}
		if got[0].Recording != want {
			t.Fatalf("recording = %q, want %q (%+v)", got[0].Recording, want, got[0])
		}
		return got[0]
	}
	if e := check("none"); e.Dir != "src_a" || e.Exports != 1 || e.LastDiff != "-" || e.Lang != "py" {
		t.Errorf("entry = %+v", e)
	}
	if _, xerr := record.Run(ctx, reg, record.Options{UnitDir: res.UnitDir}); xerr != nil {
		t.Fatal(xerr)
	}
	if e := check("ok"); e.Cases == 0 || e.Stale {
		t.Errorf("entry = %+v", e)
	}
	if xerr := os.WriteFile(filepath.Join(res.UnitDir, ".go-anything-test"), nil, 0o644); xerr != nil {
		t.Fatal(xerr)
	}
	if err2 := os.MkdirAll(filepath.Join(res.UnitDir, ".go-anything"), 0o755); err2 != nil {
		t.Fatal(err2)
	}
	if err2 := os.WriteFile(filepath.Join(res.UnitDir, ".go-anything", "trend.jsonl"), []byte(`{"port_sha":"x","passed":7,"total":9}`+"\n"), 0o644); err2 != nil {
		t.Fatal(err2)
	}
	if e := check("ok"); e.LastDiff != "7/9" {
		t.Errorf("last diff = %q", e.LastDiff)
	}
	if err2 := os.WriteFile(filepath.Join(repo, "src", "a.fake"), []byte("changed\n"), 0o644); err2 != nil {
		t.Fatal(err2)
	}
	if e := check("stale"); !e.Stale {
		t.Errorf("entry = %+v", e)
	}
	if err2 := os.WriteFile(filepath.Join(repo, "src", "a.fake"), []byte("x\n"), 0o644); err2 != nil {
		t.Fatal(err2)
	}
	casesPath := filepath.Join(res.UnitDir, "cases.jsonl")
	data, _ := os.ReadFile(casesPath)
	if err2 := os.WriteFile(casesPath, data[10:], 0o644); err2 != nil {
		t.Fatal(err2)
	}
	check("tampered")
	if err2 := os.WriteFile(casesPath, nil, 0o644); err2 != nil {
		t.Fatal(err2)
	}
	check("empty")
	if err2 := os.Remove(casesPath); err2 != nil {
		t.Fatal(err2)
	}
	check("none")

	var out bytes.Buffer
	if err2 := WriteMap(&out, []MapEntry{{Dir: "src_a", Lang: "py", Unit: "src/a.fake", Exports: 1, Recording: "ok", LastDiff: "-"}}); err2 != nil || !strings.Contains(out.String(), "src_a") {
		t.Errorf("WriteMap = %q, %v", out.String(), err2)
	}
	out.Reset()
	if err2 := WriteMap(&out, nil); err2 != nil || !strings.Contains(out.String(), "no bridged units") {
		t.Errorf("empty WriteMap = %q, %v", out.String(), err2)
	}
	f.RuntimeErr = lang.ErrRuntimeMissing
	got, err := MapUnits(ctx, reg, repo)
	if err != nil || !strings.HasPrefix(got[0].Recording, "unknown") {
		t.Errorf("missing runtime: %v, %v", got, err)
	}
	if _, err := MapUnits(ctx, lang.NewRegistry(), repo); !errors.Is(err, lang.ErrUnknownLanguage) {
		t.Errorf("unknown language: %v", err)
	}
}

func TestIsTestFileKnowsTheNamingConventions(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"tests.js": true, "test.js": true, "tests.py": true, "spec.ts": true, "words_spec.rb": true, "words_test.rb": true, "test_words.rb": true,
		"slug.test.js": true, "test_colors.py": true, "index.js": false, "ms.js": false, "latest.js": false, "contest.rb": false,
		"words.rb": false, "testing.js": false,
	} {
		if got := isTestFile(name); got != want {
			t.Errorf("isTestFile(%q) = %v, want %v", name, got, want)
		}
	}
}
