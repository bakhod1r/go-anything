package enable

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/diff"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/langtest"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/record"
	"github.com/bakhod1r/go-anything/internal/value"
)

const port = `package a

import "goanything.local/repo/internal/garuntime"

// Double ports double.
func Double(x garuntime.Value) (garuntime.Value, error) {
	if i, ok := x.(garuntime.Int); ok {
		return i * 2, nil
	}
	return nil, garuntime.Errorf("TypeError", "not an int")
}
`

func original(fn string, args []value.V, _ int64) langtest.Result {
	if v, ok := args[0].(value.Int); ok {
		return langtest.OK(value.Int(v * 2))
	}
	return langtest.Err("TypeError", "not an int")
}

type fixture struct {
	repo, unitDir, orig string
	log                 *audit.Log
}

// setup bridges and records a fake Python unit whose original file has the given content.
func setup(t *testing.T, content []byte) fixture {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := filepath.Join(repo, "src", "a.fake")
	if err := os.WriteFile(orig, content, 0o640); err != nil {
		t.Fatal(err)
	}
	exp := manifest.Export{Name: "double", File: "src/a.fake", Line: 1, ReturnsHint: "any", Params: []manifest.Param{{Name: "x", Hint: "any", Native: "any"}}}
	f := &langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"}, Disc: lang.Discovery{ModuleKind: "py", Exports: []manifest.Export{exp}}, Call: original}
	reg := lang.NewRegistry(f)
	res, err := bridge.Bridge(context.Background(), reg, bridge.Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(res.UnitDir, "port.go"), []byte(port), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := record.Run(context.Background(), reg, record.Options{UnitDir: res.UnitDir}); err != nil {
		t.Fatal(err)
	}
	return fixture{repo: repo, unitDir: res.UnitDir, orig: orig, log: &audit.Log{Path: layout.AuditFile(repo), Now: func() time.Time { return time.Unix(0, 0) }, Version: "test"}}
}

// passGate writes a gate event that matches the current port and cases.
func (fx fixture) passGate(t *testing.T, pass bool) {
	t.Helper()
	sha, err := diff.PortSHA(fx.unitDir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(fx.unitDir, cases.RecordedFromFile))
	if err != nil {
		t.Fatal(err)
	}
	rf, err := cases.ParseRecordedFrom(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.log.Append(audit.Event{Cmd: "gate", Unit: filepath.Base(fx.unitDir), Pass: pass, PortSHA: sha, CasesHash: rf.CasesHash}); err != nil {
		t.Fatal(err)
	}
}

func sum(b []byte) [32]byte { return sha256.Sum256(b) }

func TestEnableDisableRestoresByteForByte(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
	}{
		{"ends with a newline", "def double(x):\n    return x * 2\n"},
		{"no final newline", "def double(x):\n    return x * 2"},
		{"empty file", ""},
		{"crlf", "def double(x):\r\n    return x * 2\r\n"},
		{"unicode and blank tail", "# naïve → ok\ndef double(x):\n    return x * 2\n\n\n"},
		{"already holds a similar comment", "# >>> not ours\ndef double(x):\n    return x * 2\n# <<< not ours\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := setup(t, []byte(tc.content))
			fx.passGate(t, true)
			before, _ := os.ReadFile(fx.orig)
			res, err := Enable(context.Background(), Options{UnitDir: fx.unitDir, Audit: fx.log})
			if err != nil {
				t.Fatal(err)
			}
			if res.Forced || res.Shim != "bindings/shim.py" || len(res.Files) != 1 {
				t.Errorf("result = %+v", res)
			}
			edited, _ := os.ReadFile(fx.orig)
			text := string(edited)
			if !strings.HasPrefix(text, tc.content) || !strings.Contains(text, "# >>> go-anything:src_a on -- remove with `go-anything disable go/src_a`; do not edit inside\n") ||
				!strings.HasSuffix(text, "# <<< go-anything:src_a\n") || !strings.Contains(text, `double = __ga_mod.bind("double", double)`) {
				t.Fatalf("edited file:\n%s", text)
			}
			if on, oerr := Enabled(fx.unitDir); oerr != nil || !on {
				t.Errorf("Enabled = %v, %v", on, oerr)
			}
			if _, eerr := Enable(context.Background(), Options{UnitDir: fx.unitDir}); !errors.Is(eerr, ErrAlreadyEnabled) {
				t.Errorf("second enable = %v", eerr)
			}
			if _, serr := os.Stat(filepath.Join(fx.unitDir, "bindings", "shim.py")); serr != nil {
				t.Errorf("no shim: %v", serr)
			}
			dres, err := Disable(context.Background(), Options{UnitDir: fx.unitDir, Audit: fx.log})
			if err != nil || !dres.Restored || len(dres.Notes) != 0 {
				t.Fatalf("disable = %+v, %v", dres, err)
			}
			after, _ := os.ReadFile(fx.orig)
			if sum(before) != sum(after) || !bytes.Equal(before, after) {
				t.Errorf("file differs after disable:\n%q\nwant\n%q", after, before)
			}
			if st, err := os.Stat(fx.orig); err != nil || st.Mode().Perm() != 0o640 {
				t.Errorf("mode = %v, %v", st.Mode(), err)
			}
			if _, err := Disable(context.Background(), Options{UnitDir: fx.unitDir}); !errors.Is(err, ErrNotEnabled) {
				t.Errorf("second disable = %v", err)
			}
		})
	}
}

