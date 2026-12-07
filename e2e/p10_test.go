//go:build e2e

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/cli"
)

// cgoCase describes one C or C++ fixture that enable links to Go through a c-archive.
type cgoCase struct {
	programs    []string // tools that must be on PATH
	fixture     string
	unit        string
	unitDirName string
	build       []string // rebuilds and runs the fixture's own tests
	buildFile   string   // the Makefile or CMakeLists.txt that enable edits
	errType     string   // an error type the recording must hold
}

var cCase = cgoCase{
	programs: []string{"cc", "make"}, fixture: "c-mathx", unit: "mathx.c", unitDirName: "mathx",
	build: []string{"sh", "-c", "make -s mathx_test && ./mathx_test"}, buildFile: "Makefile", errType: "errno",
}

var cppCase = cgoCase{
	programs: []string{"c++", "cc", "cmake"}, fixture: "cpp-text", unit: "text.cpp", unitDirName: "text",
	build: []string{"sh", "run.sh"}, buildFile: "CMakeLists.txt", errType: "std::invalid_argument",
}

func cgoLifecycle(t *testing.T, c cgoCase) {
	for _, p := range c.programs {
		need(t, p)
	}
	need(t, "go")
	repo := project(t, c.fixture)
	unitDir := filepath.Join(repo, "go", c.unitDirName)
	orig := filepath.Join(repo, c.unit)
	build := filepath.Join(repo, c.buildFile)
	ga(t, "bridge", repo, c.unit).must(t)
	ga(t, "build", unitDir).must(t)
	ga(t, "record", unitDir).must(t)
	installGood(t, unitDir, c.fixture)
	beforeUnit, beforeBuild := sha(t, orig), sha(t, build)

	t.Run("the recording holds the error type", func(t *testing.T) {
		if errTypes(readCases(t, unitDir))[c.errType] == 0 {
			t.Errorf("no %s case in %v", c.errType, errTypes(readCases(t, unitDir)))
		}
	})
	t.Run("the original's own tests pass before enable and never reach Go", func(t *testing.T) {
		out, err := run(t, repo, []string{"GO_ANYTHING_TRACE=1"}, c.build[0], c.build[1:]...)
		if err != nil || !strings.Contains(out, "ok") || strings.Contains(out, "-> go") {
			t.Fatalf("%v\n%s", err, out)
		}
	})
	t.Run("enable before gate refuses", func(t *testing.T) {
		if r := ga(t, "enable", unitDir); r.code != 1 || !strings.Contains(r.err, "has not passed the gate") {
			t.Fatalf("enable without a gate: %+v", r)
		}
	})
	ga(t, "gate", unitDir).must(t)

	t.Run("enable, and the rebuilt tests call Go", func(t *testing.T) {
		ga(t, "enable", unitDir).must(t)
		if _, err := os.Stat(filepath.Join(repo, "go", "bin", "libga_"+c.unitDirName+".a")); err != nil {
			t.Fatalf("no c-archive: %v", err)
		}
		for _, f := range []string{orig, build} {
			if !strings.Contains(string(mustRead(t, f)), ">>> go-anything:"+c.unitDirName+" on") {
				t.Errorf("%s has no block", f)
			}
		}
		out, err := run(t, repo, []string{"GO_ANYTHING_TRACE=1"}, c.build[0], c.build[1:]...)
		if err != nil || !strings.Contains(out, "go-anything: "+c.unitDirName+".") || !strings.Contains(out, "-> go") || !strings.Contains(out, "ok") {
			t.Fatalf("the rebuilt tests do not call Go: %v\n%s", err, out)
		}
	})
	t.Run("record and diff still work while enabled", func(t *testing.T) {
		first := mustRead(t, filepath.Join(unitDir, "cases.jsonl"))
		ga(t, "record", unitDir).must(t)
		if string(first) != string(mustRead(t, filepath.Join(unitDir, "cases.jsonl"))) {
			t.Error("recording the enabled original gave other cases")
		}
		ga(t, "diff", unitDir).must(t)
		ga(t, "gate", unitDir).must(t)
	})
	t.Run("bench prints a verdict", func(t *testing.T) {
		var res struct {
			Calls   int     `json:"calls"`
			Verdict string  `json:"verdict"`
			Orig    float64 `json:"original_ns_per_call"`
			Shim    float64 `json:"go_via_shim_ns_per_call"`
		}
		r := ga(t, "--json", "bench", unitDir, "--passes", "1").must(t)
		if err := json.Unmarshal([]byte(r.stdout), &res); err != nil || res.Calls == 0 || res.Orig <= 0 || res.Shim <= 0 {
			t.Fatalf("bench = %+v, %v\n%s", res, err, r.stdout)
		}
	})
	t.Run("disable restores the sources and the rebuilt tests no longer call Go", func(t *testing.T) {
		ga(t, "disable", unitDir).must(t)
		if sha(t, orig) != beforeUnit || sha(t, build) != beforeBuild {
			t.Error("a file differs from its state before enable")
		}
		out, err := run(t, repo, []string{"GO_ANYTHING_TRACE=1"}, c.build[0], c.build[1:]...)
		if err != nil || !strings.Contains(out, "ok") || strings.Contains(out, "-> go") {
			t.Fatalf("after disable: %v\n%s", err, out)
		}
	})
}

