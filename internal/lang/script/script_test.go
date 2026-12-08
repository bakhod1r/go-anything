package script_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/java"
	"github.com/bakhod1r/go-anything/internal/lang/kotlin"
	"github.com/bakhod1r/go-anything/internal/lang/node"
	"github.com/bakhod1r/go-anything/internal/lang/php"
	"github.com/bakhod1r/go-anything/internal/lang/python"
	"github.com/bakhod1r/go-anything/internal/lang/ruby"
	"github.com/bakhod1r/go-anything/internal/lang/script"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/value"
)

func fixture(name string) string {
	return filepath.Join("..", "..", "..", "testdata", "fixtures", name)
}

func need(t *testing.T, program string) {
	t.Helper()
	if _, err := exec.LookPath(program); err != nil {
		t.Skipf("%s is not installed", program)
	}
}

type paramWant struct {
	name, hint string
	optional   bool
}

func checkExport(t *testing.T, d lang.Discovery, name string, params []paramWant, returns string, throws []string) {
	t.Helper()
	for _, e := range d.Exports {
		if e.Name != name {
			continue
		}
		if len(e.Params) != len(params) {
			t.Errorf("%s: %d params, want %d", name, len(e.Params), len(params))
			return
		}
		for i, p := range params {
			g := e.Params[i]
			if g.Name != p.name || g.Hint != p.hint || g.Optional != p.optional {
				t.Errorf("%s param %d = %s %s %v, want %v", name, i, g.Name, g.Hint, g.Optional, p)
			}
		}
		if e.ReturnsHint != returns {
			t.Errorf("%s returns %q, want %q", name, e.ReturnsHint, returns)
		}
		var got []string
		for _, th := range e.Throws {
			got = append(got, th.Type)
		}
		if strings.Join(got, ",") != strings.Join(throws, ",") {
			t.Errorf("%s throws %v, want %v", name, got, throws)
		}
		if e.GoName == "" || e.File == "" || e.Line == 0 {
			t.Errorf("%s lacks go name, file or line: %+v", name, e)
		}
		return
	}
	t.Errorf("export %q not found in %v", name, d.Exports)
}

func TestDiscoverNodeJS(t *testing.T) {
	need(t, "node")
	d, err := node.New().Discover(context.Background(), fixture("js-slug"), "src/slug.js")
	if err != nil {
		t.Fatal(err)
	}
	if d.ModuleKind != "esm" || len(d.Exports) != 4 {
		t.Fatalf("kind %q, %d exports", d.ModuleKind, len(d.Exports))
	}
	checkExport(t, d, "slugify", []paramWant{{"s", "string", false}, {"sep", "string", true}}, "string", []string{"TypeError"})
	checkExport(t, d, "truncate", []paramWant{{"s", "string", false}, {"n", "number", false}}, "string", []string{"TypeError", "RangeError"})
	checkExport(t, d, "mean", []paramWant{{"xs", "list<number>", false}}, "number", []string{"RangeError"})
	checkExport(t, d, "jitter", []paramWant{{"n", "number", false}}, "number", nil)
	if len(d.Kept) != 1 || d.Kept[0].Name != "mapWords" || !strings.Contains(d.Kept[0].Reason, "callback") {
		t.Errorf("kept = %v", d.Kept)
	}
	if string(d.Exports[0].Params[1].Default) != `"-"` {
		t.Errorf("default = %s", d.Exports[0].Params[1].Default)
	}
}

func TestDiscoverNodeTypeScript(t *testing.T) {
	need(t, "node")
	d, err := node.New().Discover(context.Background(), fixture("ts-text"), "src/text.ts")
	if err != nil {
		t.Fatal(err)
	}
	checkExport(t, d, "wordCount", []paramWant{{"text", "string", false}}, "number", nil)
	checkExport(t, d, "capitalize", []paramWant{{"text", "string", false}, {"all", "bool", true}}, "string", nil)
	checkExport(t, d, "repeat", []paramWant{{"text", "string", false}, {"times", "number", false}}, "string", []string{"TypeError", "RangeError"})
}

func TestDiscoverPython(t *testing.T) {
	need(t, "python3")
	d, err := python.New().Discover(context.Background(), fixture("py-colors"), "colors.py")
	if err != nil {
		t.Fatal(err)
	}
	if d.ModuleKind != "py" || len(d.Exports) != 5 {
		t.Fatalf("kind %q, %d exports", d.ModuleKind, len(d.Exports))
	}
	checkExport(t, d, "rgb_to_hex", []paramWant{{"r", "int", false}, {"g", "int", false}, {"b", "int", false}}, "string", []string{"ValueError"})
	checkExport(t, d, "hex_to_rgb", []paramWant{{"h", "string", false}}, "tuple", []string{"ValueError"})
	checkExport(t, d, "blend", []paramWant{{"a", "float", false}, {"b", "float", false}, {"t", "float", true}}, "float", []string{"ValueError"})
	checkExport(t, d, "luminance", []paramWant{{"rgb", "list<int>", false}}, "float", []string{"ValueError"})
	checkExport(t, d, "palette", []paramWant{{"colors", "list<string>", false}, {"names", "dict", false}}, "list<string>", nil)
	for _, e := range d.Exports {
		if e.Name == "palette" && (len(e.Mutates) != 1 || e.Mutates[0] != "colors") {
			t.Errorf("palette mutates %v", e.Mutates)
		}
	}
}

