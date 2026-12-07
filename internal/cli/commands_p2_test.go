package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/langtest"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/value"
)

const cliPort = `package a

import "goanything.local/repo/internal/garuntime"

func Double(x garuntime.Value) (garuntime.Value, error) {
	if i, ok := x.(garuntime.Int); ok {
		return i * DELTA, nil
	}
	return nil, garuntime.Errorf("TypeError", "not an int")
}
`

type cliFixture struct {
	repo string
	env  Env
	fake *langtest.Fake
}

func newCLIFixture(t *testing.T) cliFixture {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "a.fake"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &langtest.Fake{
		LangID: lang.PY, Extensions: []string{".fake"},
		Disc: lang.Discovery{ModuleKind: "py", Exports: []manifest.Export{{Name: "double", File: "src/a.fake", Line: 1, ReturnsHint: "any", Params: []manifest.Param{{Name: "x", Hint: "any"}}}}},
		Call: func(_ string, args []value.V, _ int64) langtest.Result {
			if v, ok := args[0].(value.Int); ok {
				return langtest.OK(value.Int(v * 2))
			}
			return langtest.Err("TypeError", "not an int")
		},
	}
	env := fakeEnv(true)
	env.Registry = lang.NewRegistry(f)
	env.Environ = func() []string { return []string{"PATH=/bin"} }
	return cliFixture{repo: repo, env: env, fake: f}
}

func TestAnalyzeCommand(t *testing.T) {
	t.Parallel()
	fx := newCLIFixture(t)
	code, out, errOut := run(t, fx.env, "analyze", fx.repo)
	if code != 0 || !strings.Contains(out, "# Porting plan for repo") || !strings.Contains(out, "`double`") {
		t.Fatalf("markdown: code %d\n%s\n%s", code, out, errOut)
	}
	code, out, _ = run(t, fx.env, "--json", "analyze", fx.repo)
	var rep map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &rep) != nil || rep["format"] != "go-anything/analyze@1" {
		t.Fatalf("json: code %d\n%s", code, out)
	}
	plan := filepath.Join(t.TempDir(), "plan.md")
	code, out, _ = run(t, fx.env, "analyze", fx.repo, "-o", plan)
	data, err := os.ReadFile(plan)
	if code != 0 || err != nil || !strings.Contains(string(data), "Porting plan") || !strings.Contains(out, "wrote") {
		t.Fatalf("-o: code %d, %v\n%s", code, err, out)
	}
	if code, _, _ := run(t, fx.env, "analyze"); code != ExitUsage {
		t.Errorf("no repo: code %d", code)
	}
	if code, _, _ := run(t, fx.env, "analyze", filepath.Join(t.TempDir(), "none")); code != ExitVerdict {
		t.Errorf("missing repo: code %d", code)
	}
}