func TestCLifecycle(t *testing.T)   { cgoLifecycle(t, cCase) }
func TestCPPLifecycle(t *testing.T) { cgoLifecycle(t, cppCase) }

// TestCSegfaultIsDropped checks that an input that crashes the original is dropped and counted, not recorded.
func TestCSegfaultIsDropped(t *testing.T) {
	need(t, "cc")
	need(t, "go")
	repo := filepath.Join(t.TempDir(), "crash")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	src := "#include <stddef.h>\nint boom(int x) {\n    volatile int *p = NULL;\n    if (x == 7) {\n        return *p;\n    }\n    return x + 1;\n}\n"
	if err := os.WriteFile(filepath.Join(repo, "crash.c"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	ga(t, "bridge", repo, "crash.c").must(t)
	unitDir := filepath.Join(repo, "go", "crash")
	given := filepath.Join(t.TempDir(), "given.jsonl")
	if err := os.WriteFile(given, []byte(`{"fn":"boom","args":[7]}`+"\n"+`{"fn":"boom","args":[8]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := ga(t, "record", unitDir, "--inputs", given); r.code == 0 || !strings.Contains(r.err, "crashed with signal") {
		t.Fatalf("a crash was not refused: %+v", r)
	}
	r := ga(t, "record", unitDir, "--inputs", given, "--allow-dropped", "1").must(t)
	if !strings.Contains(r.stdout, "dropped 1 inputs") {
		t.Errorf("the drop is not counted:\n%s", r.stdout)
	}
	given1 := 0
	for _, c := range readCases(t, unitDir) {
		if c.Source == cases.SourceGiven {
			given1++
		}
	}
	if given1 != 1 {
		t.Errorf("%d given cases recorded, want 1 (the crashing input is dropped)", given1)
	}
	if r := ga(t, "record", unitDir, "--inputs", given, "--allow-dropped", "1"); r.code != cli.ExitOK {
		t.Errorf("the second record: %+v", r)
	}
}

// TestCKeepsWhatItCannotCall checks that a struct pointer goes to kept, with a reason.
func TestCKeepsWhatItCannotCall(t *testing.T) {
	need(t, "cc")
	repo := filepath.Join(t.TempDir(), "kept")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	src := "struct point { int x; };\nint norm1(struct point *p) {\n    return p->x;\n}\nstatic int hidden(int a) {\n    return a;\n}\nint ok(int a) {\n    return a;\n}\n"
	if err := os.WriteFile(filepath.Join(repo, "k.c"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	r := ga(t, "bridge", repo, "k.c").must(t)
	if !strings.Contains(r.stdout, "kept norm1") || strings.Contains(r.stdout, "hidden") {
		t.Errorf("bridge:\n%s", r.stdout)
	}
}
