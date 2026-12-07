package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFileAtomicMissingDir(t *testing.T) {
	t.Parallel()
	if err := WriteFileAtomic(filepath.Join(t.TempDir(), "no", "a"), []byte("x"), 0o644); err == nil {
		t.Fatal("want error")
	}
}

func TestWriteFileAtomicRenameFails(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "d")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(target, []byte("x"), 0o644); err == nil {
		t.Fatal("want rename error")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp left behind: %v", entries)
	}
}

func TestAppendFileExtra(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "log")
	for _, s := range []string{"a\n", "b\n"} {
		if err := AppendFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := os.ReadFile(p)
	if string(got) != "a\nb\n" {
		t.Fatalf("got %q", got)
	}
	if err := AppendFile(filepath.Join(t.TempDir(), "no", "x"), nil, 0o644); err == nil {
		t.Fatal("want error")
	}
}

func TestSyncDirMissing(t *testing.T) {
	t.Parallel()
	if err := syncDir(filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Fatal("want error")
	}
}

func TestResolveTable(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, rel := range []string{"..", "../x", "/abs", "a/../../b", ""} {
		if _, err := Resolve(root, rel); err == nil {
			t.Errorf("%q: want escape", rel)
		}
	}
	got, err := Resolve(root, "a/./b")
	if err != nil || got != filepath.Join(root, "a", "b") {
		t.Fatalf("got %q %v", got, err)
	}
}

func FuzzResolve(f *testing.F) {
	for _, s := range []string{"a", "../x", "/x", "a/../b", "."} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, rel string) {
		got, err := Resolve("/root", rel)
		if err == nil && got != "/root" && !filepath.IsLocal(rel) {
			t.Fatalf("accepted %q", rel)
		}
	})
}
