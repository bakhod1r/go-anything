package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// maxText is the largest file body stored in a case; larger files keep their hash only.
const maxText = 64 << 10

var snapSkip = map[string]bool{"__pycache__": true, "node_modules": true, ".git": true}

// copyTree copies src into dst. The top-level directory "go" and any ".git" are not copied.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		if strings.SplitN(filepath.ToSlash(rel), "/", 2)[0] == "go" || d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path) //nolint:gosec // the fixture the user named
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm()) //nolint:gosec // target is under the temp work copy
	})
}

// snapshot maps every regular file under dir (relative, slash-separated) to its sha256.
func snapshot(dir string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if snapSkip[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasSuffix(d.Name(), ".pyc") {
			return nil
		}
		data, err := os.ReadFile(path) //nolint:gosec // the work copy
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		rel, _ := filepath.Rel(dir, path)
		out[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("snapshot %s: %w", dir, err)
	}
	return out, nil
}

// fileChanges compares two snapshots of a work dir and describes what changed.
func fileChanges(dir string, before, after map[string]string, norm func(string) string) (map[string]FileState, []string, error) {
	changed := map[string]FileState{}
	for rel, sum := range after {
		if before[rel] == sum {
			continue
		}
		st := FileState{SHA256: sum}
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel))) //nolint:gosec // the work copy
		if err != nil {
			return nil, nil, fmt.Errorf("read %s: %w", rel, err)
		}
		if len(data) <= maxText && utf8.Valid(data) {
			st.Text = norm(string(data))
		}
		changed[rel] = st
	}
	var removed []string
	for rel := range before {
		if _, ok := after[rel]; !ok {
			removed = append(removed, rel)
		}
	}
	sort.Strings(removed)
	return changed, removed, nil
}