func TestEnableNeedsAPassingGate(t *testing.T) {
	t.Parallel()
	fx := setup(t, []byte("def double(x):\n    return x * 2\n"))
	ctx := context.Background()
	untouched := func() {
		t.Helper()
		if got, _ := os.ReadFile(fx.orig); string(got) != "def double(x):\n    return x * 2\n" {
			t.Fatalf("a refused enable edited the original:\n%s", got)
		}
	}
	if _, err := Enable(ctx, Options{UnitDir: fx.unitDir}); !errors.Is(err, ErrNotGated) || !strings.Contains(err.Error(), "no gate run") {
		t.Fatalf("no gate: %v", err)
	}
	untouched()
	fx.passGate(t, false)
	if _, err := Enable(ctx, Options{UnitDir: fx.unitDir}); !errors.Is(err, ErrNotGated) || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("failed gate: %v", err)
	}
	fx.passGate(t, true)
	if err := os.WriteFile(filepath.Join(fx.unitDir, "port.go"), []byte(port+"\n// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Enable(ctx, Options{UnitDir: fx.unitDir}); !errors.Is(err, ErrNotGated) || !strings.Contains(err.Error(), "port changed") {
		t.Fatalf("changed port: %v", err)
	}
	untouched()
	res, err := Enable(ctx, Options{UnitDir: fx.unitDir, Force: true, Audit: fx.log})
	if err != nil || !res.Forced {
		t.Fatalf("forced enable = %+v, %v", res, err)
	}
	var forced bool
	for e, err := range audit.Read(layout.AuditFile(fx.repo)) {
		if err != nil {
			t.Fatal(err)
		}
		if e.Cmd == "enable" && e.Pass && strings.Contains(e.Detail, "FORCED") {
			forced = true
		}
	}
	if !forced {
		t.Error("the forced enable is not in the audit log")
	}
}

