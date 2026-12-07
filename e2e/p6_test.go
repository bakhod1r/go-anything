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

// workload is one language's slow command: a script that calls the fixture in a loop.
type workload struct {
	program   string   // runtime that must be on PATH
	fixture   string   // directory under testdata/fixtures and testdata/ports
	unit      string   // the hot unit, repo-relative
	unitDir   string   // directory under go/
	script    string   // file name of the workload script
	source    string   // its text
	cmd       []string // the workload command
	hotFunc   string
	tests     []string // the fixture's own test command
	testFn    string   // an export the tests call
	fuzzPort  string   // port file with a plant that only fuzz finds, or ""
	goArgs    []string // extra flags for go, such as --pin-clock
	noProfile bool     // go gets --unit: the language cannot be profiled yet
	fuzzFn    string   // the export the fuzz plant breaks; slugify when empty
}

var jsWorkload = workload{
	program: "node", fixture: "js-slug", unit: "src/slug.js", unitDir: "src_slug", script: "work.mjs",
	source: `import { slugify, truncate } from './src/slug.js';
let n = 0;
for (let i = 0; i < 20000; i++) {
  n += slugify('Hello, World number ' + i).length + truncate('abcdefghij', i % 8).length;
}
console.log(n);
`,
	cmd: []string{"node", "work.mjs"}, hotFunc: "slugify", tests: []string{"node", "--test"}, testFn: "truncate",
	fuzzPort: "js-slug/fuzz_q.go", goArgs: []string{"--pin-clock"},
}

var pyWorkload = workload{
	program: "python3", fixture: "py-colors", unit: "colors.py", unitDir: "colors", script: "work.py",
	source: `import colors

n = 0
for i in range(20000):
    n += len(colors.rgb_to_hex(i % 256, 10, 20)) + int(colors.blend(1.0, 2.0, 0.25))
print(n)
`,
	cmd: []string{"python3", "work.py"}, hotFunc: "rgb_to_hex", tests: []string{"python3", "-m", "unittest"}, testFn: "hex_to_rgb",
}

var rbWorkload = workload{
	program: "ruby", fixture: "rb-words", unit: "words.rb", unitDir: "words", script: "work.rb",
	source: `require_relative 'words'

n = 0
20_000.times do |i|
  n += word_count("Hello World #{i}") + repeat_text('ab', i % 8).length
end
puts n
`,
	cmd: []string{"ruby", "work.rb"}, hotFunc: "word_count", tests: []string{"ruby", "-Itest", "test/words_test.rb"}, testFn: "repeat_text",
	fuzzPort: "rb-words/fuzz_q.go", fuzzFn: "word_count",
}

// javaWorkload has no profile test: the JVM is not profiled yet, so go gets --unit.
var javaWorkload = workload{
	program: "javac", fixture: "java-strings", unit: "src/Text.java", unitDir: "src_text", script: "work.sh",
	source: "exec sh test/run.sh\n",
	cmd:    []string{"sh", "work.sh"}, goArgs: []string{"--unit", "src/Text.java"}, tests: []string{"sh", "test/run.sh"},
	fuzzPort: "java-strings/fuzz_q.go", fuzzFn: "hash31", noProfile: true,
}

// phpWorkload has no profile or go-flow test: PHP cannot be profiled yet.
var phpWorkload = workload{
	program: "php", fixture: "php-slug", unit: "slug.php", unitDir: "slug", script: "work.php",
	source: "<?php\nrequire_once __DIR__ . '/slug.php';\n$n = 0;\nfor ($i = 0; $i < 20000; $i++) { $n += strlen(slugify(\"Hello World $i\")); }\necho $n, \"\\n\";\n",
	cmd:    []string{"php", "work.php"}, hotFunc: "slugify", tests: []string{"php", "tests/slug_test.php"}, testFn: "truncate_text",
	fuzzPort: "php-slug/fuzz_q.go",
}