func TestDiscoverRuby(t *testing.T) {
	need(t, "ruby")
	d, err := ruby.New().Discover(context.Background(), fixture("rb-words"), "words.rb")
	if err != nil {
		t.Fatal(err)
	}
	if d.ModuleKind != "rb" || len(d.Exports) != 4 || len(d.Kept) != 0 {
		t.Fatalf("kind %q, %d exports, kept %v", d.ModuleKind, len(d.Exports), d.Kept)
	}
	checkExport(t, d, "word_count", []paramWant{{"text", "string", false}}, "int", nil)
	checkExport(t, d, "repeat_text", []paramWant{{"text", "string", false}, {"n", "int", false}}, "string", []string{"ArgumentError", "RangeError"})
	checkExport(t, d, "mean", []paramWant{{"xs", "list<float>", false}}, "float", []string{"ZeroDivisionError"})
	checkExport(t, d, "join_words", []paramWant{{"words", "list<string>", false}, {"sep", "string", true}}, "string", nil)
	if string(d.Exports[3].Params[1].Default) != `"-"` {
		t.Errorf("default = %s", d.Exports[3].Params[1].Default)
	}
}

func TestRubyKeepsWhatItCannotCall(t *testing.T) {
	need(t, "ruby")
	repo := t.TempDir()
	src := `class Box; end
module Util; end
def ok(a, b = 2)
  a + b
end
def splat(*xs) = xs
def kw(a:, b: 1) = a
def block_taker(&blk) = blk
def yielder(a)
  yield a
end
def env_reader
  ENV['HOME']
end
def with_callback(callback)
  callback.call
end
def _private_helper = 1
def mutator(list)
  list << 1
  puts 'x'
end
`
	if err := os.WriteFile(filepath.Join(repo, "u.rb"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := ruby.New().Discover(context.Background(), repo, "u.rb")
	if err != nil {
		t.Fatal(err)
	}
	var exp []string
	for _, e := range d.Exports {
		exp = append(exp, e.Name)
	}
	if strings.Join(exp, ",") != "ok,mutator" {
		t.Errorf("exports = %v", exp)
	}
	got := map[string]string{}
	for _, k := range d.Kept {
		got[k.Name] = k.Reason
	}
	for name, want := range map[string]string{
		"Box": "class or module", "Util": "class or module", "splat": "*args", "kw": "keyword", "block_taker": "block",
		"yielder": "yields", "env_reader": "ENV", "with_callback": "callback",
	} {
		if !strings.Contains(got[name], want) {
			t.Errorf("kept[%s] = %q, want it to mention %q", name, got[name], want)
		}
	}
	for _, e := range d.Exports {
		if e.Name == "mutator" && (len(e.Mutates) != 1 || e.Mutates[0] != "list" || !e.Prints) {
			t.Errorf("mutator = %+v", e)
		}
		if e.Name == "ok" && (e.Params[1].Hint != "int" || !e.Params[1].Optional) {
			t.Errorf("ok params = %+v", e.Params)
		}
	}
}

func TestRubyScanFindsRequiresAndRisks(t *testing.T) {
	need(t, "ruby")
	repo := t.TempDir()
	for rel, body := range map[string]string{
		"a.rb":     "require 'json'\nrequire 'nokogiri'\nrequire_relative 'b'\nrequire_relative 'lib/c'\nX = ENV['K']\ndef f = Time.now\ndef g(s) = s =~ /x/\n",
		"b.rb":     "def b = 1\n",
		"lib/c.rb": "def c = 1\n",
	} {
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	scans, err := ruby.New().Scan(context.Background(), repo, []string{"a.rb"})
	if err != nil || len(scans) != 1 {
		t.Fatalf("scans = %v, %v", scans, err)
	}
	s := scans[0]
	if strings.Join(s.Imports.Local, ",") != "b.rb,lib/c.rb" || strings.Join(s.Imports.External, ",") != "nokogiri" {
		t.Errorf("imports = %+v", s.Imports)
	}
	if !s.Regex || s.EnvReads != 1 || strings.Join(s.Risks, ",") != "clock,environment" {
		t.Errorf("scan = regex %v env %d risks %v", s.Regex, s.EnvReads, s.Risks)
	}
}

func TestDiscoverJava(t *testing.T) {
	need(t, "javac")
	d, err := java.New().Discover(context.Background(), fixture("java-strings"), "src/Text.java")
	if err != nil {
		t.Fatal(err)
	}
	if d.ModuleKind != "java" || len(d.Exports) != 5 || len(d.Kept) != 0 {
		t.Fatalf("kind %q, %d exports, kept %v", d.ModuleKind, len(d.Exports), d.Kept)
	}
	checkExport(t, d, "utf16Length", []paramWant{{"s", "string", false}}, "int", nil)
	checkExport(t, d, "truncate", []paramWant{{"s", "string", false}, {"n", "int", false}}, "string", []string{"java.lang.IllegalArgumentException"})
	checkExport(t, d, "multiply", []paramWant{{"a", "int", false}, {"b", "int", false}}, "int", nil)
	checkExport(t, d, "mean", []paramWant{{"xs", "list<float>", false}}, "float", []string{"java.lang.IllegalArgumentException"})
	for _, e := range d.Exports {
		if e.Name == "multiply" && (e.Params[0].Native != "int" || e.Params[1].Native != "int") {
			t.Errorf("multiply natives = %+v", e.Params)
		}
	}
}

func TestJavaKeepsWhatItCannotCall(t *testing.T) {
	need(t, "javac")
	repo := t.TempDir()
	src := `import java.util.function.Function;
import java.util.List;

public class U {
    public static int ok(int a, long b) { return a; }
    public static int many(int... xs) { return 0; }
    public static int over(int a) { return a; }
    public static int over(String a) { return 0; }
    public static String apply(Function<String, String> f) { return f.apply("x"); }
    public static Object custom(U u) { return u; }
    public static String env() { return System.getenv("HOME"); }
    public static void fill(int[] xs) {
        xs[0] = 1;
        System.out.println("x");
    }
    public static int sum(List<Integer> xs) {
        if (xs.isEmpty()) {
            throw new IllegalStateException("empty");
        }
        return 0;
    }
    private static int hidden() { return 1; }
}
`
	if err := os.WriteFile(filepath.Join(repo, "U.java"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := java.New().Discover(context.Background(), repo, "U.java")
	if err != nil {
		t.Fatal(err)
	}
	var exp []string
	for _, e := range d.Exports {
		exp = append(exp, e.Name)
	}
	if strings.Join(exp, ",") != "ok,fill,sum" {
		t.Errorf("exports = %v", exp)
	}
	got := map[string]string{}
	for _, k := range d.Kept {
		got[k.Name] = k.Reason
	}
	for name, want := range map[string]string{"many": "varargs", "over": "overloaded", "apply": "callback", "custom": "unsupported type", "env": "environment"} {
		if !strings.Contains(got[name], want) {
			t.Errorf("kept[%s] = %q, want %q", name, got[name], want)
		}
	}
	for _, e := range d.Exports {
		switch e.Name {
		case "fill":
			if len(e.Mutates) != 1 || e.Mutates[0] != "xs" || !e.Prints {
				t.Errorf("fill = %+v", e)
			}
		case "sum":
			if e.Params[0].Hint != "list<int>" || len(e.Throws) != 1 || e.Throws[0].Type != "java.lang.IllegalStateException" {
				t.Errorf("sum = %+v", e)
			}
		}
	}
}

// TestDiscoverKotlin reads a Kotlin unit through a Java class standing in for
// the <File>Kt class kotlinc would produce, so it needs no Kotlin compiler.
func TestDiscoverKotlin(t *testing.T) {
	need(t, "javac")
	repo := t.TempDir()
	kt := `package demo

fun clamp(v: Int, lo: Int = 0, hi: Int = 10): Int {
    require(lo <= hi) { "bad range" }
    return maxOf(lo, minOf(hi, v))
}

fun greet(name: String?, loud: Boolean = false): String {
    return if (loud) "HI " + name else "hi " + name
}

fun each(xs: List<String>, f: (String) -> Unit) {
    xs.forEach(f)
}

private fun hidden(): Int {
    return 1
}
`
	stand := `package demo;
public class DemoKt {
    public static int clamp(int v, int lo, int hi) { return Math.max(lo, Math.min(hi, v)); }
    public static String greet(String name, boolean loud) { return name; }
    public static void each(java.util.List<String> xs, Runnable f) { }
}
`
	for rel, body := range map[string]string{"src/demo.kt": kt, "stand/demo/DemoKt.java": stand} {
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("javac", "-d", filepath.Join(repo, "out"), filepath.Join(repo, "stand", "demo", "DemoKt.java")).CombinedOutput(); err != nil {
		t.Fatalf("javac: %v\n%s", err, out)
	}
	d, err := kotlin.New().Discover(context.Background(), repo, "src/demo.kt")
	if err != nil {
		t.Fatal(err)
	}
	if d.ModuleKind != "kt" || len(d.Exports) != 2 {
		t.Fatalf("kind %q exports %+v kept %v", d.ModuleKind, d.Exports, d.Kept)
	}
	checkExport(t, d, "clamp", []paramWant{{"v", "int", false}, {"lo", "int", true}, {"hi", "int", true}}, "int", []string{"java.lang.IllegalArgumentException"})
	checkExport(t, d, "greet", []paramWant{{"name", "string?", false}, {"loud", "bool", true}}, "string", nil)
	if string(d.Exports[0].Params[2].Default) != "10" || d.Exports[0].Params[1].Native != "Int" {
		t.Errorf("clamp params = %+v", d.Exports[0].Params)
	}
	if len(d.Kept) != 1 || d.Kept[0].Name != "each" || !strings.Contains(d.Kept[0].Reason, "callback") {
		t.Errorf("kept = %v", d.Kept)
	}
}

func TestPHPNeedsItsRuntime(t *testing.T) {
	t.Parallel()
	missing := func(string) (string, error) { return "", errors.New("not found") }
	l := php.New().WithEnv(nil, missing)
	if _, err := l.Discover(context.Background(), t.TempDir(), "a.php"); !errors.Is(err, lang.ErrRuntimeMissing) {
		t.Errorf("Discover without php: %v", err)
	}
	if l.ID() != lang.PHP || len(l.Exts()) != 1 || l.Exts()[0] != ".php" {
		t.Errorf("php plugin = %v %v", l.ID(), l.Exts())
	}
}

func TestScanFindsImportsAndRisks(t *testing.T) {
	need(t, "python3")
	repo := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pkg/__init__.py", "")
	write("pkg/util.py", "def helper(x: int) -> int:\n    return x\n")
	write("app.py", "import os, re, random, requests\nfrom pkg import util\nfrom .pkg.util import helper\n\ndef run(x: int) -> int:\n    return util.helper(x) + len(os.environ)\n")
	write("broken.py", "def (:\n")
	scans, err := python.New().Scan(context.Background(), repo, []string{"app.py", "broken.py"})
	if err != nil {
		t.Fatal(err)
	}
	app, broken := scans[0], scans[1]
	if strings.Join(app.Imports.Local, ",") != "pkg/__init__.py,pkg/util.py" || strings.Join(app.Imports.External, ",") != "requests" {
		t.Errorf("imports = %+v", app.Imports)
	}
	if !app.Regex || app.EnvReads != 1 || strings.Join(app.Risks, ",") != "environment,network,randomness" {
		t.Errorf("scan = %+v", app)
	}
	if broken.Error == "" {
		t.Errorf("a broken file has no error: %+v", broken)
	}
}

func TestRecordAndServeNode(t *testing.T) {
	need(t, "node")
	ctx := context.Background()
	l := node.New()
	repo := fixture("js-slug")
	d, err := l.Discover(ctx, repo, "src/slug.js")
	if err != nil {
		t.Fatal(err)
	}
	m := &manifest.Manifest{Unit: "src/slug.js", Exports: d.Exports}
	unitDir := t.TempDir()
	r, err := l.Runner(ctx, repo, unitDir, m, lang.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := []cases.Input{
		{Fn: "slugify", Args: []value.V{value.String("Hello World")}},
		{Fn: "slugify", Args: []value.V{value.String("x"), value.String("")}},
		{Fn: "mean", Args: []value.V{value.List{value.Int(1), value.Int(2)}}},
		{Fn: "nope", Args: nil},
		{Fn: "truncate", Args: []value.V{value.String("abc"), value.Float(0.5)}},
	}
	out, err := r.Record(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if got := out[0].Observed.Result.OK; got != value.V(value.String("hello-world")) {
		t.Errorf("slugify = %v", got)
	}
	if e := out[1].Observed.Result.Err; e == nil || e.Type != "TypeError" {
		t.Errorf("empty separator = %+v", out[1])
	}
	if got := out[2].Observed.Result.OK; got != value.V(value.Float(1.5)) {
		t.Errorf("mean = %v", got)
	}
	if out[3].Drop == "" {
		t.Errorf("unknown function not dropped: %+v", out[3])
	}
	if e := out[4].Observed.Result.Err; e == nil || e.Type != "TypeError" {
		t.Errorf("truncate(.5) = %+v", out[4])
	}
	if _, xerr := os.Stat(filepath.Join(unitDir, ".go-anything", "driver.mjs")); xerr != nil {
		t.Errorf("driver copy missing: %v", xerr)
	}

	s, err := r.Serve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	names, err := s.Exports(ctx)
	if err != nil || strings.Join(names, ",") != "jitter,mapWords,mean,slugify,truncate" {
		t.Errorf("Exports = %v, %v", names, err)
	}
	resp, err := s.Call(ctx, "slugify", []value.V{value.String("A B")})
	if err != nil || resp.Result.OK != value.V(value.String("a-b")) {
		t.Errorf("Call = %+v, %v", resp, err)
	}
}

func TestPinClockMakesRandomDeterministic(t *testing.T) {
	need(t, "node")
	ctx := context.Background()
	l := node.New()
	repo := fixture("js-slug")
	d, err := l.Discover(ctx, repo, "src/slug.js")
	if err != nil {
		t.Fatal(err)
	}
	m := &manifest.Manifest{Unit: "src/slug.js", Exports: d.Exports}
	in := []cases.Input{{Fn: "jitter", Args: []value.V{value.Int(1)}}}
	run := func(pin bool) value.V {
		r, err := l.Runner(ctx, repo, t.TempDir(), m, lang.RunOptions{PinClock: pin})
		if err != nil {
			t.Fatal(err)
		}
		out, err := r.Record(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return out[0].Observed.Result.OK
	}
	if a, b := run(true), run(true); value.Canonical(a) != value.Canonical(b) {
		t.Errorf("pinned runs differ: %v %v", a, b)
	}
	if a, b := run(false), run(false); value.Canonical(a) == value.Canonical(b) {
		t.Errorf("unpinned runs agree: %v", a)
	}
}

func TestRecordPython(t *testing.T) {
	need(t, "python3")
	ctx := context.Background()
	l := python.New()
	repo := fixture("py-colors")
	d, err := l.Discover(ctx, repo, "colors.py")
	if err != nil {
		t.Fatal(err)
	}
	m := &manifest.Manifest{Unit: "colors.py", Exports: d.Exports}
	r, err := l.Runner(ctx, repo, t.TempDir(), m, lang.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	in := []cases.Input{
		{Fn: "rgb_to_hex", Args: []value.V{value.Int(255), value.Int(0), value.Int(16)}},
		{Fn: "rgb_to_hex", Args: []value.V{value.Int(256), value.Int(0), value.Int(0)}},
		{Fn: "hex_to_rgb", Args: []value.V{value.String("#ff8800")}},
		{Fn: "palette", Args: []value.V{value.List{value.String("#fff")}, value.Object{}}},
		{Fn: "blend", Args: []value.V{value.Float(1), value.Float(3)}},
	}
	out, err := r.Record(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Observed.Result.OK != value.V(value.String("#ff0010")) {
		t.Errorf("rgb_to_hex = %+v", out[0])
	}
	if e := out[1].Observed.Result.Err; e == nil || e.Type != "ValueError" {
		t.Errorf("out of range = %+v", out[1])
	}
	if value.Canonical(out[2].Observed.Result.OK) != `{"$t":"tuple","items":[255,136,0]}` {
		t.Errorf("hex_to_rgb = %s", value.Canonical(out[2].Observed.Result.OK))
	}
	if got := value.Canonical(value.List(out[3].Observed.ArgsAfter)); got != `[["#fff","#000000"],{}]` {
		t.Errorf("palette args_after = %s", got)
	}
	if out[4].Observed.Result.OK != value.V(value.Float(2)) {
		t.Errorf("blend = %+v", out[4])
	}
	s, err := r.Serve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if names, err := s.Exports(ctx); err != nil || len(names) != 5 {
		t.Errorf("Exports = %v, %v", names, err)
	}
	if resp, err := s.Call(ctx, "rgb_to_hex", []value.V{value.Int(1), value.Int(2), value.Int(3)}); err != nil || resp.Result.OK != value.V(value.String("#010203")) {
		t.Errorf("Call = %+v, %v", resp, err)
	}
}

func TestRuntimeMissing(t *testing.T) {
	t.Parallel()
	missing := func(string) (string, error) { return "", errors.New("not found") }
	l := node.New().WithEnv(nil, missing)
	if _, err := l.Runtime(); !errors.Is(err, lang.ErrRuntimeMissing) {
		t.Errorf("Runtime = %v", err)
	}
	ctx := context.Background()
	if _, err := l.Discover(ctx, t.TempDir(), "a.js"); !errors.Is(err, lang.ErrRuntimeMissing) {
		t.Errorf("Discover = %v", err)
	}
	if _, err := l.Scan(ctx, t.TempDir(), []string{"a.js"}); !errors.Is(err, lang.ErrRuntimeMissing) {
		t.Errorf("Scan = %v", err)
	}
	if _, err := l.Runner(ctx, t.TempDir(), t.TempDir(), &manifest.Manifest{Unit: "a.js"}, lang.RunOptions{}); !errors.Is(err, lang.ErrRuntimeMissing) {
		t.Errorf("Runner = %v", err)
	}
}

func TestDiscoverRefusesPathEscape(t *testing.T) {
	t.Parallel()
	if _, err := python.New().Discover(context.Background(), t.TempDir(), "../x.py"); err == nil {
		t.Fatal("a unit outside the repo was accepted")
	}
}

func TestDiscoverReportsDriverFailure(t *testing.T) {
	need(t, "python3")
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "bad.py"), []byte("def (:\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := python.New().Discover(context.Background(), repo, "bad.py")
	if !errors.Is(err, lang.ErrDriver) || !strings.Contains(err.Error(), "SyntaxError") {
		t.Fatalf("got %v", err)
	}
}

func TestPluginMetadata(t *testing.T) {
	t.Parallel()
	if n := node.New(); n.ID() != lang.JS || len(n.Exts()) != 6 {
		t.Errorf("node: %v %v", n.ID(), n.Exts())
	}
	if p := python.New(); p.ID() != lang.PY || p.Exts()[0] != ".py" {
		t.Errorf("python: %v %v", p.ID(), p.Exts())
	}
}

func TestSetEnvAndGetenv(t *testing.T) {
	t.Parallel()
	env := []string{"A=1", "B=2", "A=3"}
	got := script.SetEnv(env, "A=9", "C=4")
	if strings.Join(got, ",") != "B=2,A=9,C=4" {
		t.Errorf("SetEnv = %v", got)
	}
	if script.Getenv(env, "A") != "3" || script.Getenv(env, "Z") != "" {
		t.Errorf("Getenv = %q, %q", script.Getenv(env, "A"), script.Getenv(env, "Z"))
	}
}

func TestHandlesAndUnsupportedHooks(t *testing.T) {
	t.Parallel()
	py, js := python.New(), node.New()
	for program, want := range map[string]bool{"python3": true, "/usr/bin/python3.12": true, "python": true, "pythonic": false, "node": true, "nodejs": true, "ruby": false} {
		if got := py.Handles(program) || js.Handles(program); got != want {
			t.Errorf("Handles(%q) = %v, want %v", program, got, want)
		}
	}
	if !py.Handles("python3.9") || js.Handles("python3") {
		t.Error("a language handles another language's programs")
	}
	bare := script.New(script.Config{ID: lang.PY, Interpreter: "python3"})
	if _, err := bare.Profile(context.Background(), t.TempDir(), []string{"x"}); !errors.Is(err, lang.ErrUnsupported) {
		t.Errorf("Profile without a hook: %v", err)
	}
	if err := bare.Capture(context.Background(), t.TempDir(), &manifest.Manifest{}, []string{"x"}, "out"); !errors.Is(err, lang.ErrUnsupported) {
		t.Errorf("Capture without a hook: %v", err)
	}
}

func TestRunHookReportsAFailingCommand(t *testing.T) {
	t.Parallel()
	if err := script.RunHook(context.Background(), t.TempDir(), nil, nil); err == nil {
		t.Error("an empty command was accepted")
	}
	err := script.RunHook(context.Background(), t.TempDir(), nil, []string{"sh", "-c", "echo broken >&2; exit 3"})
	if err == nil || !strings.Contains(err.Error(), "code 3") || !strings.Contains(err.Error(), "broken") {
		t.Errorf("err = %v", err)
	}
}

func writeUnit(t *testing.T, name, src string) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestNodeDetectsOptionalParameters(t *testing.T) {
	need(t, "node")
	repo := writeUnit(t, "opt.js", `'use strict';
function a(text, options) { return options?.sep ? text + options.sep : text; }
function b(text, sep = '-') { return text + sep; }
function c(text, extra) { if (extra === undefined) return text; return text + extra; }
function d(text, extra) { return text + (extra ?? ''); }
function e(text) { return text; }
function f(text, options) { return g(text, { delimiter: '_', ...options }); }
function g(text, o) { return text + o.delimiter; }
module.exports = { a, b, c, d, e, f, g };
`)
	d, err := node.New().Discover(context.Background(), repo, "opt.js")
	if err != nil {
		t.Fatal(err)
	}
	checkExport(t, d, "a", []paramWant{{"text", "any", false}, {"options", "any", true}}, "any", nil)
	checkExport(t, d, "b", []paramWant{{"text", "any", false}, {"sep", "string", true}}, "any", nil)
	checkExport(t, d, "c", []paramWant{{"text", "any", false}, {"extra", "any", true}}, "any", nil)
	checkExport(t, d, "d", []paramWant{{"text", "any", false}, {"extra", "any", true}}, "any", nil)
	checkExport(t, d, "e", []paramWant{{"text", "any", false}}, "any", nil)
	checkExport(t, d, "f", []paramWant{{"text", "any", false}, {"options", "any", true}}, "any", nil)
}

func TestNodeDiscoversModuleExportsFunction(t *testing.T) {
	need(t, "node")
	repo := writeUnit(t, "ms.js", "module.exports = function (val, options) {\n  options = options || {};\n  return String(val);\n};\n")
	d, err := node.New().Discover(context.Background(), repo, "ms.js")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Exports) == 1 {
		checkExport(t, d, "ms", []paramWant{{"val", "any", false}, {"options", "any", true}}, "any", nil)
	}
	if len(d.Exports) != 1 || d.Exports[0].Name != "ms" {
		t.Fatalf("exports = %+v kept = %v", d.Exports, d.Kept)
	}
}

func TestNodeDiscoversModuleExportsObjectOfShorthands(t *testing.T) {
	need(t, "node")
	repo := writeUnit(t, "pair.js", "function a(x) { return x; }\nconst b = (x) => x + 1;\nmodule.exports = { a, b };\n")
	d, err := node.New().Discover(context.Background(), repo, "pair.js")
	if err != nil || len(d.Exports) != 2 {
		t.Fatalf("exports = %+v, %v", d.Exports, err)
	}
}

const pyCustomErrors = `
class OutOfRange(Exception):
    pass


def check(n):
    if n > 3:
        raise OutOfRange("too big")
    if n < 0:
        raise ValueError("negative")
    return n


def spin(n):
    while n > 0:
        pass
    return n
`

func TestPythonRecordsQualifiedErrorTypesAndDropsAHang(t *testing.T) {
	need(t, "python3")
	t.Setenv("GO_ANYTHING_CALL_TIMEOUT", "1")
	repo := writeUnit(t, "errs.py", pyCustomErrors)
	ctx := context.Background()
	l := python.New()
	d, err := l.Discover(ctx, repo, "errs.py")
	if err != nil {
		t.Fatal(err)
	}
	m := &manifest.Manifest{Unit: "errs.py", Exports: d.Exports}
	r, err := l.Runner(ctx, repo, t.TempDir(), m, lang.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Record(ctx, []cases.Input{
		{Fn: "check", Args: []value.V{value.Int(9)}},
		{Fn: "check", Args: []value.V{value.Int(-1)}},
		{Fn: "spin", Args: []value.V{value.Int(1)}},
		{Fn: "check", Args: []value.V{value.Int(2)}},
	})
	if err != nil {
		t.Fatalf("a hanging input failed the whole recording: %v", err)
	}
	if e := out[0].Observed.Result.Err; e == nil || e.Type != "errs.OutOfRange" {
		t.Errorf("a class of the unit = %+v, want the qualified name errs.OutOfRange", out[0])
	}
	if e := out[1].Observed.Result.Err; e == nil || e.Type != "ValueError" {
		t.Errorf("a builtin = %+v, want the bare name", out[1])
	}
	if out[2].Drop == "" || !strings.Contains(out[2].Drop, "did not finish") {
		t.Errorf("the hang = %+v, want a drop that says so", out[2])
	}
	if out[3].Observed.Result.OK != value.V(value.Int(2)) {
		t.Errorf("the call after the hang = %+v", out[3])
	}
}

const rbModules = `
module Shell
  module_function

  def split(line)
    raise ArgumentError, "empty" if line.empty?
    line.split(' ')
  end

  def _hidden(x)
    x
  end
end

module Kit
  def self.twice(n)
    n * 2
  end

  def self.spin(n)
    loop { } if n > 0
    n
  end

  class << self
    def thrice(n)
      n * 3
    end

    private

    def secret(n)
      n
    end
  end
end

class Plain
  def instance_only(x)
    x
  end
end

def top(x)
  x + 1
end
`

func TestRubyDiscoversMethodsInModuleBodies(t *testing.T) {
	need(t, "ruby")
	repo := writeUnit(t, "mods.rb", rbModules)
	d, err := ruby.New().Discover(context.Background(), repo, "mods.rb")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range d.Exports {
		names = append(names, e.FullName())
	}
	want := "Kit.spin,Kit.thrice,Kit.twice,Shell.split,top"
	if got := strings.Join(sortedStrings(names), ","); got != want {
		t.Fatalf("exports = %s, want %s (kept %v)", got, want, d.Kept)
	}
	var keptPlain bool
	for _, k := range d.Kept {
		keptPlain = keptPlain || k.Name == "Plain"
	}
	if !keptPlain {
		t.Errorf("a class with only instance methods is not in kept: %v", d.Kept)
	}
}

func TestRubyRecordsQualifiedCallsAndDropsAHang(t *testing.T) {
	need(t, "ruby")
	t.Setenv("GO_ANYTHING_CALL_TIMEOUT", "1")
	repo := writeUnit(t, "mods.rb", rbModules)
	ctx := context.Background()
	l := ruby.New()
	d, err := l.Discover(ctx, repo, "mods.rb")
	if err != nil {
		t.Fatal(err)
	}
	r, err := l.Runner(ctx, repo, t.TempDir(), &manifest.Manifest{Unit: "mods.rb", Exports: d.Exports}, lang.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Record(ctx, []cases.Input{
		{Fn: "Kit.twice", Args: []value.V{value.Int(4)}},
		{Fn: "Shell.split", Args: []value.V{value.String("a b")}},
		{Fn: "Kit.spin", Args: []value.V{value.Int(1)}},
		{Fn: "top", Args: []value.V{value.Int(1)}},
	})
	if err != nil {
		t.Fatalf("a hanging input failed the whole recording: %v", err)
	}
	if out[0].Observed.Result.OK != value.V(value.Int(8)) || out[3].Observed.Result.OK != value.V(value.Int(2)) {
		t.Errorf("results = %+v %+v", out[0], out[3])
	}
	if out[1].Drop != "" || out[1].Observed.Result.Err != nil {
		t.Errorf("Shell.split = %+v", out[1])
	}
	if !strings.Contains(out[2].Drop, "did not finish") {
		t.Errorf("the hang = %+v", out[2])
	}
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func TestNodeDropsAHangingCallAndKeepsGoing(t *testing.T) {
	need(t, "node")
	t.Setenv("GO_ANYTHING_CALL_TIMEOUT", "1")
	repo := writeUnit(t, "hang.js", "function spin(n) { while (n > 0) {} return n; }\nasync function wait(n) { await new Promise(() => {}); }\nfunction add(a, b) { return a + b; }\nmodule.exports = { spin, wait, add };\n")
	ctx := context.Background()
	l := node.New()
	d, err := l.Discover(ctx, repo, "hang.js")
	if err != nil {
		t.Fatal(err)
	}
	r, err := l.Runner(ctx, repo, t.TempDir(), &manifest.Manifest{Unit: "hang.js", Exports: d.Exports}, lang.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Record(ctx, []cases.Input{
		{Fn: "spin", Args: []value.V{value.Int(1)}},
		{Fn: "wait", Args: []value.V{value.Int(1)}},
		{Fn: "add", Args: []value.V{value.Int(1), value.Int(2)}},
	})
	if err != nil {
		t.Fatalf("a hanging input failed the whole recording: %v", err)
	}
	for i := 0; i < 2; i++ {
		if !strings.Contains(out[i].Drop, "did not finish") {
			t.Errorf("case %d = %+v, want a drop that says the call did not finish", i, out[i])
		}
	}
	if out[2].Observed.Result.OK != value.V(value.Int(3)) {
		t.Errorf("the call after the hangs = %+v", out[2])
	}
}

func TestPythonKeepsCommandLineEntryPoints(t *testing.T) {
	need(t, "python3")
	repo := writeUnit(t, "cli.py", "import argparse, sys\n\n\ndef parse_args():\n    p = argparse.ArgumentParser()\n    p.add_argument('n')\n    return p.parse_args()\n\n\ndef main():\n    print(parse_args().n)\n    return 0\n\n\ndef argv_len():\n    return len(sys.argv)\n\n\ndef double(x):\n    return x * 2\n")
	d, err := python.New().Discover(context.Background(), repo, "cli.py")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Exports) != 1 || d.Exports[0].Name != "double" || len(d.Kept) != 3 {
		t.Fatalf("exports = %+v, kept = %+v", d.Exports, d.Kept)
	}
	for _, k := range d.Kept {
		if !strings.Contains(k.Reason, "command line") {
			t.Errorf("%s kept for %q", k.Name, k.Reason)
		}
	}
}

func TestFailureTextKeepsTheCompilerErrorLines(t *testing.T) {
	t.Parallel()
	stdout := "MSBuild version 17\n  Determining projects to restore...\nProgram.cs(12,5): error CS1002: ; expected [/x/Harness.csproj]\nText.cs(3,1): error CS0246: The type or namespace name 'Foo' could not be found\nBuild FAILED.\n"
	stderr := "MSBuild server unavailable: the current server state could not be determined. Falling back to an in-process build.\n\nThe build failed. Fix the build errors and run again.\n"
	got := script.FailureTextForTest(stdout, stderr)
	for _, want := range []string{"error CS1002", "error CS0246", "The build failed"} {
		if !strings.Contains(got, want) {
			t.Errorf("the failure text lacks %q:\n%s", want, got)
		}
	}
	if plain := script.FailureTextForTest("some output\n", "boom\n"); plain != "boom" {
		t.Errorf("no error lines: %q", plain)
	}
}
