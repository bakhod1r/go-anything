//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/cli"
	"github.com/bakhod1r/go-anything/internal/value"
	"github.com/bakhod1r/go-anything/internal/worker"
)

func need(t *testing.T, program string) {
	t.Helper()
	if _, err := exec.LookPath(program); err != nil {
		t.Skipf("%s is not installed", program)
	}
}

// project copies a fixture into a temp dir whose base name is the fixture name,
// because the ports import goanything.local/<fixture>/internal/garuntime.
func project(t *testing.T, fixture string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), fixture)
	src := filepath.Join("..", "testdata", "fixtures", fixture)
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

type result struct {
	code        int
	stdout, err string
}

// ga runs the CLI in process with the real environment.
func ga(t *testing.T, args ...string) result {
	t.Helper()
	return gaEnv(t, cli.DefaultEnv(), args...)
}

func gaEnv(t *testing.T, env cli.Env, args ...string) result {
	t.Helper()
	var out, errb bytes.Buffer
	code := cli.RunEnv(context.Background(), env, args, strings.NewReader(""), &out, &errb)
	return result{code: code, stdout: out.String(), err: errb.String()}
}

func (r result) must(t *testing.T) result {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
	}
	return r
}

func usePort(t *testing.T, unitDir, port string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "ports", port))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unitDir, "port.go"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readCases(t *testing.T, unitDir string) []cases.Case {
	t.Helper()
	f, err := os.Open(filepath.Join(unitDir, cases.CasesFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []cases.Case
	for c, err := range cases.Read(f) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func errTypes(cs []cases.Case) map[string]int {
	out := map[string]int{}
	for _, c := range cs {
		if c.Result.IsErr() {
			out[c.Result.Err.Type]++
		}
	}
	return out
}

func recordedFrom(t *testing.T, unitDir string) cases.RecordedFrom {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(unitDir, cases.RecordedFromFile))
	if err != nil {
		t.Fatal(err)
	}
	rf, err := cases.ParseRecordedFrom(data)
	if err != nil {
		t.Fatal(err)
	}
	return rf
}

func TestNodeJS(t *testing.T) {
	need(t, "node")
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	repo := project(t, "js-slug")
	unitDir := filepath.Join(repo, "go", "src_slug")

	t.Run("analyze", func(t *testing.T) {
		var rep struct {
			Format    string `json:"format"`
			StartHere string `json:"start_here"`
			Units     []struct {
				Path    string `json:"path"`
				Exports []struct {
					Name string `json:"name"`
				} `json:"exports"`
				Kept []struct {
					Name   string `json:"name"`
					Reason string `json:"reason"`
				} `json:"kept"`
			} `json:"units"`
		}
		r := ga(t, "--json", "analyze", repo).must(t)
		if err := json.Unmarshal([]byte(r.stdout), &rep); err != nil {
			t.Fatal(err)
		}
		if rep.Format != "go-anything/analyze@1" || rep.StartHere != "src/slug.js" || len(rep.Units) != 1 || len(rep.Units[0].Exports) != 4 {
			t.Fatalf("report = %+v", rep)
		}
		plan := filepath.Join(t.TempDir(), "plan.md")
		ga(t, "analyze", repo, "-o", plan).must(t)
		if data, err := os.ReadFile(plan); err != nil || !strings.Contains(string(data), "slugify") {
			t.Errorf("plan.md: %v", err)
		}
	})

	t.Run("bridge", func(t *testing.T) {
		r := ga(t, "bridge", repo, "src/slug.js").must(t)
		if !strings.Contains(r.stdout, "kept mapWords: takes a callback") {
			t.Errorf("kept export not reported:\n%s", r.stdout)
		}
		if r2 := ga(t, "bridge", repo, "src/slug.js"); r2.code == 0 || !strings.Contains(r2.err, "already bridged") {
			t.Errorf("a second bridge was not refused: %+v", r2)
		}
		ga(t, "build", unitDir).must(t)
		c, err := worker.Start(context.Background(), bridge.WorkerPath(unitDir), worker.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		names, err := c.Exports(context.Background())
		if err != nil || strings.Join(names, ",") != "slugify,truncate,mean,jitter" {
			t.Errorf("stub worker exports = %v, %v", names, err)
		}
		resp, err := c.Call(context.Background(), "slugify", []value.V{value.String("x")})
		if err != nil || resp.Result.Err == nil || resp.Result.Err.Type != "Unported" {
			t.Errorf("stub call = %+v, %v", resp, err)
		}
		m := ga(t, "map", repo).must(t)
		if !strings.Contains(m.stdout, "src_slug") {
			t.Errorf("map:\n%s", m.stdout)
		}
	})

	t.Run("record", func(t *testing.T) {
		ga(t, "record", unitDir).must(t)
		first, _ := os.ReadFile(filepath.Join(unitDir, cases.CasesFile))
		cs := readCases(t, unitDir)
		if len(cs) < 50 {
			t.Fatalf("only %d cases", len(cs))
		}
		types := errTypes(cs)
		if types["TypeError"] == 0 || types["RangeError"] == 0 {
			t.Errorf("error cases = %v", types)
		}
		ga(t, "record", unitDir).must(t)
		second, _ := os.ReadFile(filepath.Join(unitDir, cases.CasesFile))
		if !bytes.Equal(first, second) {
			t.Error("two recordings differ")
		}
		if rf := recordedFrom(t, unitDir); rf.Nondeterministic == 0 {
			t.Errorf("Math.random cases were not dropped: %+v", rf)
		}
		for _, c := range cs {
			if c.Fn == "jitter" && c.Args[0] == value.V(value.Int(0)) {
				t.Errorf("a random case was kept: %+v", c)
			}
		}
		ga(t, "record", unitDir, "--pin-clock").must(t)
		pinned := 0
		for _, c := range readCases(t, unitDir) {
			if c.Fn == "jitter" {
				pinned++
			}
		}
		if pinned != 21 {
			t.Errorf("--pin-clock kept %d jitter cases, want 21", pinned)
		}
		if rf := recordedFrom(t, unitDir); rf.Nondeterministic != 0 {
			t.Errorf("pinned recording is nondeterministic: %+v", rf)
		}
	})

	t.Run("given inputs and secrets", func(t *testing.T) {
		in := filepath.Join(t.TempDir(), "in.jsonl")
		if err := os.WriteFile(in, []byte(`{"fn":"slugify","args":["Given Input Here"]}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		ga(t, "record", unitDir, "--inputs", in).must(t)
		var given int
		for _, c := range readCases(t, unitDir) {
			if c.Source == cases.SourceGiven {
				given++
				if c.Result.OK != value.V(value.String("given-input-here")) {
					t.Errorf("given case = %+v", c)
				}
			}
		}
		if given != 1 {
			t.Errorf("%d given cases", given)
		}
		if err := os.WriteFile(in, []byte(`{"fn":"slugify","args":["tok-ABCDEFGH-12345"]}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		env := cli.DefaultEnv()
		env.Environ = func() []string { return append(os.Environ(), "SERVICE_API_KEY=tok-ABCDEFGH-12345") }
		r := gaEnv(t, env, "record", unitDir, "--inputs", in)
		if r.code == 0 || !strings.Contains(r.err, "SERVICE_API_KEY") || strings.Contains(r.err+r.stdout, "ABCDEFGH") {
			t.Errorf("secret not refused cleanly: %+v", r)
		}
		ga(t, "record", unitDir).must(t) // leave a clean recording
	})

	t.Run("diff", func(t *testing.T) {
		usePort(t, unitDir, "js-slug/good.go")
		r := ga(t, "diff", unitDir).must(t)
		if !strings.Contains(r.stdout, "comparison") || !strings.Contains(r.stdout, "passed") {
			t.Errorf("good port:\n%s", r.stdout)
		}
		var res struct {
			Pass          bool `json:"pass"`
			Total, Passed int
		}
		if err := json.Unmarshal([]byte(ga(t, "--json", "diff", unitDir).must(t).stdout), &res); err != nil || !res.Pass || res.Passed != res.Total {
			t.Errorf("good port json = %+v, %v", res, err)
		}

		usePort(t, unitDir, "js-slug/off_by_one.go")
		r = ga(t, "diff", unitDir)
		if r.code != cli.ExitVerdict || !strings.Contains(r.stdout, "group ") || !strings.Contains(r.stdout, "truncate return") {
			t.Fatalf("off by one: code %d\n%s", r.code, r.stdout)
		}
		red := ga(t, "diff", unitDir, "--redact")
		if red.code != cli.ExitVerdict || !strings.Contains(red.stdout, "sha256=") || strings.Contains(red.stdout, "Hello World") {
			t.Errorf("redact:\n%s", red.stdout)
		}
		var j struct {
			Pass   bool `json:"pass"`
			Groups []struct {
				ID, Fn, Channel string
				Count           int
			} `json:"groups"`
		}
		if err := json.Unmarshal([]byte(ga(t, "--json", "diff", unitDir).stdout), &j); err != nil || j.Pass || len(j.Groups) != 1 || j.Groups[0].Fn != "truncate" {
			t.Errorf("json = %+v, %v", j, err)
		}

		usePort(t, unitDir, "js-slug/wrong_error.go")
		r = ga(t, "diff", unitDir)
		if r.code != cli.ExitVerdict || !strings.Contains(r.stdout, "truncate throw") {
			t.Errorf("wrong error type:\n%s", r.stdout)
		}
	})

	t.Run("stalled", func(t *testing.T) {
		good, err := os.ReadFile(filepath.Join("..", "testdata", "ports", "js-slug", "good.go"))
		if err != nil {
			t.Fatal(err)
		}
		var out string
		for i := 1; i <= 5; i++ {
			bad := strings.Replace(string(good), "units[:int(n)]", "units[:int(n)+"+string(rune('0'+i))+"]", 1)
			bad = strings.Replace(bad, "float64(len(units)) <= n {", "float64(len(units)) <= n+"+string(rune('0'+i))+" {", 1)
			if err := os.WriteFile(filepath.Join(unitDir, "port.go"), []byte(bad), 0o644); err != nil {
				t.Fatal(err)
			}
			out = ga(t, "diff", unitDir).stdout
		}
		if !strings.Contains(out, "stalled: stop editing; show the user the mismatches") {
			t.Errorf("no stall message:\n%s", out)
		}
	})

	t.Run("refresh after a signature edit", func(t *testing.T) {
		repo := project(t, "js-slug")
		ga(t, "bridge", repo, "src/slug.js").must(t)
		unitDir := filepath.Join(repo, "go", "src_slug")
		src := filepath.Join(repo, "src", "slug.js")
		data, _ := os.ReadFile(src)
		edited := strings.Replace(string(data), "export function truncate(s, n) {", "export function truncate(s, n, ellipsis = '') {", 1)
		edited = strings.Replace(edited, " * @param {number} n\n * @returns {string}", " * @param {number} n\n * @param {string} [ellipsis]\n * @returns {string}", 1)
		if err := os.WriteFile(src, []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
		ga(t, "refresh", unitDir).must(t)
		if port, _ := os.ReadFile(filepath.Join(unitDir, "port.go")); !strings.Contains(string(port), "func Truncate(s string, n float64, ellipsis string)") {
			t.Errorf("port.go after refresh:\n%s", port)
		}
		ga(t, "build", unitDir).must(t)
	})
}

func TestTypeScript(t *testing.T) {
	need(t, "node")
	repo := project(t, "ts-text")
	ga(t, "bridge", repo, "src/text.ts").must(t)
	unitDir := filepath.Join(repo, "go", "src_text")
	port, _ := os.ReadFile(filepath.Join(unitDir, "port.go"))
	for _, want := range []string{"func WordCount(text string) (float64, error)", "func Capitalize(text string, all bool) (string, error)", "func Repeat(text string, times float64) (string, error)"} {
		if !strings.Contains(string(port), want) {
			t.Errorf("port.go lacks %q:\n%s", want, port)
		}
	}
	ga(t, "build", unitDir).must(t)
	ga(t, "record", unitDir).must(t)
	cs := readCases(t, unitDir)
	if len(cs) < 50 || errTypes(cs)["TypeError"] == 0 || errTypes(cs)["RangeError"] == 0 {
		t.Errorf("%d cases, errors %v", len(cs), errTypes(cs))
	}
}

func TestPython(t *testing.T) {
	need(t, "python3")
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	repo := project(t, "py-colors")
	unitDir := filepath.Join(repo, "go", "colors")

	var rep struct {
		Units []struct {
			Exports []struct {
				Name string `json:"name"`
			} `json:"exports"`
		} `json:"units"`
	}
	if err := json.Unmarshal([]byte(ga(t, "--json", "analyze", repo).must(t).stdout), &rep); err != nil || len(rep.Units) != 1 || len(rep.Units[0].Exports) != 5 {
		t.Fatalf("analyze = %+v, %v", rep, err)
	}
	ga(t, "bridge", repo, "colors.py").must(t)
	port, _ := os.ReadFile(filepath.Join(unitDir, "port.go"))
	for _, want := range []string{"func RgbToHex(r int64, g int64, b int64) (string, error)", "func Blend(a float64, b float64, t float64) (float64, error)", "func Palette(colors *[]string, names *garuntime.Map) ([]string, error)"} {
		if !strings.Contains(string(port), want) {
			t.Errorf("port.go lacks %q:\n%s", want, port)
		}
	}
	ga(t, "build", unitDir).must(t)

	given := filepath.Join(t.TempDir(), "given.jsonl")
	if err := os.WriteFile(given, []byte(`{"fn":"hex_to_rgb","args":["#ff8800"]}`+"\n"+`{"fn":"blend","args":[1.0,3.0]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ga(t, "record", unitDir, "--inputs", given).must(t)
	first, _ := os.ReadFile(filepath.Join(unitDir, cases.CasesFile))
	cs := readCases(t, unitDir)
	if len(cs) < 50 || errTypes(cs)["ValueError"] == 0 {
		t.Fatalf("%d cases, errors %v", len(cs), errTypes(cs))
	}
	ga(t, "record", unitDir, "--inputs", given).must(t)
	if second, _ := os.ReadFile(filepath.Join(unitDir, cases.CasesFile)); !bytes.Equal(first, second) {
		t.Error("two recordings differ")
	}

	usePort(t, unitDir, "py-colors/good.go")
	if r := ga(t, "diff", unitDir).must(t); !strings.Contains(r.stdout, "passed") {
		t.Errorf("good port:\n%s", r.stdout)
	}
	usePort(t, unitDir, "py-colors/off_by_one.go")
	if r := ga(t, "diff", unitDir); r.code != cli.ExitVerdict || !strings.Contains(r.stdout, "group ") {
		t.Errorf("off by one: code %d\n%s", r.code, r.stdout)
	}

	// Float tolerance: 1e-12 off fails exactly, passes at 1e-9, fails at 1e-15,
	// and a tolerance above 1e-6 needs --allow-large-tolerance.
	usePort(t, unitDir, "py-colors/float_tol.go")
	if r := ga(t, "diff", unitDir); r.code != cli.ExitVerdict {
		t.Errorf("exact comparison accepted a float difference:\n%s", r.stdout)
	}
	ga(t, "record", unitDir, "--float-tolerance", "1e-9").must(t)
	if r := ga(t, "diff", unitDir).must(t); !strings.Contains(r.stdout, "comparison loosened: float tolerance 1e-9") {
		t.Errorf("loosened header missing:\n%s", r.stdout)
	}
	ga(t, "record", unitDir, "--float-tolerance", "1e-15").must(t)
	if r := ga(t, "diff", unitDir); r.code != cli.ExitVerdict {
		t.Errorf("a tolerance of 1e-15 accepted the difference:\n%s", r.stdout)
	}
	if r := ga(t, "record", unitDir, "--float-tolerance", "0.01"); r.code == 0 || !strings.Contains(r.err, "allow-large-tolerance") {
		t.Errorf("a large tolerance was accepted: %+v", r)
	}
	ga(t, "record", unitDir, "--float-tolerance", "0.01", "--allow-large-tolerance").must(t)

	if m := ga(t, "map", repo).must(t); !strings.Contains(m.stdout, "colors") || !strings.Contains(m.stdout, "recording=ok") {
		t.Errorf("map:\n%s", m.stdout)
	}
	// Editing the original makes the recording stale and diff refuses.
	src := filepath.Join(repo, "colors.py")
	data, _ := os.ReadFile(src)
	if err := os.WriteFile(src, append(data, []byte("\n# edited\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := ga(t, "diff", unitDir); r.code == 0 || !strings.Contains(r.err, "stale") {
		t.Errorf("stale recording not refused: %+v", r)
	}
	if m := ga(t, "map", repo).must(t); !strings.Contains(m.stdout, "recording=stale") {
		t.Errorf("map after edit:\n%s", m.stdout)
	}
}

// TestMain keeps Python from writing __pycache__ next to the fixtures it imports.
func TestMain(m *testing.M) {
	_ = os.Setenv("PYTHONDONTWRITEBYTECODE", "1")
	os.Exit(m.Run())
}
