package bridge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/langtest"
	"github.com/bakhod1r/go-anything/internal/manifest"
)

func TestGoType(t *testing.T) {
	t.Parallel()
	tests := []struct{ hint, lang, want string }{
		{"string", "py", "string"},
		{"number", "js", "float64"},
		{"float", "py", "float64"},
		{"int", "py", "int64"},
		{"int", "js", "float64"},
		{"bool", "py", "bool"},
		{"bytes", "py", "[]byte"},
		{"dict", "py", "*garuntime.Map"},
		{"set", "py", "garuntime.Set"},
		{"tuple", "py", "garuntime.Tuple"},
		{"list", "py", "[]garuntime.Value"},
		{"list<string>", "py", "[]string"},
		{"list<list<int>>", "py", "[][]int64"},
		{"string?", "py", "garuntime.Value"},
		{"any", "py", "garuntime.Value"},
		{"function", "js", "garuntime.Value"},
		{"mystery", "py", "garuntime.Value"},
	}
	for _, tc := range tests {
		if got := GoType(tc.hint, "", tc.lang); got != tc.want {
			t.Errorf("GoType(%q, %q) = %q, want %q", tc.hint, tc.lang, got, tc.want)
		}
	}
}

func TestConverterMatchesGoType(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"string": "garuntime.ToString", "number": "garuntime.ToFloat64", "int": "garuntime.ToInt64", "bool": "garuntime.ToBool",
		"bytes": "garuntime.ToBytes", "dict": "garuntime.ToMap", "set": "garuntime.ToSet", "tuple": "garuntime.ToTuple",
		"any": "garuntime.ToAny", "list": "garuntime.ToList",
	}
	for hint, want := range tests {
		if got := converter(hint, "", "py"); got != want {
			t.Errorf("converter(%q) = %q, want %q", hint, got, want)
		}
	}
	if got := converter("list<string>", "", "py"); !strings.Contains(got, "[]string") || !strings.Contains(got, "ToSlice(v, garuntime.ToString)") {
		t.Errorf("list converter = %q", got)
	}
}

func fakeRegistry(exports []manifest.Export) (*lang.Registry, *langtest.Fake) {
	f := &langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"}, Disc: lang.Discovery{ModuleKind: "py", Exports: exports}}
	return lang.NewRegistry(f), f
}

func param(name, hint string) manifest.Param {
	return manifest.Param{Name: name, Hint: hint, Native: hint}
}

func sampleExports() []manifest.Export {
	return []manifest.Export{
		{Name: "add_one", File: "src/a.fake", Line: 1, Params: []manifest.Param{param("n", "int")}, ReturnsHint: "int"},
		{Name: "shout", File: "src/a.fake", Line: 5, Params: []manifest.Param{param("text", "string"), {Name: "bang", Hint: "bool", Optional: true, Default: []byte("true")}}, ReturnsHint: "string", Prints: true},
		{Name: "push", File: "src/a.fake", Line: 9, Params: []manifest.Param{param("xs", "list<string>"), param("type", "any")}, ReturnsHint: "list<string>", Mutates: []string{"xs"}},
		{Name: "noargs", File: "src/a.fake", Line: 12, ReturnsHint: "any"},
	}
}

func makeRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "My Repo")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "a.fake"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestBridgeWritesTheLayoutAndStubsBuild(t *testing.T) {
	t.Parallel()
	reg, _ := fakeRegistry(sampleExports())
	repo := makeRepo(t)
	res, err := Bridge(context.Background(), reg, Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	unitDir := filepath.Join(repo, "go", "src_a")
	if res.UnitDir != unitDir {
		t.Fatalf("UnitDir = %s", res.UnitDir)
	}
	for _, f := range []string{
		"go.mod", ".gitignore", "internal/garuntime/value.go", "internal/garuntime/protocol.go", "internal/garuntime/errors.go",
		"internal/garuntime/clock.go", "internal/garuntime/convert.go", "src_a/go-anything.json", "src_a/port.go",
		"src_a/port_test.go", "src_a/dispatch_gen.go", "src_a/cmd/worker/main.go",
	} {
		if _, xerr := os.Stat(filepath.Join(repo, "go", filepath.FromSlash(f))); xerr != nil {
			t.Errorf("missing %s", f)
		}
	}
	if _, xerr := os.Stat(filepath.Join(repo, "go", "internal", "garuntime", "garuntime_test.go")); xerr == nil {
		t.Error("garuntime tests were copied into the user's repo")
	}
	mod, _ := os.ReadFile(filepath.Join(repo, "go", "go.mod"))
	if string(mod) != "module goanything.local/my-repo\n\ngo 1.23\n" {
		t.Errorf("go.mod = %q", mod)
	}
	port, _ := os.ReadFile(filepath.Join(unitDir, "port.go"))
	for _, want := range []string{
		"func AddOne(n int64) (int64, error)",
		"func Shout(out *strings.Builder, text string, bang bool) (string, error)",
		"func Push(xs *[]string, type_ garuntime.Value) ([]string, error)",
		"func Noargs() (garuntime.Value, error)",
		`garuntime.Unported("add_one")`,
	} {
		if !strings.Contains(string(port), want) {
			t.Errorf("port.go lacks %q:\n%s", want, port)
		}
	}
	m, err := LoadManifest(unitDir)
	if err != nil || m.Package != "a" || m.Lang != "py" || m.EndState != "replace" || m.Repo != "../.." {
		t.Fatalf("manifest = %+v, %v", m, err)
	}
	bin, err := Build(context.Background(), unitDir)
	if err != nil {
		t.Fatalf("stubs do not build: %v", err)
	}
	if bin != WorkerPath(unitDir) {
		t.Errorf("worker at %s", bin)
	}
	if _, err := os.Stat(bin); err != nil {
		t.Errorf("worker binary missing: %v", err)
	}
}

func TestBridgeRefusesASecondTime(t *testing.T) {
	t.Parallel()
	reg, _ := fakeRegistry(sampleExports())
	repo := makeRepo(t)
	if _, err := Bridge(context.Background(), reg, Options{Repo: repo, Unit: "src/a.fake"}); err != nil {
		t.Fatal(err)
	}
	_, err := Bridge(context.Background(), reg, Options{Repo: repo, Unit: "src/a.fake"})
	if !errors.Is(err, ErrExists) {
		t.Fatalf("got %v, want ErrExists", err)
	}
}

func TestBridgeRejectsBadUnits(t *testing.T) {
	t.Parallel()
	reg, _ := fakeRegistry(nil)
	repo := makeRepo(t)
	for _, unit := range []string{"../x.fake", "src", "src/missing.fake", "src/a.other"} {
		if _, err := Bridge(context.Background(), reg, Options{Repo: repo, Unit: unit}); err == nil {
			t.Errorf("Bridge(%q) succeeded", unit)
		}
	}
}

func TestBridgeKeepsKeptExports(t *testing.T) {
	t.Parallel()
	f := &langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"}, Disc: lang.Discovery{
		ModuleKind: "py", Exports: sampleExports()[:1], Kept: []manifest.Kept{{Name: "on_tick", Reason: "takes a callback (cb)"}},
	}}
	repo := makeRepo(t)
	res, err := Bridge(context.Background(), lang.NewRegistry(f), Options{Repo: repo, Unit: "src/a.fake", EndState: "bindings"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Manifest.Kept) != 1 || res.Manifest.EndState != "bindings" {
		t.Errorf("manifest = %+v", res.Manifest)
	}
	port, _ := os.ReadFile(filepath.Join(res.UnitDir, "port.go"))
	if strings.Contains(string(port), "OnTick") {
		t.Error("a kept export got a stub")
	}
}

