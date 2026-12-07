package fsutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteFilePerm(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix permissions")
	}
	tests := []struct {
		name     string
		existing fs.FileMode // 0 = file does not exist
		arg      fs.FileMode
		want     fs.FileMode
	}{
		{"new uses arg", 0, 0o644, 0o644},
		{"new strict", 0, 0o600, 0o600},
		{"existing 0600 kept", 0o600, 0o644, 0o600},
		{"existing 0755 kept", 0o755, 0o600, 0o755},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := filepath.Join(t.TempDir(), "f")
			if tc.existing != 0 {
				if err := os.WriteFile(p, []byte("old"), tc.existing); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(p, tc.existing); err != nil {
					t.Fatal(err)
				}
			}
			if err := WriteFileAtomic(p, []byte("new"), tc.arg); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != tc.want {
				t.Errorf("perm = %o, want %o", info.Mode().Perm(), tc.want)
			}
		})
	}
}

func TestWriteFileFollowsSymlink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "real.txt")
	link := filepath.Join(dir, "link.txt")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.txt", link); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := WriteFileAtomic(link, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "new" {
		t.Errorf("target = %q", b)
	}
}

type fakeFile struct {
	name                     string
	werr, cherr, serr, clerr error
	closed                   int
}

func (f *fakeFile) Name() string                { return f.name }
func (f *fakeFile) Write(b []byte) (int, error) { return len(b), f.werr }
func (f *fakeFile) Chmod(fs.FileMode) error     { return f.cherr }
func (f *fakeFile) Sync() error                 { return f.serr }
func (f *fakeFile) Close() error                { f.closed++; return f.clerr }

func TestWriteFileAtomicStepFailures(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	tests := []struct {
		name  string
		file  *fakeFile
		cerr  error
		rerr  error
		wantR int // remove calls
	}{
		{"create", &fakeFile{}, boom, nil, 0},
		{"write", &fakeFile{werr: boom}, nil, nil, 1},
		{"chmod", &fakeFile{cherr: boom}, nil, nil, 1},
		{"sync", &fakeFile{serr: boom}, nil, nil, 1},
		{"close", &fakeFile{clerr: boom}, nil, nil, 1},
		{"rename", &fakeFile{}, nil, boom, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			removed := 0
			ops := fileOps{
				createTemp: func(string, string) (tempFile, error) {
					if tc.cerr != nil {
						return nil, tc.cerr
					}
					return tc.file, nil
				},
				rename: func(string, string) error { return tc.rerr },
				remove: func(string) error { removed++; return nil },
			}
			err := writeFileAtomic(ops, filepath.Join(t.TempDir(), "x"), []byte("d"), 0o644)
			if !errors.Is(err, boom) {
				t.Fatalf("err = %v, want boom", err)
			}
			if removed != tc.wantR {
				t.Errorf("removed = %d, want %d", removed, tc.wantR)
			}
		})
	}
}

func TestResolveRejectsEscapingSymlink(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := os.Mkdir(filepath.Join(root, "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("in", filepath.Join(root, "ok")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "gone-"), filepath.Join(root, "dangle")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/nonexistent-ga-target", filepath.Join(root, "dangle2")); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		rel     string
		wantErr bool
	}{
		{"plain.txt", false},
		{"in/new.txt", false},
		{"ok/new.txt", false},
		{"out", true},
		{"out/file", true},
		{"dangle2", true},
		{"new/deep/file", false},
	}
	for _, tc := range tests {
		_, err := Resolve(root, tc.rel)
		if (err != nil) != tc.wantErr {
			t.Errorf("Resolve(%q) err = %v, want error %v", tc.rel, err, tc.wantErr)
		}
		if err != nil && !errors.Is(err, ErrEscape) {
			t.Errorf("Resolve(%q) err = %v, want ErrEscape", tc.rel, err)
		}
	}
	if _, err := Resolve(filepath.Join(root, "missing-root"), "a"); err != nil {
		t.Errorf("missing root: %v", err)
	}
}
