package cfam

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/manifest"
)

const cSource = `
#include <stdio.h>
#include "x.h"

struct point { int x; };

/* a comment with a { brace */
int add(int a, int b) { return a + b; }
static int hidden(int a) { return a; }
double ratio(const char *s, long n, double *out) { *out = 1.0; return 2.0; }
int total(const int *xs, size_t n) { return n; }
int fill(int *xs, size_t count) { xs[0] = 1; return 0; }
int norm(struct point *p) { return p->x; }
void shout(const char *s) { printf("%s\n", s); }
int env(void) { return getenv("HOME") != NULL; }
int safe(int x) {
    if (x < 0) { errno = EINVAL; return -1; }
    return x;
}
char *writable(char *buf) { return buf; }
int variadic(const char *fmt, ...) { return 0; }
extern "C" {
int inside(int a) { return a; }
}
`

func exportsOf(t *testing.T, src string, cpp bool) (map[string]manifest.Export, map[string]string) {
	t.Helper()
	repo := t.TempDir()
	name := "u.c"
	l := NewC()
	if cpp {
		name, l = "u.cpp", NewCPP()
	}
	if err := os.WriteFile(filepath.Join(repo, name), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := l.Discover(context.Background(), repo, name)
	if err != nil {
		t.Fatal(err)
	}
	exp, kept := map[string]manifest.Export{}, map[string]string{}
	for _, e := range d.Exports {
		exp[e.Name] = e
	}
	for _, k := range d.Kept {
		kept[k.Name] = k.Reason
	}
	return exp, kept
}

func TestDiscoverC(t *testing.T) {
	t.Parallel()
	exp, kept := exportsOf(t, cSource, false)
	if _, ok := exp["hidden"]; ok {
		t.Error("a static function was exported")
	}
	add := exp["add"]
	if len(add.Params) != 2 || add.Params[0].Hint != "int" || add.Params[0].Native != "int" || add.ReturnsHint != "int" {
		t.Errorf("add = %+v", add)
	}
	ratio := exp["ratio"]
	if len(ratio.Params) != 3 || ratio.Params[0].Hint != "string" || ratio.Params[1].Native != "long" || !ratio.Params[2].Out || ratio.Params[2].Hint != "float" ||
		len(ratio.Mutates) != 1 || ratio.Mutates[0] != "out" {
		t.Errorf("ratio = %+v", ratio)
	}
	total := exp["total"]
	if len(total.Params) != 1 || total.Params[0].Hint != "list<int>" || len(total.Mutates) != 0 {
		t.Errorf("total (an array and its length are one parameter) = %+v", total)
	}
	fill := exp["fill"]
	if len(fill.Params) != 1 || len(fill.Mutates) != 1 || fill.Mutates[0] != "xs" {
		t.Errorf("fill = %+v", fill)
	}
	if !exp["shout"].Prints || exp["shout"].ReturnsHint != "any" {
		t.Errorf("shout = %+v", exp["shout"])
	}
	if got := exp["safe"].Throws; len(got) != 1 || got[0].Type != "errno" {
		t.Errorf("safe throws %+v", got)
	}
	if _, ok := exp["inside"]; !ok {
		t.Error("a function inside extern \"C\" was not found")
	}
	for name, want := range map[string]string{"norm": "unsupported type", "env": "environment", "writable": "writable", "variadic": "variable argument"} {
		if !strings.Contains(kept[name], want) {
			t.Errorf("kept[%s] = %q, want it to mention %q", name, kept[name], want)
		}
	}
}

func TestDiscoverCPP(t *testing.T) {
	t.Parallel()
	src := `#include <string>
#include <vector>
std::string up(const std::string &s) { return s; }
std::vector<int> twice(const std::vector<int> &xs) { return xs; }
int bad(std::string &s) { return 1; }
namespace n { int inner(int a) { return a; } }
template <typename T> T id(T v) { return v; }
int count(std::vector<double> xs, bool flag) {
    if (flag) throw std::invalid_argument("x");
    throw std::out_of_range("y");
}
int Widget::method(int a) { return a; }
`
	exp, kept := exportsOf(t, src, true)
	if up := exp["up"]; len(up.Params) != 1 || up.Params[0].Hint != "string" || up.ReturnsHint != "string" {
		t.Errorf("up = %+v", up)
	}
	if tw := exp["twice"]; tw.Params[0].Hint != "list<int>" || tw.ReturnsHint != "list<int>" || tw.Params[0].Native != "int" {
		t.Errorf("twice = %+v", tw)
	}
	c := exp["count"]
	if c.Params[0].Hint != "list<float>" || c.Params[1].Hint != "bool" || len(c.Throws) != 2 || c.Throws[0].Type != "std::invalid_argument" || c.Throws[1].Type != "std::out_of_range" {
		t.Errorf("count = %+v", c)
	}
	if !strings.Contains(kept["bad"], "non-const std::string") {
		t.Errorf("kept[bad] = %q", kept["bad"])
	}
	for _, name := range []string{"inner", "id", "method"} {
		if _, ok := exp[name]; ok {
			t.Errorf("%s was exported", name)
		}
	}
}

func TestIntWidthsFollowLP64(t *testing.T) {
	t.Parallel()
	for native, want := range map[string]string{"int": "int32", "long": "int64", "unsigned char": "uint8", "size_t": "uint64", "int16_t": "int16", "unsigned": "uint32", "char": "int8"} {
		if got, ok := lang.IntWidth("c", native); !ok || got != want {
			t.Errorf("IntWidth(c, %q) = %q, %v; want %q", native, got, ok, want)
		}
	}
	if _, ok := lang.IntWidth("c", "double"); ok {
		t.Error("double has an integer width")
	}
}

func TestRuntimeNeedsTheCompiler(t *testing.T) {
	t.Parallel()
	missing := func(string) (string, error) { return "", errors.New("not found") }
	for _, l := range []*Plugin{NewC().WithEnv(nil, missing), NewCPP().WithEnv(nil, missing)} {
		if _, err := l.Runtime(); !errors.Is(err, lang.ErrRuntimeMissing) {
			t.Errorf("%s: %v", l.ID(), err)
		}
	}
	if exts := NewCPP().Exts(); len(exts) != 3 || NewC().Exts()[0] != ".c" {
		t.Errorf("extensions = %v %v", exts, NewC().Exts())
	}
}

func TestScanFindsIncludesAndRisks(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	write := func(rel, body string) {
		if err := os.WriteFile(filepath.Join(repo, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.c", "#include <stdio.h>\n#include <zlib.h>\n#include \"b.h\"\n#include \"missing.h\"\nint f(void) { system(\"x\"); return rand() + getenv(\"A\")[0]; }\n")
	write("b.h", "int f(void);\n")
	scans, err := NewC().Scan(context.Background(), repo, []string{"a.c"})
	if err != nil || len(scans) != 1 {
		t.Fatalf("%v, %v", scans, err)
	}
	s := scans[0]
	if strings.Join(s.Imports.Local, ",") != "b.h" || strings.Join(s.Imports.External, ",") != "missing,zlib" {
		t.Errorf("imports = %+v", s.Imports)
	}
	if strings.Join(s.Risks, ",") != "environment,randomness,subprocess" || s.EnvReads != 1 {
		t.Errorf("risks = %v env %d", s.Risks, s.EnvReads)
	}
}

func TestHarnessSourceHasOneArmPerExport(t *testing.T) {
	t.Parallel()
	funcs := parseUnit("int add(int a, int b) { return a + b; }\nvoid shout(const char *s) { }\n", false)
	src := harnessSource("/repo/u.c", funcs, false)
	for _, want := range []string{"ga_arm_0", "ga_arm_1", `{"add", ga_arm_0}`, `{"shout", ga_arm_1}`, "#define add __ga_orig_add", `#include "/repo/u.c"`, "ga_arg_int(&args[0], (long long)INT_MIN"} {
		if !strings.Contains(src, want) {
			t.Errorf("harness lacks %q", want)
		}
	}
}

func TestCABIForC(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	goDir := filepath.Join(repo, "go")
	unitDir := filepath.Join(goDir, "mathx")
	for _, d := range []string{unitDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(goDir, "go.mod"), []byte("module goanything.local/r\n\ngo 1.23\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "int add(int a, int b) { return a + b; }\nint divmod(int a, int b, int *rem) { *rem = 0; return a / b; }\nlong total(const int *xs, size_t n) { return 0; }\nvoid say(const char *s) { printf(\"%s\", s); }\nconst char *name(void) { return \"x\"; }\n"
	if err := os.WriteFile(filepath.Join(repo, "m.c"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	p := NewC()
	d, err := p.Discover(context.Background(), repo, "m.c")
	if err != nil {
		t.Fatal(err)
	}
	m := &manifest.Manifest{Unit: "m.c", Lang: "c", Exports: d.Exports}
	files, err := p.WriteCABI(repo, unitDir, m)
	if err != nil || len(files) != 1 {
		t.Fatalf("%v, %v", files, err)
	}
	data, _ := os.ReadFile(files[0])
	got := string(data)
	for _, want := range []string{
		"//go:build cgo", "//export add\nfunc add(p0 C.int, p1 C.int) C.int", "port.Add(v0, v1)", "//export divmod", "*p2 = C.int(v2)", "port.Divmod(v0, v1, &v2)",
		"unsafe.Slice(p0, int(p0n))", "//export say", "defer flush(&sb)", "C.GoString(p0)", "return C.CString(res)", "func main() {}",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("cabi_gen.go lacks %q:\n%s", want, got)
		}
	}
}