func TestDisableReportsAnEditedFile(t *testing.T) {
	t.Parallel()
	fx := setup(t, []byte("def double(x):\n    return x * 2\n"))
	if _, err := Enable(context.Background(), Options{UnitDir: fx.unitDir, Force: true}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(fx.orig)
	if err := os.WriteFile(fx.orig, append([]byte("# a later edit\n"), data...), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Disable(context.Background(), Options{UnitDir: fx.unitDir})
	if err != nil || res.Restored || len(res.Notes) != 1 {
		t.Fatalf("disable = %+v, %v", res, err)
	}
	if got, _ := os.ReadFile(fx.orig); string(got) != "# a later edit\ndef double(x):\n    return x * 2\n" {
		t.Errorf("file = %q", got)
	}
}

func TestUnsupportedLanguage(t *testing.T) {
	t.Parallel()
	if _, err := ShimFile("zz"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("ShimFile(zz) = %v", err)
	}
	if _, _, err := bindLines(&manifest.Manifest{Lang: "zz"}, "", "./x"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("bindLines(zz) = %v", err)
	}
}

func TestRubyBindLines(t *testing.T) {
	t.Parallel()
	m := &manifest.Manifest{Lang: "rb", Exports: []manifest.Export{{Name: "word_count"}, {Name: "mean"}}}
	lines, comment, err := bindLines(m, "", "./../go/words/bindings/go_anything.rb")
	if err != nil || comment != "#" || len(lines) != 2 {
		t.Fatalf("lines = %q, %q, %v", lines, comment, err)
	}
	if lines[0] != `require File.expand_path("../go/words/bindings/go_anything.rb", __dir__)` || lines[1] != "GoAnything.bind([:word_count, :mean])" {
		t.Errorf("lines = %q", lines)
	}
}

func TestPHPRenameRoundTrip(t *testing.T) {
	t.Parallel()
	m := &manifest.Manifest{Lang: "php", Unit: "slug.php", Exports: []manifest.Export{{Name: "slugify"}, {Name: "mean"}}}
	src := "<?php\n\nfunction slugify(string $s): string { return $s; }\n  function  &mean(array $xs) { return 1; }\n"
	renamed, err := renameOriginals(m, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"function __ga_orig_slugify(", "function  &__ga_orig_mean("} {
		if !strings.Contains(string(renamed), want) {
			t.Errorf("renamed source lacks %q:\n%s", want, renamed)
		}
	}
	if got := restoreOriginals("php", renamed); string(got) != src {
		t.Errorf("restore = %q, want %q", got, src)
	}
	lines, comment, err := bindLines(m, src, "./../go/slug/bindings/GoAnything.php")
	if err != nil || comment != "//" || len(lines) != 3 {
		t.Fatalf("lines = %q, %v", lines, err)
	}
	if want := `function slugify(...$args) { return \GoAnything::dispatch("slugify", $args, function () use ($args) { return __ga_orig_slugify(...$args); }); }`; lines[1] != want {
		t.Errorf("wrapper = %q", lines[1])
	}
}

func TestPHPRenameRefusals(t *testing.T) {
	t.Parallel()
	exp := []manifest.Export{{Name: "f"}}
	tests := map[string]string{
		"missing":        "<?php\nfunction g() {}\n",
		"declared twice": "<?php\nfunction f() {}\nfunction f() {}\n",
		"closing tag":    "<?php\nfunction f() {}\n?>\nhtml\n",
	}
	for name, src := range tests {
		if _, err := renameOriginals(&manifest.Manifest{Lang: "php", Unit: "a.php", Exports: exp}, []byte(src)); !errors.Is(err, ErrCannotRebind) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	byRef := []manifest.Export{{Name: "f", Mutates: []string{"xs"}}}
	if _, err := renameOriginals(&manifest.Manifest{Lang: "php", Unit: "a.php", Exports: byRef}, []byte("<?php\nfunction f(&$xs) {}\n")); !errors.Is(err, ErrCannotRebind) {
		t.Errorf("by-reference: err = %v", err)
	}
	if got, err := renameOriginals(&manifest.Manifest{Lang: "py"}, []byte("x")); err != nil || string(got) != "x" {
		t.Errorf("another language: %q, %v", got, err)
	}
}

func TestJSBindLines(t *testing.T) {
	t.Parallel()
	exp := func(names ...string) []manifest.Export {
		var out []manifest.Export
		for _, n := range names {
			out = append(out, manifest.Export{Name: n})
		}
		return out
	}
	tests := []struct {
		name    string
		kind    string
		src     string
		exports []manifest.Export
		want    []string // substrings of the joined lines
		wantErr string   // substring of the error; empty means none
	}{
		{"esm functions", "esm", "export function a() {}\nexport async function b() {}\n", exp("a", "b"),
			[]string{`import { __gaBind } from "./s.mjs";`, `a = __gaBind("a", a);`, `b = __gaBind("b", b);`}, ""},
		{"esm let and var", "esm", "export let a = () => 1;\nexport var b = () => 2;\n", exp("a", "b"), []string{`a = __gaBind("a", a);`, `b = __gaBind("b", b);`}, ""},
		{"esm async option", "esm", "export function a() {}\n", []manifest.Export{{Name: "a", Async: true}}, []string{`__gaBind("a", a, { async: true })`}, ""},
		{"esm export const", "esm", "export const a = () => 1;\n", exp("a"), nil, "`export const a`"},
		{"esm re-export", "esm", "export { a } from './b.js';\n", exp("a"), nil, "no function or let declaration"},
		{"cjs function", "cjs", "function a() {}\nmodule.exports = { a };\n", exp("a"), []string{`const { __gaBind } = require("./s.mjs");`, `a = __gaBind("a", a);`, `module.exports.a = a;`}, ""},
		{"cjs property", "cjs", "exports.a = function () {};\n", exp("a"), []string{`module.exports.a = __gaBind("a", module.exports.a);`}, ""},
		{"cjs const", "cjs", "const a = () => 1;\nmodule.exports = { a };\n", exp("a"), []string{`module.exports.a = __gaBind("a", module.exports.a);`}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lines, err := jsLines(&manifest.Manifest{Lang: "js", ModuleKind: tc.kind, Unit: "src/u.js", Exports: tc.exports}, tc.src, "./s.mjs")
			if tc.wantErr != "" {
				if !errors.Is(err, ErrCannotRebind) || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(lines, "\n")
			for _, w := range tc.want {
				if !strings.Contains(joined, w) {
					t.Errorf("lines lack %q:\n%s", w, joined)
				}
			}
		})
	}
}

func TestMarkersAreUnitSpecific(t *testing.T) {
	t.Parallel()
	a := renderBlock("src_a", "//", []string{"x = 1;"})
	b := renderBlock("src_a2", "//", []string{"y = 2;"})
	data := append(append([]byte("keep\n"), a...), b...)
	rest, found, _ := stripUnitBlock(data, "src_a")
	if !found || string(rest) != "keep\n"+string(b) {
		t.Errorf("rest = %q, found %v", rest, found)
	}
	if !hasBlock(data, "src_a2") || hasBlock([]byte("keep\n"), "src_a") {
		t.Error("hasBlock is wrong")
	}
	if got, err := relImport("/r/src", "/r/go/u/bindings/shim.mjs"); err != nil || got != "../go/u/bindings/shim.mjs" {
		t.Errorf("relImport = %q, %v", got, err)
	}
	if got, _ := relImport("/r", "/r/go/shim.mjs"); got != "./go/shim.mjs" {
		t.Errorf("relImport = %q", got)
	}
}

func TestFingerprintIgnoresTheBlock(t *testing.T) {
	t.Parallel()
	orig := []byte("def double(x):\n    return x * 2")
	block := renderBlock("src_a", "#", []string{"import os as __ga_os"})
	edited := append(append(append([]byte(nil), orig...), '\n'), block...)
	if got := record.StripBlock(edited); string(got) != string(orig)+"\n" {
		t.Errorf("StripBlock = %q", got)
	}
}

func TestGuardsAreRemovableLines(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, lang, unit, src string
		exports               []manifest.Export
		want                  []string
	}{
		{
			"java", "java", "src/Text.java",
			"public class Text {\n    public static int multiply(int a, int b) {\n        return a * b;\n    }\n\n    public static String cut(String s, final int n) throws Exception\n    {\n        return s;\n    }\n\n    public static void show(java.util.List<String> xs) {\n        System.out.println(xs);\n    }\n}\n",
			[]manifest.Export{{Name: "multiply"}, {Name: "cut"}, {Name: "show"}},
			[]string{
				`if (goanything.GoAnything.takes("multiply")) { return (Integer) goanything.GoAnything.call(Text.class, "multiply", new Class<?>[] {int.class, int.class}, int.class, a, b); }`,
				`if (goanything.GoAnything.takes("cut")) { return (String) goanything.GoAnything.call(Text.class, "cut", new Class<?>[] {String.class, int.class}, String.class, s, n); }`,
				`if (goanything.GoAnything.takes("show")) { goanything.GoAnything.call(Text.class, "show", new Class<?>[] {java.util.List.class}, void.class, xs); return; }`,
			},
		},
		{
			"kotlin", "kt", "src/Text.kt",
			"package demo\n\nfun multiply(a: Int, b: Int): Int {\n    return a * b\n}\n\nfun greet(name: String?) {\n    println(name)\n}\n",
			[]manifest.Export{{Name: "multiply"}, {Name: "greet"}},
			[]string{
				`if (goanything.GoAnything.takes("multiply")) { return goanything.GoAnything.call(Class.forName("demo.TextKt"), "multiply", arrayOf<Class<*>>(Int::class.javaPrimitiveType!!, Int::class.javaPrimitiveType!!), Int::class.javaPrimitiveType!!, a, b) as Int }`,
				`if (goanything.GoAnything.takes("greet")) { goanything.GoAnything.call(Class.forName("demo.TextKt"), "greet", arrayOf<Class<*>>(String::class.java), Void.TYPE, name); return }`,
			},
		},
		{
			"csharp", "cs", "src/Text.cs",
			"public static class Text\n{\n    public static int Multiply(int a, int b)\n    {\n        return a * b;\n    }\n\n    public static string Cut(string s, int n = 3)\n    {\n        return s;\n    }\n}\n",
			[]manifest.Export{{Name: "Multiply"}, {Name: "Cut"}},
			[]string{
				`if (GoAnything.Takes("Multiply")) { return (int)GoAnything.Call(typeof(Text), "Multiply", new System.Type[] {typeof(int), typeof(int)}, typeof(int), a, b); }`,
				`if (GoAnything.Takes("Cut")) { return (string)GoAnything.Call(typeof(Text), "Cut", new System.Type[] {typeof(string), typeof(int)}, typeof(string), s, n); }`,
			},
		},
	}
	tests = append(tests, struct {
		name, lang, unit, src string
		exports               []manifest.Export
		want                  []string
	}{
		"csharp arrays and attributes", "cs", "src/Text.cs",
		"public static class Text\n{\n    public static double Mean(double[] xs)\n    {\n        return 0;\n    }\n\n    public static int Sum([System.Diagnostics.CodeAnalysis.NotNull] int[,] grid, string[] names)\n    {\n        return 0;\n    }\n}\n",
		[]manifest.Export{{Name: "Mean"}, {Name: "Sum"}},
		[]string{
			`new System.Type[] {typeof(double[])}, typeof(double), xs)`,
			`new System.Type[] {typeof(int[,]), typeof(string[])}, typeof(int), grid, names)`,
		},
	})
	for _, tc := range tests {
		m := &manifest.Manifest{Lang: tc.lang, Unit: tc.unit, Exports: tc.exports}
		got, err := insertGuards(m, "src_text", []byte(tc.src))
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(string(got), want) {
				t.Errorf("%s: no guard %q in\n%s", tc.name, want, got)
			}
		}
		if !hasBlock(got, "src_text") || strings.Count(string(got), ">>> go-anything:src_text") != len(tc.exports) {
			t.Errorf("%s: wrong number of blocks:\n%s", tc.name, got)
		}
		back, found, _ := stripUnitBlock(got, "src_text")
		if !found || string(back) != tc.src {
			t.Errorf("%s: stripping the guards does not restore the file:\n%s", tc.name, back)
		}
	}
}

func TestGuardRefusals(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		lang, src string
		e         manifest.Export
	}{
		"java one line body": {"java", "public class T {\n    public static int f(int a) { return a; }\n}\n", manifest.Export{Name: "f"}},
		"java varargs":       {"java", "public class T {\n    public static int f(int... a) {\n        return 0;\n    }\n}\n", manifest.Export{Name: "f"}},
		"java missing":       {"java", "public class T {\n}\n", manifest.Export{Name: "f"}},
		"java overloaded":    {"java", "public class T {\n    public static int f(int a) {\n        return 0;\n    }\n    public static int f(long a) {\n        return 0;\n    }\n}\n", manifest.Export{Name: "f"}},
		"java mutates":       {"java", "public class T {\n    public static void f(int[] a) {\n        a[0] = 1;\n    }\n}\n", manifest.Export{Name: "f", Mutates: []string{"a"}}},
		"kotlin expression":  {"kt", "fun f(a: Int): Int = a\n", manifest.Export{Name: "f"}},
		"kotlin odd type":    {"kt", "fun f(a: Foo): Int {\n    return 1\n}\n", manifest.Export{Name: "f"}},
		"csharp expression":  {"cs", "public static class T\n{\n    public static int F(int a) => a;\n}\n", manifest.Export{Name: "F"}},
		"csharp ref":         {"cs", "public static class T\n{\n    public static void F(ref int a)\n    {\n    }\n}\n", manifest.Export{Name: "F"}},
		"csharp async":       {"cs", "public static class T\n{\n    public static async Task<int> F(int a)\n    {\n        return 1;\n    }\n}\n", manifest.Export{Name: "F"}},
	}
	for name, tc := range tests {
		m := &manifest.Manifest{Lang: tc.lang, Unit: "src/T.x", Exports: []manifest.Export{tc.e}}
		if _, err := insertGuards(m, "u", []byte(tc.src)); !errors.Is(err, ErrCannotRebind) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestCgoBlocks(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel, text string) string {
		p := filepath.Join(repo, rel)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	unitFile := write("src/m.c", "int f(void) { return 1; }\n")
	archive := filepath.Join(repo, "go", "bin", "libga_m.a")
	m := &manifest.Manifest{Lang: "c", Unit: "src/m.c", Exports: []manifest.Export{{Name: "f"}, {Name: "g"}}}

	block := string(cgoUnitBlock("m", m))
	for _, want := range []string{"// >>> go-anything:m on", "#ifdef GO_ANYTHING_ON", "#define f __ga_orig_f", "#define g __ga_orig_g", "#endif", "// <<< go-anything:m"} {
		if !strings.Contains(block, want) {
			t.Errorf("unit block lacks %q:\n%s", want, block)
		}
	}
	back, found, _ := stripUnitBlock([]byte(block+"int f(void) { return 1; }\n"), "m")
	if !found || string(back) != "int f(void) { return 1; }\n" {
		t.Errorf("stripping the unit block gives %q", back)
	}

	if f, _ := findBuildFile(repo, unitFile); f != "" {
		t.Errorf("found %s in a repo with no build file", f)
	}
	mk := write("Makefile", "all:\n\ttrue\n")
	if f, kind := findBuildFile(repo, unitFile); f != mk || kind != "make" {
		t.Errorf("findBuildFile = %q, %q", f, kind)
	}
	got, err := buildBlock("make", mk, unitFile, archive, "m")
	if err != nil || !strings.Contains(string(got), "CFLAGS += -DGO_ANYTHING_ON") || !strings.Contains(string(got), "LDLIBS += go/bin/libga_m.a -lpthread") {
		t.Errorf("make block = %q, %v", got, err)
	}

	cm := write("CMakeLists.txt", "project(x)\nadd_executable(app main.c m.c)\nadd_executable(other o.c)\nadd_library(lib m.c)\n")
	if werr := os.WriteFile(mk, nil, 0o644); werr != nil {
		t.Fatal(werr)
	}
	got, err = buildBlock("cmake", cm, unitFile, archive, "m")
	text := string(got)
	if err != nil || !strings.Contains(text, "target_compile_definitions(app PRIVATE GO_ANYTHING_ON)") || strings.Contains(text, "other") || strings.Contains(text, "(lib ") {
		t.Errorf("cmake block = %q, %v", got, err)
	}
	if _, err := buildBlock("cmake", write("CMakeLists.txt", "project(x)\n"), unitFile, archive, "m"); !errors.Is(err, ErrCannotRebind) {
		t.Errorf("a CMakeLists with no executable: %v", err)
	}
}

func TestRubyEnableBindsModuleMethodsByOwner(t *testing.T) {
	t.Parallel()
	m := &manifest.Manifest{Lang: "rb", Exports: []manifest.Export{{Name: "top"}, {Name: "split", Owner: "Shell"}, {Name: "join", Owner: "Shell"}}}
	lines, _, err := bindLines(m, "", "./x")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"GoAnything.bind([:top])", "GoAnything.bind_module(Shell, [:split, :join])"} {
		if !strings.Contains(joined, want) {
			t.Errorf("lines lack %q:\n%s", want, joined)
		}
	}
}

func TestJSEnableRebindsAModuleThatIsAFunction(t *testing.T) {
	t.Parallel()
	m := &manifest.Manifest{Lang: "js", ModuleKind: "cjs", Exports: []manifest.Export{{Name: "ms"}}}
	lines, _, err := bindLines(m, "module.exports = function (val, options) {\n  return val;\n};\n", "./go/x/bindings/shim.mjs")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "module.exports = __gaBind(\"ms\", __ga_orig)") || strings.Contains(joined, "module.exports.ms") {
		t.Errorf("lines:\n%s", joined)
	}
	lines, _, err = bindLines(m, "module.exports = { ms: function () {} };\n", "./x")
	if err != nil || !strings.Contains(strings.Join(lines, "\n"), "module.exports.ms = __gaBind") {
		t.Errorf("an object export: %v\n%v", err, lines)
	}
}
