//go:build e2e

package e2e

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRecordInARepoOutsideTheTempDir checks the sandbox default: the driver writes its run files into
// <unit>/.go-anything, which for a real repo is not under the temporary directory.
func TestRecordInARepoOutsideTheTempDir(t *testing.T) {
	need(t, "python3")
	need(t, "go")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home directory: %v", err)
	}
	base, err := os.MkdirTemp(home, "ga-e2e-outside-")
	if err != nil {
		t.Skipf("cannot make a directory outside the temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	if rel, rerr := filepath.Rel(os.TempDir(), base); rerr == nil && !strings.HasPrefix(rel, "..") {
		t.Skip("the home directory is under the temp dir, so this test proves nothing")
	}
	src := filepath.Join("..", "testdata", "fixtures", "py-colors")
	repo := filepath.Join(base, "py-colors")
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(repo, rel), 0o755)
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		return os.WriteFile(filepath.Join(repo, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	ga(t, "bridge", repo, "colors.py").must(t)
	unitDir := filepath.Join(repo, "go", "colors")
	ga(t, "build", unitDir).must(t)
	r := ga(t, "record", unitDir)
	if r.code != 0 {
		t.Fatalf("record in a repo outside the temp dir failed:\nstdout: %s\nstderr: %s", r.stdout, r.err)
	}
	if strings.Contains(r.err, "Operation not permitted") {
		t.Errorf("the sandbox blocked the driver:\n%s", r.err)
	}
}

// TestPythonKeepsTheUnitsOwnExceptionClass runs a recorded custom exception through enable: the caller
// that catches the unit's class must still catch it in go mode.
func TestPythonKeepsTheUnitsOwnExceptionClass(t *testing.T) {
	need(t, "python3")
	need(t, "go")
	repo := t.TempDir()
	src := "class OutOfRange(Exception):\n    pass\n\n\ndef check(n):\n    if not isinstance(n, int) or isinstance(n, bool):\n        raise TypeError(\"not an int\")\n    if n > 3:\n        raise OutOfRange(\"too big\")\n    return n\n"
	port := "package errs\n\nimport \"goanything.local/" + filepath.Base(repo) + "/internal/garuntime\"\n\n" +
		"func Check(n garuntime.Value) (garuntime.Value, error) {\n\ti, ok := n.(garuntime.Int)\n\tif !ok {\n\t\treturn nil, garuntime.Errorf(\"TypeError\", \"not an int\")\n\t}\n\tif i > 3 {\n\t\treturn nil, garuntime.Errorf(\"errs.OutOfRange\", \"too big\")\n\t}\n\treturn i, nil\n}\n"
	caller := "import errs\ntry:\n    errs.check(9)\nexcept errs.OutOfRange as e:\n    print('caught', type(e).__module__, type(e).__name__)\n"
	for name, text := range map[string]string{"errs.py": src, "caller.py": caller} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ga(t, "bridge", repo, "errs.py").must(t)
	unitDir := filepath.Join(repo, "go", "errs")
	ga(t, "build", unitDir).must(t)
	given := filepath.Join(repo, "given.jsonl")
	if err := os.WriteFile(given, []byte("{\"fn\":\"check\",\"args\":[9]}\n{\"fn\":\"check\",\"args\":[1]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ga(t, "record", unitDir, "--inputs", given, "--allow-dropped", "100").must(t)
	if got := errTypes(readCases(t, unitDir)); got["errs.OutOfRange"] == 0 {
		t.Fatalf("recorded error types %v, want the qualified errs.OutOfRange", got)
	}
	if err := os.WriteFile(filepath.Join(unitDir, "port.go"), []byte(port), 0o644); err != nil {
		t.Fatal(err)
	}
	portTest := "package errs\n\nimport (\n\t\"testing\"\n\n\t\"goanything.local/" + filepath.Base(repo) + "/internal/garuntime\"\n)\n\n" +
		"func TestCheck(t *testing.T) {\n\tif got, err := Check(garuntime.Int(2)); err != nil || got != garuntime.Int(2) {\n\t\tt.Errorf(\"Check(2) = %v, %v\", got, err)\n\t}\n\tif _, err := Check(garuntime.Int(9)); err == nil {\n\t\tt.Error(\"9 was accepted\")\n\t}\n}\n"
	if err := os.WriteFile(filepath.Join(unitDir, "port_test.go"), []byte(portTest), 0o644); err != nil {
		t.Fatal(err)
	}
	ga(t, "diff", unitDir).must(t)
	ga(t, "gate", unitDir).must(t)
	ga(t, "enable", unitDir).must(t)
	out, err := run(t, repo, []string{"GO_ANYTHING_MODE=go"}, "python3", "caller.py")
	if err != nil || !strings.Contains(out, "caught errs OutOfRange") {
		t.Fatalf("the caller did not catch the unit's own class: %v\n%s", err, out)
	}
}
