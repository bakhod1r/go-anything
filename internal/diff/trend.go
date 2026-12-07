package diff

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/fsutil"
)

// TrendFile is the name of the trend log inside a unit's scratch directory.
const TrendFile = "trend.jsonl"

// stallEdits is how many port edits without gain make a diff stalled.
const stallEdits = 3

// StalledMessage is shown when edits stop helping.
const StalledMessage = "stop editing; show the user the mismatches"

// TrendEntry is one line of trend.jsonl: the result for one version of the port.
type TrendEntry struct {
	PortSHA string `json:"port_sha"`
	Passed  int    `json:"passed"`
	Total   int    `json:"total"`
}

// Stalled reports whether the last stallEdits entries, each a new version of
// the port, all passed no more cases than the entry before them.
func Stalled(entries []TrendEntry) bool {
	n := len(entries)
	if n < stallEdits+1 {
		return false
	}
	if last := entries[n-1]; last.Total > 0 && last.Passed >= last.Total {
		return false // nothing is left to stop editing for
	}
	base := entries[n-stallEdits-1].Passed
	for _, e := range entries[n-stallEdits:] {
		if e.Passed > base {
			return false
		}
	}
	return true
}

// PortSHA hashes the port's own source files: *.go in the unit directory
// except generated and test files, in name order.
func PortSHA(unitDir string) (string, error) {
	entries, err := os.ReadDir(unitDir)
	if err != nil {
		return "", fmt.Errorf("hash port: %w", err)
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") || n == "dispatch_gen.go" {
			continue
		}
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		data, err := os.ReadFile(filepath.Join(unitDir, n))
		if err != nil {
			return "", fmt.Errorf("hash port: %w", err)
		}
		_, _ = h.Write([]byte(n + "\x00"))
		_, _ = h.Write(data)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12], nil
}

// ReadTrend reads trend.jsonl. A missing file is an empty trend.
func ReadTrend(unitDir string) ([]TrendEntry, error) {
	f, err := os.Open(filepath.Join(unitDir, ".go-anything", TrendFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read trend: %w", err)
	}
	defer func() { _ = f.Close() }()
	var out []TrendEntry
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var e TrendEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("trend line %d: %w", n, err)
		}
		out = append(out, e)
	}
	return out, sc.Err()
}

// recordTrend appends the result for portSHA unless the last entry is the same
// port with the same result, in which case it returns the existing trend. The
// same port with a new result replaces the last entry.
func recordTrend(unitDir string, e TrendEntry) ([]TrendEntry, error) {
	entries, err := ReadTrend(unitDir)
	if err != nil {
		return nil, err
	}
	if n := len(entries); n > 0 && entries[n-1].PortSHA == e.PortSHA {
		if entries[n-1] == e {
			return entries, nil
		}
		// Same port, new result (the recording changed): keep one entry per
		// port version, but make it the latest result.
		entries[n-1] = e
		return entries, rewriteTrend(unitDir, entries)
	}
	line, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(unitDir, ".go-anything")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("write trend: %w", err)
	}
	if err := fsutil.AppendFile(filepath.Join(dir, TrendFile), append(line, '\n'), 0o644); err != nil {
		return nil, err
	}
	return append(entries, e), nil
}

func rewriteTrend(unitDir string, entries []TrendEntry) error {
	var b []byte
	for _, e := range entries {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		b = append(append(b, line...), '\n')
	}
	return fsutil.WriteFileAtomic(filepath.Join(unitDir, ".go-anything", TrendFile), b, 0o644)
}
