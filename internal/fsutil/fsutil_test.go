package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteFileAtomic(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "a.json")
	for _, content := range []string{"one", "two and longer", ""} {
		if err := WriteFileAtomic(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(p)
		if err != nil || string(got) != content {
			t.Fatalf("got %q, %v; want %q", got, err, content)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("leftover files: %v", entries)
	}
}

func TestWriteFileAtomicFailureLeavesNothing(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a non-root unix user to make a directory read-only")
	}
	dir := t.TempDir()
	ro := filepath.Join(dir, "ro")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	if err := WriteFileAtomic(filepath.Join(ro, "x"), []byte("data"), 0o644); err == nil {
		t.Fatal("want error writing into read-only dir")
	}
	_ = os.Chmod(ro, 0o700)
	if entries, _ := os.ReadDir(ro); len(entries) != 0 {
		t.Fatalf("partial files left: %v", entries)
	}
}

func TestWriteFileAtomicKeepsOldOnFailure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "target")
	if err := os.Mkdir(p, 0o755); err != nil { // rename of a file over a directory fails
		t.Fatal(err)
	}
	if err := WriteFileAtomic(p, []byte("x"), 0o644); err == nil {
		t.Fatal("want error")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp file left behind: %v", entries)
	}
}

func TestAppendFile(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "log.jsonl")
	for _, l := range []string{"a\n", "b\n"} {
		if err := AppendFile(p, []byte(l), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := os.ReadFile(p)
	if string(got) != "a\nb\n" {
		t.Fatalf("got %q", got)
	}
	if err := AppendFile(filepath.Join(t.TempDir(), "no", "dir"), []byte("x"), 0o644); err == nil {
		t.Fatal("want error for missing dir")
	}
}

func TestResolve(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	tests := []struct {
		rel string
		ok  bool
	}{
		{"a/b.txt", true},
		{"./a", true},
		{"../x", false},
		{"a/../../x", false},
		{"/etc/passwd", false},
		{"", false},
	}
	for _, tc := range tests {
		got, err := Resolve(root, tc.rel)
		if tc.ok {
			if err != nil || got == "" {
				t.Errorf("Resolve(%q) = %q, %v", tc.rel, got, err)
			}
			continue
		}
		if !errors.Is(err, ErrEscape) {
			t.Errorf("Resolve(%q) err = %v, want ErrEscape", tc.rel, err)
		}
	}
}
