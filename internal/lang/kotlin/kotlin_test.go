package kotlin

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func lookup(path string) func(string) (string, error) {
	return func(string) (string, error) {
		if path == "" {
			return "", os.ErrNotExist
		}
		return path, nil
	}
}

func TestFindStdlib(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	touch(t, filepath.Join(home, "lib", "kotlin-stdlib.jar"))
	// kotlinc is a symlink into a target installation, as with Homebrew and SDKMAN.
	target := t.TempDir()
	touch(t, filepath.Join(target, "bin", "kotlinc"))
	touch(t, filepath.Join(target, "lib", "kotlin-stdlib.jar"))
	link := filepath.Join(t.TempDir(), "kotlinc")
	if err := os.Symlink(filepath.Join(target, "bin", "kotlinc"), link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	versioned := t.TempDir()
	touch(t, filepath.Join(versioned, "bin", "kotlinc"))
	touch(t, filepath.Join(versioned, "lib", "kotlin-stdlib-2.1.0.jar"))
	touch(t, filepath.Join(versioned, "lib", "kotlin-stdlib-2.1.0-sources.jar"))
	touch(t, filepath.Join(versioned, "lib", "kotlin-stdlib-jdk8-2.1.0.jar"))
	tests := []struct {
		name    string
		environ []string
		look    func(string) (string, error)
		want    string
	}{
		{"KOTLIN_HOME", []string{"KOTLIN_HOME=" + home}, lookup(""), filepath.Join(home, "lib", "kotlin-stdlib.jar")},
		{"through a symlink", nil, lookup(link), filepath.Join(target, "bin", "..", "lib", "kotlin-stdlib.jar")},
		{"a versioned jar", nil, lookup(filepath.Join(versioned, "bin", "kotlinc")), filepath.Join(versioned, "bin", "..", "lib", "kotlin-stdlib-2.1.0.jar")},
		{"the override", []string{StdlibEnv + "=" + filepath.Join(home, "lib", "kotlin-stdlib.jar")}, lookup(""), filepath.Join(home, "lib", "kotlin-stdlib.jar")},
	}
	for _, tc := range tests {
		got, err := FindStdlib(tc.environ, tc.look)
		same := false
		if err == nil {
			a, aerr := filepath.EvalSymlinks(got)
			b, berr := filepath.EvalSymlinks(tc.want)
			same = aerr == nil && berr == nil && a == b
		}
		if err != nil || !same {
			t.Errorf("%s: got %q, %v, want %q", tc.name, got, err, tc.want)
		}
	}
	if _, err := FindStdlib(nil, lookup("")); !errors.Is(err, ErrNoStdlib) {
		t.Errorf("nothing installed: %v", err)
	}
}