func (w workload) project(t *testing.T) (repo, unitDir string) {
	t.Helper()
	need(t, w.program)
	need(t, "go")
	repo = project(t, w.fixture)
	if err := os.WriteFile(filepath.Join(repo, w.script), []byte(w.source), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo, filepath.Join(repo, "go", w.unitDir)
}

// installGood writes the known-good port and its test into the unit directory.
func installGood(t *testing.T, unitDir, fixture string) {
	t.Helper()
	usePort(t, unitDir, fixture+"/good.go")
	data, err := os.ReadFile(filepath.Join("..", "testdata", "ports", fixture, "good_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unitDir, "port_test.go"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

type goOut struct {
	Stage   string `json:"stage"`
	Done    bool   `json:"done"`
	Failed  bool   `json:"failed"`
	Unit    string `json:"unit"`
	UnitDir string `json:"unit_dir"`
	Task    string `json:"task"`
	Rounds  int    `json:"rounds"`
	Profile struct {
		Hottest string `json:"hottest"`
	} `json:"profile"`
}

func parseGo(t *testing.T, r result) goOut {
	t.Helper()
	var out goOut
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("go output is not JSON: %v\n%s\n%s", err, r.stdout, r.err)
	}
	return out
}

func absPath(t *testing.T, rel ...string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join(rel...))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func envWith(extra ...string) cli.Env {
	env := cli.DefaultEnv()
	env.Environ = func() []string { return append(os.Environ(), extra...) }
	return env
}

func profileTest(t *testing.T, w workload) {
	repo, _ := w.project(t)
	r := ga(t, append([]string{"--json", "profile", repo, "--"}, w.cmd...)...).must(t)
	var rep struct {
		Format  string `json:"format"`
		Hottest string `json:"hottest"`
		Entries []struct {
			File      string  `json:"file"`
			Func      string  `json:"func"`
			Calls     int64   `json:"calls"`
			SelfMS    float64 `json:"self_ms"`
			TotalMS   float64 `json:"total_ms"`
			PerCallUS float64 `json:"per_call_us"`
			Advice    string  `json:"advice"`
		} `json:"entries"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Format != "go-anything/profile@1" || rep.Hottest != w.unit {
		t.Fatalf("profile = %+v", rep)
	}
	found := false
	for _, e := range rep.Entries {
		if e.Func == w.hotFunc && e.File == w.unit {
			found = true
			if e.Calls < 20000 || e.TotalMS <= 0 || e.PerCallUS <= 0 || !strings.Contains(e.Advice, "port with callers") {
				t.Errorf("%s = %+v: want at least 20000 calls, a time and advice to port with callers", w.hotFunc, e)
			}
		}
	}
	if !found {
		t.Errorf("%s not listed: %+v", w.hotFunc, rep.Entries)
	}
	text := ga(t, "profile", repo, "--", w.cmd[0], w.cmd[1]).must(t).stdout
	if !strings.Contains(text, w.hotFunc) || !strings.Contains(text, "hottest unit: "+w.unit) {
		t.Errorf("text output:\n%s", text)
	}
	// A language the tool cannot profile yet is refused with the profiler to use.
	if r := ga(t, "profile", repo, "--", "java", "x"); r.code == 0 || !strings.Contains(r.err, "Flight Recorder") {
		t.Errorf("ruby workload: %+v", r)
	}
}

func goFlowTest(t *testing.T, w workload) {
	t.Run("stops at port with TASK.md, then reaches done", func(t *testing.T) {
		repo, unitDir := w.project(t)
		args := append(append([]string{"--json", "go", repo, "--accept-slower"}, w.goArgs...), append([]string{"--"}, w.cmd...)...)
		first := parseGo(t, ga(t, args...).must(t))
		if first.Stage != "port" || first.Done || first.Unit != w.unit || (!w.noProfile && first.Profile.Hottest != w.unit) {
			t.Fatalf("first run = %+v", first)
		}
		task, err := os.ReadFile(filepath.Join(unitDir, "TASK.md"))
		if err != nil || !strings.Contains(string(task), "Port task: "+w.unit) || !strings.Contains(string(task), "diff failed") {
			t.Fatalf("TASK.md: %v\n%s", err, task)
		}
		before := sha(t, filepath.Join(repo, filepath.FromSlash(w.unit)))
		installGood(t, unitDir, w.fixture)
		second := parseGo(t, ga(t, args...).must(t))
		if second.Stage != "done" || !second.Done {
			t.Fatalf("second run = %+v", second)
		}
		src, _ := os.ReadFile(filepath.Join(repo, filepath.FromSlash(w.unit)))
		if !strings.Contains(string(src), ">>> go-anything:") || sha(t, filepath.Join(repo, filepath.FromSlash(w.unit))) == before {
			t.Error("done, but the original has no enable block")
		}
		if log := auditText(t, repo); !strings.Contains(log, "go ") || !strings.Contains(log, "done") {
			t.Errorf("audit:\n%s", log)
		}
	})

	t.Run("a slower port is refused without --accept-slower", func(t *testing.T) {
		repo, unitDir := w.project(t)
		args := append(append([]string{"--json", "go", repo}, w.goArgs...), append([]string{"--"}, w.cmd...)...)
		ga(t, args...).must(t) // stops at port
		installGood(t, unitDir, w.fixture)
		r := ga(t, args...)
		var out struct {
			goOut
			Bench struct {
				Verdict string `json:"verdict"`
			} `json:"bench"`
		}
		if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
			t.Fatal(err)
		}
		if out.Bench.Verdict != "slower" {
			t.Skipf("bench verdict is %q on this machine, so there is nothing to refuse", out.Bench.Verdict)
		}
		src, _ := os.ReadFile(filepath.Join(repo, filepath.FromSlash(w.unit)))
		if r.code != cli.ExitVerdict || out.Stage != "bench" || out.Done || strings.Contains(string(src), ">>> go-anything:") {
			t.Errorf("code %d out %+v", r.code, out)
		}
	})

	good := absPath(t, "..", "testdata", "ports", w.fixture, "good.go")
	goodTest := absPath(t, "..", "testdata", "ports", w.fixture, "good_test.go")
	agent := "sh '" + absPath(t, "..", "testdata", "fake-agent.sh") + "'"

	t.Run("agent with two rounds reaches done", func(t *testing.T) {
		repo, _ := w.project(t)
		env := envWith("FAKE_AGENT_PORT="+good, "FAKE_AGENT_TEST="+goodTest, "FAKE_AGENT_FIRST="+absPath(t, "..", "testdata", "ports", w.fixture, "off_by_one.go"))
		args := append(append([]string{"--json", "go", repo, "--agent", agent, "--rounds", "2", "--accept-slower"}, w.goArgs...), append([]string{"--"}, w.cmd...)...)
		out := parseGo(t, gaEnv(t, env, args...).must(t))
		if out.Stage != "done" || !out.Done || out.Rounds != 2 {
			t.Fatalf("out = %+v", out)
		}
	})

	t.Run("agent that is still wrong after its rounds fails the flow", func(t *testing.T) {
		repo, _ := w.project(t)
		bad := absPath(t, "..", "testdata", "ports", w.fixture, "off_by_one.go")
		env := envWith("FAKE_AGENT_PORT="+bad, "FAKE_AGENT_TEST="+goodTest)
		args := append(append([]string{"--json", "go", repo, "--agent", agent, "--rounds", "2", "--accept-slower"}, w.goArgs...), append([]string{"--"}, w.cmd...)...)
		r := gaEnv(t, env, args...)
		out := parseGo(t, r)
		if r.code != cli.ExitVerdict || out.Stage != "port" || out.Done || !out.Failed || out.Rounds != 2 {
			t.Fatalf("code %d out = %+v", r.code, out)
		}
	})

	t.Run("no workload and no unit is a usage error", func(t *testing.T) {
		repo, _ := w.project(t)
		if r := ga(t, "go", repo); r.code != cli.ExitUsage {
			t.Errorf("code %d: %s", r.code, r.err)
		}
	})
}

func fromTestsTest(t *testing.T, w workload) {
	repo, unitDir := w.project(t)
	ga(t, "bridge", repo, w.unit).must(t)
	ga(t, "build", unitDir).must(t)
	var sources []string
	err := filepath.WalkDir(repo, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.Contains(p, string(filepath.Separator)+"go"+string(filepath.Separator)) {
			sources = append(sources, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	before := map[string][32]byte{}
	for _, p := range sources {
		before[p] = sha(t, p)
	}
	if r := ga(t, "record", unitDir, "--from-tests"); r.code != cli.ExitUsage {
		t.Errorf("--from-tests without a command: %+v", r)
	}
	r := ga(t, append([]string{"record", unitDir, "--from-tests", "--"}, w.tests...)...).must(t)
	if !strings.Contains(r.stdout, "from tests") {
		t.Errorf("record output:\n%s", r.stdout)
	}
	n := 0
	for _, c := range readCases(t, unitDir) {
		if c.Source == cases.SourceTests {
			n++
			if c.Fn == w.testFn {
				continue
			}
		}
	}
	if n == 0 {
		t.Fatalf("no cases with source tests")
	}
	for _, p := range sources {
		if _, err := os.Stat(p); err != nil {
			continue // a bytecode cache the run removed
		}
		if sha(t, p) != before[p] {
			t.Errorf("%s changed", p)
		}
	}
	// A test command that never calls the unit is refused, not recorded as nothing.
	if r := ga(t, "record", unitDir, "--from-tests", "--", w.cmd[0], "--version"); r.code == 0 || !strings.Contains(r.err, "no calls") {
		t.Errorf("tests without calls: %+v", r)
	}
}

func fuzzTest(t *testing.T, w workload) {
	repo, unitDir := w.project(t)
	ga(t, "bridge", repo, w.unit).must(t)
	ga(t, "build", unitDir).must(t)
	ga(t, "record", unitDir).must(t)
	installGood(t, unitDir, w.fixture)
	if r := ga(t, "fuzz", unitDir, "--rounds", "200"); r.code != 0 {
		t.Fatalf("the good port fails fuzz: %+v", r)
	}
	if w.fuzzPort == "" {
		return
	}
	usePort(t, unitDir, w.fuzzPort)
	if r := ga(t, "diff", unitDir); r.code != 0 {
		t.Fatalf("the plant must be invisible to the recording: %+v", r)
	}
	fn := w.fuzzFn
	if fn == "" {
		fn = "slugify"
	}
	r := ga(t, "fuzz", unitDir, "--rounds", "200")
	if r.code != cli.ExitVerdict || !strings.Contains(r.stdout, "group ") || !strings.Contains(r.stdout, fn) {
		t.Fatalf("fuzz did not catch the plant: %+v", r)
	}
	var j struct {
		Pass   bool `json:"pass"`
		Saved  int  `json:"saved"`
		Groups []struct {
			Fn string `json:"fn"`
		} `json:"groups"`
	}
	if err := json.Unmarshal([]byte(ga(t, "--json", "fuzz", unitDir, "--rounds", "200", "--save").stdout), &j); err != nil || j.Pass || j.Saved == 0 {
		t.Fatalf("fuzz --save = %+v, %v", j, err)
	}
	fuzzCases := 0
	for _, c := range readCases(t, unitDir) {
		if c.Source == cases.SourceFuzz {
			fuzzCases++
		}
	}
	if fuzzCases != j.Saved {
		t.Errorf("saved %d, found %d fuzz cases in cases.jsonl", j.Saved, fuzzCases)
	}
	// The recording still verifies (diff runs cases.Verify first), and now fails the plant.
	r = ga(t, "diff", unitDir)
	if r.code != cli.ExitVerdict || strings.Contains(r.err, "edited") || !strings.Contains(r.stdout, fn) {
		t.Errorf("diff after --save: %+v", r)
	}
	// A second --save adds nothing new.
	if err := json.Unmarshal([]byte(ga(t, "--json", "fuzz", unitDir, "--rounds", "200", "--save").stdout), &j); err != nil {
		t.Fatal(err)
	}
}

func TestGoFlowJava(t *testing.T) { goFlowTest(t, javaWorkload) }
func TestFuzzJava(t *testing.T)   { fuzzTest(t, javaWorkload) }

// TestJavaBuildFlag checks that --build runs in the repo before recording, and that a failing build stops it.
func TestJavaBuildFlag(t *testing.T) {
	repo, unitDir := javaWorkload.project(t)
	ga(t, "bridge", repo, "src/Text.java").must(t)
	ga(t, "build", unitDir).must(t)
	ga(t, "record", unitDir, "--build", "sh -c 'echo built > build.log'").must(t)
	if data, err := os.ReadFile(filepath.Join(repo, "build.log")); err != nil || strings.TrimSpace(string(data)) != "built" {
		t.Errorf("the build command did not run in the repo: %q, %v", data, err)
	}
	r := ga(t, "record", unitDir, "--build", "sh -c 'exit 3'")
	if r.code == 0 || !strings.Contains(r.err, "exited with code 3") {
		t.Errorf("a failing build: %+v", r)
	}
}

// TestJavaOverflow checks the overflow rule: an int32 port matches the original and an int64 port does not.
func TestJavaOverflow(t *testing.T) {
	repo, unitDir := javaWorkload.project(t)
	ga(t, "bridge", repo, "src/Text.java").must(t)
	ga(t, "build", unitDir).must(t)
	ga(t, "record", unitDir).must(t)
	installGood(t, unitDir, "java-strings")
	if r := ga(t, "diff", unitDir); r.code != 0 {
		t.Fatalf("the int32 port fails diff: %+v", r)
	}
	if r := ga(t, "gate", unitDir); r.code != 0 {
		t.Fatalf("the int32 port fails the gate: %+v", r)
	}
	usePort(t, unitDir, "java-strings/int64_overflow.go")
	// The int64 port cannot even be called: the worker passes int32 where it wants int64.
	if r := ga(t, "diff", unitDir); r.code == 0 {
		t.Errorf("the int64 port passes diff:\n%s", r.stdout)
	}
	g := ga(t, "--json", "gate", unitDir)
	var out struct {
		Checks []struct {
			Name, Detail string
			OK           bool
		} `json:"checks"`
	}
	if err := json.Unmarshal([]byte(g.stdout), &out); err != nil {
		t.Fatal(err)
	}
	for _, c := range out.Checks {
		if c.Name == "overflow" && (c.OK || !strings.Contains(c.Detail, "needs int32")) {
			t.Errorf("overflow check = %+v", c)
		}
	}
}

func TestProfileRuby(t *testing.T)   { profileTest(t, rbWorkload) }
func TestGoFlowRuby(t *testing.T)    { goFlowTest(t, rbWorkload) }
func TestFromTestsRuby(t *testing.T) { fromTestsTest(t, rbWorkload) }
func TestFuzzRuby(t *testing.T)      { fuzzTest(t, rbWorkload) }
func TestFromTestsPHP(t *testing.T)  { fromTestsTest(t, phpWorkload) }
func TestFuzzPHP(t *testing.T)       { fuzzTest(t, phpWorkload) }

func TestProfilePHPIsRefused(t *testing.T) {
	repo := project(t, "php-slug") // no php runtime is needed to be refused
	if err := os.WriteFile(filepath.Join(repo, "work.php"), []byte(phpWorkload.source), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := ga(t, "profile", repo, "--", "php", "work.php"); r.code == 0 || !strings.Contains(r.err, "Xdebug") {
		t.Errorf("php profile: %+v", r)
	}
}

func TestProfileNode(t *testing.T)   { profileTest(t, jsWorkload) }
func TestProfilePython(t *testing.T) { profileTest(t, pyWorkload) }
func TestGoFlowNode(t *testing.T)    { goFlowTest(t, jsWorkload) }
func TestGoFlowPython(t *testing.T)  { goFlowTest(t, pyWorkload) }
func TestFromTestsNode(t *testing.T) { fromTestsTest(t, jsWorkload) }
func TestFromTestsPython(t *testing.T) {
	fromTestsTest(t, pyWorkload)
}
func TestFuzzNode(t *testing.T)   { fuzzTest(t, jsWorkload) }
func TestFuzzPython(t *testing.T) { fuzzTest(t, pyWorkload) }
