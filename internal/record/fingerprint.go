package record

import (
	"bytes"
	"context"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/bakhod1r/go-anything/internal/lang"
)

// Markers that delimit the block enable writes into an original file. The
// block does not count toward the fingerprint.
const (
	BlockBegin = ">>> go-anything:"
	BlockEnd   = "<<< go-anything:"
)

// Fingerprint is the FNV-1a 64 hash (16 hex digits) over the unit and the
// repo-local files it imports, transitively: for each file in sorted order its
// relative path, a NUL, its bytes with the enable block stripped, and a NUL.
// It also returns the number of files hashed.
func Fingerprint(ctx context.Context, l lang.Language, repo, unit string) (string, int, error) {
	files := map[string]bool{filepath.ToSlash(unit): true}
	pending := []string{filepath.ToSlash(unit)}
	for len(pending) > 0 {
		scans, err := l.Scan(ctx, repo, pending)
		if err != nil {
			return "", 0, fmt.Errorf("fingerprint %s: %w", unit, err)
		}
		pending = nil
		for _, s := range scans {
			for _, dep := range s.Imports.Local {
				if !files[dep] {
					files[dep] = true
					pending = append(pending, dep)
				}
			}
		}
	}
	return hashFiles(repo, files)
}

func hashFiles(repo string, files map[string]bool) (string, int, error) {
	names := make([]string, 0, len(files))
	for f := range files {
		names = append(names, f)
	}
	sort.Strings(names)
	h := fnv.New64a()
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(name)))
		if err != nil {
			return "", 0, fmt.Errorf("fingerprint: %w", err)
		}
		_, _ = h.Write([]byte(name))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(StripBlock(data))
		_, _ = h.Write([]byte{0})
	}
	return fmt.Sprintf("%016x", h.Sum64()), len(names), nil
}

// StripBlock removes every enable block: the lines from one containing
// BlockBegin through the next containing BlockEnd, inclusive.
func StripBlock(data []byte) []byte {
	if !bytes.Contains(data, []byte(BlockBegin)) {
		return data
	}
	var out [][]byte
	in := false
	for _, line := range bytes.SplitAfter(data, []byte("\n")) {
		switch {
		case !in && bytes.Contains(line, []byte(BlockBegin)):
			in = true
		case in && bytes.Contains(line, []byte(BlockEnd)):
			in = false
		case !in:
			out = append(out, line)
		}
	}
	return restorePHPNames(bytes.Join(out, nil))
}

// phpRenamed matches a function that enable renamed to __ga_orig_<name>.
var phpRenamed = regexp.MustCompile(`(function\s+&?\s*)__ga_orig_`)

// restorePHPNames undoes the renames enable makes in a PHP original, so the
// fingerprint of an enabled unit equals the one it had before.
func restorePHPNames(data []byte) []byte {
	return phpRenamed.ReplaceAll(data, []byte("${1}"))
}