func TestRefreshRewritesAPristineStub(t *testing.T) {
	t.Parallel()
	reg, fake := fakeRegistry(sampleExports())
	repo := makeRepo(t)
	res, err := Bridge(context.Background(), reg, Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	// The original gains a parameter and a new function.
	changed := sampleExports()
	changed[0].Params = append(changed[0].Params, param("by", "int"))
	changed = append(changed, manifest.Export{Name: "extra", File: "src/a.fake", Line: 20, ReturnsHint: "string"})
	fake.Disc.Exports = changed
	r2, err := Refresh(context.Background(), reg, res.UnitDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.Notes) != 0 {
		t.Errorf("notes for a pristine stub: %v", r2.Notes)
	}
	port, _ := os.ReadFile(filepath.Join(res.UnitDir, "port.go"))
	if !strings.Contains(string(port), "func AddOne(n int64, by int64)") || !strings.Contains(string(port), "func Extra()") {
		t.Errorf("port.go was not regenerated:\n%s", port)
	}
	if _, err := Build(context.Background(), res.UnitDir); err != nil {
		t.Fatalf("refreshed stubs do not build: %v", err)
	}
}

func TestRefreshKeepsAnEditedPort(t *testing.T) {
	t.Parallel()
	reg, fake := fakeRegistry(sampleExports())
	repo := makeRepo(t)
	res, err := Bridge(context.Background(), reg, Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	portPath := filepath.Join(res.UnitDir, "port.go")
	port, _ := os.ReadFile(portPath)
	edited := strings.Replace(string(port), `return 0, garuntime.Unported("add_one")`, "return n + 1, nil", 1)
	if edited == string(port) {
		t.Fatal("edit did not apply")
	}
	if xerr := os.WriteFile(portPath, []byte(edited), 0o644); xerr != nil {
		t.Fatal(xerr)
	}
	changed := sampleExports()[1:] // add_one is gone
	changed[0].Params = changed[0].Params[:1]
	changed = append(changed, manifest.Export{Name: "extra", File: "src/a.fake", Line: 20, ReturnsHint: "string"})
	fake.Disc.Exports = changed
	r2, err := Refresh(context.Background(), reg, res.UnitDir)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(portPath)
	if string(after) != edited {
		t.Error("an edited port.go was overwritten")
	}
	joined := strings.Join(r2.Notes, "\n")
	for _, want := range []string{"export add_one is gone", "signature of shout changed", "new export extra"} {
		if !strings.Contains(joined, want) {
			t.Errorf("notes lack %q:\n%s", want, joined)
		}
	}
}

func TestRefreshAndBuildNeedABridgedUnit(t *testing.T) {
	t.Parallel()
	reg, _ := fakeRegistry(nil)
	dir := t.TempDir()
	if _, err := Refresh(context.Background(), reg, dir); !errors.Is(err, ErrNotBridged) {
		t.Errorf("Refresh = %v", err)
	}
	if _, err := Build(context.Background(), dir); !errors.Is(err, ErrNotBridged) {
		t.Errorf("Build = %v", err)
	}
}

func TestBuildReportsCompileErrors(t *testing.T) {
	t.Parallel()
	reg, _ := fakeRegistry(sampleExports())
	repo := makeRepo(t)
	res, err := Bridge(context.Background(), reg, Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	if xerr := os.WriteFile(filepath.Join(res.UnitDir, "broken.go"), []byte("package a\n\nfunc x() { undefined() }\n"), 0o644); xerr != nil {
		t.Fatal(xerr)
	}
	_, err = Build(context.Background(), res.UnitDir)
	if !errors.Is(err, ErrBuild) || !strings.Contains(err.Error(), "undefined") {
		t.Fatalf("got %v", err)
	}
}

func TestNaming(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"src/slug.js": "slug", "src/main.js": "main_port", "x/type.py": "type_port", "a/9lives.py": "u9lives"} {
		if got := packageName(in); got != want {
			t.Errorf("packageName(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"/a/My Repo!": "goanything.local/my-repo", "/a/___": "goanything.local/___", "/a/.": "goanything.local/repo"} {
		if got := moduleName(in); got != want && in != "/a/." {
			t.Errorf("moduleName(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"type": "type_", "out": "out_", "a-b": "a_b", "9x": "p9x", "": "p", "ok": "ok"} {
		if got := goIdent(in); got != want {
			t.Errorf("goIdent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestZeroValues(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"string": `""`, "bool": "false", "float64": "0", "int64": "0", "[]string": "nil", "*garuntime.Map": "nil",
		"garuntime.Value": "nil", "garuntime.Tuple": "garuntime.Tuple{}", "garuntime.Set": "garuntime.Set{}",
	} {
		if got := zeroValue(in); got != want {
			t.Errorf("zeroValue(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBridgeWithNoExportsFailsAndCreatesNothing(t *testing.T) {
	t.Parallel()
	f := &langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"}, Disc: lang.Discovery{
		ModuleKind: "py", Kept: []manifest.Kept{{Name: "on_tick", Reason: "takes a callback (cb)"}},
	}}
	repo := makeRepo(t)
	_, err := Bridge(context.Background(), lang.NewRegistry(f), Options{Repo: repo, Unit: "src/a.fake"})
	if !errors.Is(err, ErrNoExports) {
		t.Fatalf("got %v, want ErrNoExports", err)
	}
	if !strings.Contains(err.Error(), "on_tick") {
		t.Errorf("the message does not say what was kept: %v", err)
	}
	if _, serr := os.Stat(filepath.Join(repo, "go")); serr == nil {
		t.Error("a go/ directory was created for a unit with no exports")
	}
}

func TestRefreshKeepsEditedParamFlags(t *testing.T) {
	t.Parallel()
	reg, _ := fakeRegistry(sampleExports())
	repo := makeRepo(t)
	res, err := Bridge(context.Background(), reg, Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := LoadManifest(res.UnitDir)
	if err != nil {
		t.Fatal(err)
	}
	m.Exports[0].Params[0].Optional = true // the user's edit: add_one's n may be left out
	data, err := manifest.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(res.UnitDir, manifest.File), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err = Refresh(context.Background(), reg, res.UnitDir); err != nil {
		t.Fatal(err)
	}
	after, err := LoadManifest(res.UnitDir)
	if err != nil {
		t.Fatal(err)
	}
	if !after.Exports[0].Params[0].Optional {
		t.Error("refresh threw away the manifest edit")
	}
}
