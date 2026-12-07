package fsutil

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrEscape reports a path that leaves the directory it must stay inside.
var ErrEscape = errors.New("path escapes its root")

// tempFile is the part of *os.File that WriteFileAtomic uses.
type tempFile interface {
	Name() string
	Write([]byte) (int, error)
	Chmod(fs.FileMode) error
	Sync() error
	Close() error
}

// fileOps is the seam between WriteFileAtomic and the file system, so tests
// can fail each step.
type fileOps struct {
	createTemp func(dir, pattern string) (tempFile, error)
	rename     func(oldpath, newpath string) error
	remove     func(path string) error
}

func osOps() fileOps {
	return fileOps{
		createTemp: func(dir, pattern string) (tempFile, error) { return os.CreateTemp(dir, pattern) },
		rename:     os.Rename,
		remove:     os.Remove,
	}
}

// WriteFileAtomic writes data to path so readers see either the old file or
// the whole new one. It writes a temp file in the same directory, syncs it,
// renames it over path and syncs the directory. On failure no temp file stays.
// A symlink at path is resolved first, so the target is replaced and the link
// stays. An existing file keeps its permission bits; perm applies only to a
// file that does not exist yet.
func WriteFileAtomic(path string, data []byte, perm fs.FileMode) error {
	return writeFileAtomic(osOps(), path, data, perm)
}

func writeFileAtomic(ops fileOps, path string, data []byte, perm fs.FileMode) (err error) {
	if resolved, rerr := filepath.EvalSymlinks(path); rerr == nil {
		path = resolved
	}
	if info, serr := os.Stat(path); serr == nil {
		perm = info.Mode().Perm()
	}
	dir := filepath.Dir(path)
	f, err := ops.createTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = ops.remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err = f.Chmod(perm); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err = f.Sync(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err = ops.rename(tmp, path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return syncDir(dir)
}

// AppendFile appends data to path in a single write and syncs it. Creating
// the file is part of the call. Callers append whole lines.
func AppendFile(path string, data []byte, perm fs.FileMode) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, perm)
	if err != nil {
		return fmt.Errorf("append %s: %w", path, err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("append %s: %w", path, cerr)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return fmt.Errorf("append %s: %w", path, err)
	}
	if err = f.Sync(); err != nil {
		return fmt.Errorf("append %s: %w", path, err)
	}
	return nil
}

// Resolve joins rel onto root and fails with ErrEscape unless rel is a local
// path (relative, no "..", not rooted). Use it for every path that comes from
// case data or config.
// A symlink inside root that points outside it is refused too.
func Resolve(root, rel string) (string, error) {
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("resolve %q: %w", rel, ErrEscape)
	}
	full := filepath.Join(root, rel)
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return full, nil // root does not exist yet: no link to follow
	}
	if li, lerr := os.Lstat(full); lerr == nil && li.Mode()&fs.ModeSymlink != 0 {
		if _, eerr := filepath.EvalSymlinks(full); eerr != nil {
			return "", fmt.Errorf("resolve %q: dangling symlink: %w", rel, ErrEscape)
		}
	}
	realFull, err := evalExisting(full)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", rel, err)
	}
	if r, rerr := filepath.Rel(realRoot, realFull); rerr != nil || !filepath.IsLocal(r) && r != "." {
		return "", fmt.Errorf("resolve %q: symlink leaves the root: %w", rel, ErrEscape)
	}
	return full, nil
}

// evalExisting resolves symlinks in the longest existing prefix of p and
// appends the rest, so a path that does not exist yet can be checked.
func evalExisting(p string) (string, error) {
	rest := ""
	for {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(resolved, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", err
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("sync dir %s: %w", dir, err)
	}
	defer func() { _ = d.Close() }()
	// Some platforms refuse fsync on a directory; the rename already happened.
	_ = d.Sync()
	return nil
}
