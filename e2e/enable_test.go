//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// lifecycleCase describes one language's run through gate, enable, shadow, bench and report.
type lifecycleCase struct {
	program     string   // runtime that must be on PATH
	fixture     string   // directory under testdata/fixtures and under testdata/ports
	unit        string   // unit path inside the fixture
	unitDirName string   // directory under go/
	recordArgs  []string // extra record flags
	tests       []string // the fixture's own tests, run in the repo directory
	probe       string   // file name of a script that calls the planted bug once
	probeSrc    string
	probeWant   string // what the probe prints: the original's answer
	probeFn     string // the function the planted port gets wrong
	planted     string // port file under testdata/ports/<fixture>
	prebuild    string // shell command run in the repo before bridge (a Kotlin unit must be compiled first)
}

func sha(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(data)
}

// run executes a program in dir with extra environment entries and returns its combined output.
func run(t *testing.T, dir string, env []string, name string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// prepare bridges, builds and records the fixture, then installs the good port and its tests.
func prepare(t *testing.T, c lifecycleCase) (repo, unitDir string) {
	t.Helper()
	need(t, c.program)
	need(t, "go")
	repo = project(t, c.fixture)
	unitDir = filepath.Join(repo, "go", c.unitDirName)
	if c.prebuild != "" {
		if out, err := run(t, repo, nil, "sh", "-c", c.prebuild); err != nil {
			t.Fatalf("prebuild: %v\n%s", err, out)
		}
	}
	ga(t, "bridge", repo, c.unit).must(t)
	ga(t, "build", unitDir).must(t)
	ga(t, append([]string{"record", unitDir}, c.recordArgs...)...).must(t)
	usePort(t, unitDir, c.fixture+"/good.go")
	data, err := os.ReadFile(filepath.Join("..", "testdata", "ports", c.fixture, "good_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unitDir, "port_test.go"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return repo, unitDir
}

func auditText(t *testing.T, repo string) string {
	t.Helper()
	return ga(t, "log", repo).must(t).stdout
}

func lifecycle(t *testing.T, c lifecycleCase) {
	repo, unitDir := prepare(t, c)
	orig := filepath.Join(repo, filepath.FromSlash(c.unit))
	before := sha(t, orig)

	t.Run("enable before gate refuses", func(t *testing.T) {
		r := ga(t, "enable", unitDir)
		if r.code != 1 || !strings.Contains(r.err, "has not passed the gate") {
			t.Fatalf("enable without a gate: %+v", r)
		}
		if sha(t, orig) != before {
			t.Error("a refused enable edited the original")
		}
	})

	t.Run("gate passes, is audited and writes state", func(t *testing.T) {
		var out struct {
			Pass   bool `json:"pass"`
			Checks []struct {
				Name string `json:"name"`
				OK   bool   `json:"ok"`
			} `json:"checks"`
		}
		r := ga(t, "--json", "gate", unitDir).must(t)
		if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || !out.Pass || len(out.Checks) != 16 {
			t.Fatalf("gate = %+v, %v\n%s", out, err, r.stdout)
		}
		if _, err := os.Stat(filepath.Join(unitDir, "gate-state.json")); err != nil {
			t.Error(err)
		}
		if log := auditText(t, repo); !strings.Contains(log, "gate") || !strings.Contains(log, "16/16 checks passed") {
			t.Errorf("audit log:\n%s", log)
		}
	})

	t.Run("rules", func(t *testing.T) {
		ga(t, "rules", repo, "--add", "keep the error types of the original").must(t)
		if r := ga(t, "rules", repo).must(t); !strings.Contains(r.stdout, "- keep the error types of the original") {
			t.Errorf("rules:\n%s", r.stdout)
		}
	})

	t.Run("enable runs the fixture's tests against Go", func(t *testing.T) {
		ga(t, "enable", unitDir).must(t)
		on := string(mustRead(t, orig))
		if !strings.Contains(on, ">>> go-anything:"+c.unitDirName+" on") || !strings.Contains(on, "<<< go-anything:"+c.unitDirName) {
			t.Fatalf("no block in the original:\n%s", on)
		}
		cases := []struct {
			name string
			env  []string
			want string
		}{
			{"default mode, persistent worker", []string{"GO_ANYTHING_TRACE=1"}, "-> go"},
			{"spawn fallback", []string{"GO_ANYTHING_TRACE=1", "GO_ANYTHING_SYNC=spawn"}, "-> go"},
			{"original mode", []string{"GO_ANYTHING_TRACE=1", "GO_ANYTHING_MODE=original"}, "-> original"},
			{"per-unit override", []string{"GO_ANYTHING_TRACE=1", "GO_ANYTHING_MODE=go", "GO_ANYTHING_UNIT_" + strings.ToUpper(c.unitDirName) + "=original"}, "-> original"},
		}
		for _, tc := range cases {
			out, err := run(t, repo, tc.env, c.tests[0], c.tests[1:]...)
			if err != nil || !strings.Contains(out, "go-anything: "+c.unitDirName+".") || !strings.Contains(out, tc.want) {
				t.Errorf("%s: %v\n%s", tc.name, err, out)
			}
			if tc.want == "-> original" && strings.Contains(out, "-> go") {
				t.Errorf("%s: a call went to Go:\n%s", tc.name, out)
			}
		}
		if out, err := run(t, repo, []string{"GO_ANYTHING_MODE=sideways"}, c.tests[0], c.tests[1:]...); err == nil {
			t.Errorf("an unknown mode was accepted:\n%s", out)
		}
	})

	t.Run("record and diff still work while enabled", func(t *testing.T) {
		first := mustRead(t, filepath.Join(unitDir, "cases.jsonl"))
		ga(t, append([]string{"record", unitDir}, c.recordArgs...)...).must(t)
		if !bytes.Equal(first, mustRead(t, filepath.Join(unitDir, "cases.jsonl"))) {
			t.Error("recording the enabled original gave other cases")
		}
		ga(t, "diff", unitDir).must(t)
		ga(t, "gate", unitDir).must(t)
	})

	t.Run("shadow logs a planted mismatch", func(t *testing.T) {
		usePort(t, unitDir, c.fixture+"/"+c.planted)
		ga(t, "build", unitDir).must(t)
		if err := os.WriteFile(filepath.Join(repo, c.probe), []byte(c.probeSrc), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := run(t, repo, []string{"GO_ANYTHING_MODE=shadow"}, c.tests[0], c.probe)
		if err != nil || strings.TrimSpace(out) != c.probeWant {
			t.Fatalf("shadow call returned %q, %v; want the original's %q", out, err, c.probeWant)
		}
		log := string(mustRead(t, filepath.Join(unitDir, ".go-anything", "shadow.jsonl")))
		if !strings.Contains(log, `"match":false`) || !strings.Contains(log, `"fn":"`+c.probeFn+`"`) {
			t.Errorf("shadow.jsonl:\n%s", log)
		}
		usePort(t, unitDir, c.fixture+"/good.go")
		ga(t, "build", unitDir).must(t)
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
		switch res.Verdict {
		case "faster", "same", "slower":
		default:
			t.Errorf("verdict %q", res.Verdict)
		}
		if text := ga(t, "bench", unitDir, "--passes", "1").must(t).stdout; !strings.Contains(text, "verdict:") {
			t.Errorf("bench text:\n%s", text)
		}
	})

	t.Run("report writes REPORT.md and a valid card.svg", func(t *testing.T) {
		ga(t, "report", unitDir).must(t)
		md := string(mustRead(t, filepath.Join(unitDir, "report", "REPORT.md")))
		if !strings.Contains(md, "# Report: "+c.unitDirName) || !strings.Contains(md, "Enabled: yes") || !strings.Contains(md, "Last gate: pass") {
			t.Errorf("REPORT.md:\n%s", md)
		}
		dec := xml.NewDecoder(bytes.NewReader(mustRead(t, filepath.Join(unitDir, "report", "card.svg"))))
		for {
			if _, err := dec.Token(); err != nil {
				if !errors.Is(err, io.EOF) {
					t.Fatalf("card.svg is not valid XML: %v", err)
				}
				break
			}
		}
	})

	t.Run("disable restores the original byte for byte", func(t *testing.T) {
		ga(t, "disable", unitDir).must(t)
		if sha(t, orig) != before {
			t.Errorf("the original differs after disable:\n%s", mustRead(t, orig))
		}
		if r := ga(t, "disable", unitDir); r.code == 0 {
			t.Error("a second disable succeeded")
		}
		out, err := run(t, repo, nil, c.tests[0], c.tests[1:]...)
		if err != nil {
			t.Errorf("the fixture's tests fail after disable: %v\n%s", err, out)
		}
	})
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// forceLifecycle checks that enable --force skips the gate, says so in the audit log, and disable undoes it.
func forceLifecycle(t *testing.T, c lifecycleCase) {
	repo, unitDir := prepare(t, c)
	orig := filepath.Join(repo, filepath.FromSlash(c.unit))
	before := sha(t, orig)
	ga(t, "enable", unitDir, "--force").must(t)
	if log := auditText(t, repo); !strings.Contains(log, "FORCED past the gate") {
		t.Errorf("--force is not in the audit log:\n%s", log)
	}
	ga(t, "disable", unitDir).must(t)
	if sha(t, orig) != before {
		t.Error("disable did not restore the original")
	}
}

var jsCase = lifecycleCase{
	program: "node", fixture: "js-slug", unit: "src/slug.js", unitDirName: "src_slug",
	recordArgs: []string{"--pin-clock"}, tests: []string{"node", "--test"},
	probe: "probe.mjs", probeSrc: "import { truncate } from './src/slug.js';\nconsole.log(truncate('Hello World', 5));\n",
	probeWant: "Hello", probeFn: "truncate", planted: "off_by_one.go",
}

var pyCase = lifecycleCase{
	program: "python3", fixture: "py-colors", unit: "colors.py", unitDirName: "colors",
	tests: []string{"python3", "-B", "-m", "unittest", "-v", "test_colors"},
	probe: "probe.py", probeSrc: "import colors\nprint(colors.rgb_to_hex(255, 0, 0))\n",
	probeWant: "#ff0000", probeFn: "rgb_to_hex", planted: "off_by_one.go",
}

var rbCase = lifecycleCase{
	program: "ruby", fixture: "rb-words", unit: "words.rb", unitDirName: "words",
	tests: []string{"ruby", "-Itest", "test/words_test.rb"},
	probe: "probe.rb", probeSrc: "require_relative 'words'\nputs repeat_text('ab', 255).length\n",
	probeWant: "510", probeFn: "repeat_text", planted: "off_by_one.go",
}

// phpCase is unverified: it is written to run wherever php is installed and skips otherwise.
var phpCase = lifecycleCase{
	program: "php", fixture: "php-slug", unit: "slug.php", unitDirName: "slug",
	tests: []string{"php", "tests/slug_test.php"},
	probe: "probe.php", probeSrc: "<?php\nrequire_once __DIR__ . '/slug.php';\necho clamp_int(3, 3, 3), \"\\n\";\n",
	probeWant: "3", probeFn: "clamp_int", planted: "off_by_one.go",
}

var javaCase = lifecycleCase{
	program: "javac", fixture: "java-strings", unit: "src/Text.java", unitDirName: "src_text",
	tests: []string{"sh", "test/run.sh"},
	probe: "probe.sh", probeSrc: "exec sh test/run.sh Probe\n",
	probeWant: "", probeFn: "truncate", planted: "off_by_one.go",
}

// ktCase is unverified: it needs kotlinc, which was not installed when it was written.
var ktCase = lifecycleCase{
	program: "kotlinc", fixture: "kt-strings", unit: "src/Text.kt", unitDirName: "src_text",
	prebuild: "sh build.sh", recordArgs: []string{"--build", "sh build.sh"},
	tests: []string{"sh", "test/run.sh"},
	probe: "probe.sh", probeSrc: "sh build.sh\nprintf 'fun main() { println(truncate(\"Hello\", 0)) }\\n' > out/Probe.kt\nkotlinc -nowarn -cp out out/Probe.kt -d out\nkotlin -cp out ProbeKt\n",
	probeWant: "", probeFn: "truncate", planted: "off_by_one.go",
}

// csCase is unverified: it needs the .NET SDK, which was not installed when it was written.
var csCase = lifecycleCase{
	program: "dotnet", fixture: "cs-strings", unit: "src/Text.cs", unitDirName: "src_text",
	tests: []string{"sh", "test/run.sh"},
	probe: "probe.sh", probeSrc: "", probeWant: "", probeFn: "Truncate", planted: "off_by_one.go",
}

func TestCSharpLifecycle(t *testing.T) {
	// The fixture's probe.sh is the probe; the lifecycle rewrites it from probeSrc, so read it back.
	data, err := os.ReadFile(filepath.Join("..", "testdata", "fixtures", "cs-strings", "probe.sh"))
	if err != nil {
		t.Fatal(err)
	}
	c := csCase
	c.probeSrc = string(data)
	lifecycle(t, c)
}

func TestKotlinLifecycle(t *testing.T) { lifecycle(t, ktCase) }
func TestJavaLifecycle(t *testing.T)   { lifecycle(t, javaCase) }
func TestNodeLifecycle(t *testing.T)   { lifecycle(t, jsCase) }
func TestPythonLifecycle(t *testing.T) { lifecycle(t, pyCase) }
func TestRubyLifecycle(t *testing.T)   { lifecycle(t, rbCase) }
func TestPHPLifecycle(t *testing.T)    { lifecycle(t, phpCase) }

func TestForceIsAudited(t *testing.T) {
	t.Run("js", func(t *testing.T) { forceLifecycle(t, jsCase) })
	t.Run("py", func(t *testing.T) { forceLifecycle(t, pyCase) })
	t.Run("rb", func(t *testing.T) { forceLifecycle(t, rbCase) })
	t.Run("php", func(t *testing.T) { forceLifecycle(t, phpCase) })
	t.Run("java", func(t *testing.T) { forceLifecycle(t, javaCase) })
	t.Run("kt", func(t *testing.T) { forceLifecycle(t, ktCase) })
	t.Run("cs", func(t *testing.T) { forceLifecycle(t, csCase) })
}

// TestJSRefusesExportConst checks that enable names an export it cannot rebind.
func TestJSRefusesExportConst(t *testing.T) {
	repo, unitDir := prepare(t, jsCase)
	ga(t, "gate", unitDir).must(t)
	// An edit to the original makes the recording stale for diff, but enable only checks the gate record,
	// so this isolates the rebinding refusal.
	src := filepath.Join(repo, "src", "slug.js")
	data := mustRead(t, src)
	edited := strings.Replace(string(data), "export function mean(xs) {", "export const mean = function (xs) {", 1)
	if err := os.WriteFile(src, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	before := sha(t, src)
	r := ga(t, "enable", unitDir)
	if r.code != 1 || !strings.Contains(r.err, "export const mean") {
		t.Fatalf("enable = %+v", r)
	}
	if sha(t, src) != before {
		t.Error("a refused enable edited the original")
	}
}

func TestSelftest(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	r := ga(t, "selftest").must(t)
	for _, lang := range []struct{ id, program string }{{"js", "node"}, {"py", "python3"}, {"rb", "ruby"}, {"php", "php"}, {"java", "java"}, {"cs", "dotnet"}, {"c", "cc"}, {"cpp", "c++"}, {"rs", "cargo"}} {
		_, err := exec.LookPath(lang.program)
		switch {
		case err != nil && !strings.Contains(r.stdout, "skipped "+lang.id+":"):
			t.Errorf("%s is missing but selftest does not say it skipped %s:\n%s", lang.program, lang.id, r.stdout)
		case err == nil && !regexp.MustCompile(`(?m)^`+lang.id+`\s+good port`).MatchString(r.stdout):
			t.Errorf("selftest did not run %s:\n%s", lang.id, r.stdout)
		}
	}
	if !strings.Contains(r.stdout, "selftest: ok") || strings.Contains(r.stdout, "WRONG") {
		t.Errorf("selftest:\n%s", r.stdout)
	}
	var rep struct {
		OK   bool `json:"ok"`
		Rows []struct {
			Lang, Plant string
			OK          bool
		} `json:"rows"`
	}
	if err := json.Unmarshal([]byte(ga(t, "--json", "--lang", "py", "selftest").must(t).stdout), &rep); err != nil {
		t.Fatal(err)
	}
	for _, row := range rep.Rows {
		if row.Lang != "py" {
			t.Errorf("--lang py ran %+v", row)
		}
	}
}

// TestTypeScriptEnableRefusesConst: ts-text exports `repeat` as a const arrow function, which enable names and refuses.
func TestTypeScriptEnableRefusesConst(t *testing.T) {
	need(t, "node")
	need(t, "go")
	repo := project(t, "ts-text")
	ga(t, "bridge", repo, "src/text.ts").must(t)
	unitDir := filepath.Join(repo, "go", "src_text")
	src := filepath.Join(repo, "src", "text.ts")
	before := sha(t, src)
	r := ga(t, "enable", unitDir, "--force")
	if r.code != 1 || !strings.Contains(r.err, "export const repeat") {
		t.Fatalf("enable = %+v", r)
	}
	if sha(t, src) != before {
		t.Error("a refused enable edited the original")
	}
}