func TestBridgeRecordDiffFlow(t *testing.T) {
	t.Parallel()
	fx := newCLIFixture(t)
	unitDir := filepath.Join(fx.repo, "go", "src_a")
	var code int
	var out, errOut string
	step := func(args ...string) {
		t.Helper()
		code, out, errOut = run(t, fx.env, args...)
	}
	step("bridge", fx.repo, "src/a.fake", "--end-state", "bindings")
	if code != 0 || !strings.Contains(out, "bridged src/a.fake") {
		t.Fatalf("bridge: code %d\n%s\n%s", code, out, errOut)
	}
	step("bridge", fx.repo, "src/a.fake")
	if code != ExitVerdict || !strings.Contains(errOut, "already bridged") {
		t.Errorf("second bridge: code %d, %s", code, errOut)
	}
	step("bridge", fx.repo, "src/a.fake", "--end-state", "nonsense")
	if code != ExitUsage {
		t.Errorf("bad end state: code %d", code)
	}
	step("bridge", fx.repo)
	if code != ExitUsage {
		t.Errorf("missing unit: code %d", code)
	}

	step("map", fx.repo)
	if code != 0 || !strings.Contains(out, "src_a") || !strings.Contains(out, "recording=none") {
		t.Fatalf("map: code %d\n%s", code, out)
	}
	step("--json", "map", fx.repo)
	var entries []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &entries) != nil || len(entries) != 1 {
		t.Fatalf("map json: code %d\n%s", code, out)
	}

	step("build", unitDir)
	if code != 0 {
		t.Fatalf("build: code %d\n%s", code, errOut)
	}
	step("--json", "build", unitDir)
	if code != 0 || !strings.Contains(out, "src_a-worker") {
		t.Errorf("build json: code %d\n%s", code, out)
	}
	step("record", unitDir, "--max-cases", "20")
	if code != 0 || !strings.Contains(out, "recorded") {
		t.Fatalf("record: code %d\n%s\n%s", code, out, errOut)
	}
	step("--json", "record", unitDir)
	if code != 0 || !strings.Contains(out, `"Cases"`) {
		t.Errorf("record json: code %d\n%s", code, out)
	}
	port := func(delta string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(unitDir, "port.go"), []byte(strings.Replace(cliPort, "DELTA", delta, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	port("2")
	step("diff", unitDir)
	if code != 0 || !strings.Contains(out, "passed") {
		t.Fatalf("diff good: code %d\n%s\n%s", code, out, errOut)
	}
	port("3")
	step("diff", unitDir, "--redact", "--jobs", "2")
	if code != ExitVerdict || !strings.Contains(out, "group ") || !strings.Contains(out, "sha256=") {
		t.Fatalf("diff bad: code %d\n%s", code, out)
	}
	step("--json", "diff", unitDir, "--no-build")
	var res map[string]any
	if code != ExitVerdict || json.Unmarshal([]byte(out), &res) != nil || res["pass"] != false {
		t.Fatalf("diff json: code %d\n%s", code, out)
	}
	step("diff")
	if code != ExitUsage {
		t.Errorf("diff without a unit: code %d", code)
	}

	step("log", fx.repo)
	for _, want := range []string{"bridge", "record", "diff"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

func TestRefreshCommand(t *testing.T) {
	t.Parallel()
	fx := newCLIFixture(t)
	if code, _, _ := run(t, fx.env, "bridge", fx.repo, "src/a.fake"); code != 0 {
		t.Fatal("bridge failed")
	}
	unitDir := filepath.Join(fx.repo, "go", "src_a")
	fx.fake.Disc.Exports[0].Params = append(fx.fake.Disc.Exports[0].Params, manifest.Param{Name: "y", Hint: "int"})
	code, out, errOut := run(t, fx.env, "refresh", unitDir)
	if code != 0 || !strings.Contains(out, "refreshed") {
		t.Fatalf("refresh: code %d\n%s\n%s", code, out, errOut)
	}
	if code, out, _ := run(t, fx.env, "--json", "refresh", unitDir); code != 0 || !strings.Contains(out, `"notes"`) {
		t.Errorf("refresh json: code %d\n%s", code, out)
	}
	if code, _, _ := run(t, fx.env, "refresh"); code != ExitUsage {
		t.Errorf("no unit dir: code %d", code)
	}
	if code, _, _ := run(t, fx.env, "build"); code != ExitUsage {
		t.Errorf("build no unit dir: code %d", code)
	}
	if code, _, _ := run(t, fx.env, "map"); code != ExitUsage {
		t.Errorf("map no repo: code %d", code)
	}
	if code, _, _ := run(t, fx.env, "record"); code != ExitUsage {
		t.Errorf("record no unit dir: code %d", code)
	}
	if code, _, _ := run(t, fx.env, "record", t.TempDir()); code != ExitVerdict {
		t.Errorf("record not bridged: code %d", code)
	}
}

func TestRuntimeMissingExitsThree(t *testing.T) {
	t.Parallel()
	fx := newCLIFixture(t)
	if code, _, _ := run(t, fx.env, "bridge", fx.repo, "src/a.fake"); code != 0 {
		t.Fatal("bridge failed")
	}
	fx.fake.RuntimeErr = lang.ErrRuntimeMissing
	if code, _, errOut := run(t, fx.env, "record", filepath.Join(fx.repo, "go", "src_a")); code != ExitEnv {
		t.Errorf("record without runtime: code %d, %s", code, errOut)
	}
}

func TestInterleavedFlags(t *testing.T) {
	t.Parallel()
	fx := newCLIFixture(t)
	plan := filepath.Join(t.TempDir(), "p.md")
	for _, args := range [][]string{{"analyze", "-o", plan, fx.repo}, {"analyze", fx.repo, "-o", plan}, {"-q", "analyze", "-o", plan, fx.repo}} {
		if code, _, errOut := run(t, fx.env, args...); code != 0 {
			t.Errorf("%v: code %d, %s", args, code, errOut)
		}
	}
	if code, _, _ := run(t, fx.env, "analyze", fx.repo, "--nope"); code != ExitUsage {
		t.Errorf("unknown flag: code %d", code)
	}
}

func TestBridgeWithNoExportsExitsNonZeroAndCreatesNoUnit(t *testing.T) {
	t.Parallel()
	fx := newCLIFixture(t)
	fx.fake.Disc.Exports = nil
	code, _, errOut := run(t, fx.env, "bridge", fx.repo, "src/a.fake")
	if code == 0 || !strings.Contains(errOut, "no exports found") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(fx.repo, "go")); err == nil {
		t.Error("a go/ directory exists after a bridge that found nothing")
	}
}
