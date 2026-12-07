package goldentest

import (
	"os"
	"path/filepath"
	"testing"
)

type recorder struct {
	testing.TB
	failed bool
}

func (r *recorder) Helper()               {}
func (r *recorder) Fatalf(string, ...any) { r.failed = true }
func (r *recorder) Fatal(...any)          { r.failed = true }

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "testdata", "golden"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "testdata", "golden", "a.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	Check(t, "a.txt", []byte("one\ntwo\n"))
	r := &recorder{TB: t}
	Check(r, "a.txt", []byte("one\nTWO\n"))
	if !r.failed {
		t.Fatal("a differing output must fail")
	}
	r = &recorder{TB: t}
	Check(r, "missing.txt", nil)
	if !r.failed {
		t.Fatal("a missing golden file must fail")
	}
}

func TestFirstDiff(t *testing.T) {
	t.Parallel()
	if got := firstDiff([]byte("a\nb"), []byte("a\nc")); got != "line 2\n  want: b\n  got:  c" {
		t.Errorf("got %q", got)
	}
	if got := firstDiff([]byte("a"), []byte("a")); got != "(no line differs)" {
		t.Errorf("got %q", got)
	}
	if got := itoa(0) + itoa(120); got != "0120" {
		t.Errorf("itoa: %q", got)
	}
}
