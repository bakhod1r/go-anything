package record

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/value"
)

// ErrNoTestCalls reports a test command that never called an export of the unit.
var ErrNoTestCalls = errors.New("the test command made no calls to the unit's exports")

// captureTests runs the test command with the unit's exports watched and
// returns the calls it made as inputs, without the ones already in have. At
// most maxCases (default DefaultTestCases) new inputs are kept per export.
func captureTests(ctx context.Context, l lang.Language, repo string, m *manifest.Manifest, cmd []string, have []cases.Input, maxCases int) ([]cases.Input, error) {
	cp, ok := l.(lang.Capturer)
	if !ok {
		return nil, fmt.Errorf("--from-tests for %s: %w", l.ID(), lang.ErrUnsupported)
	}
	tmp, err := os.MkdirTemp("", "go-anything-tests-*")
	if err != nil {
		return nil, fmt.Errorf("--from-tests: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	out := filepath.Join(tmp, "calls.jsonl")
	if cerr := cp.Capture(ctx, repo, m, cmd, out); cerr != nil {
		return nil, fmt.Errorf("--from-tests: %w", cerr)
	}
	f, err := os.Open(out)
	if err != nil {
		return nil, fmt.Errorf("--from-tests: %w", err)
	}
	defer func() { _ = f.Close() }()
	limit := maxCases
	if limit <= 0 {
		limit = DefaultTestCases
	}
	seen := map[string]bool{}
	for _, in := range have {
		seen[inputKey(in)] = true
	}
	perFn := map[string]int{}
	var got []cases.Input
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		in, err := cases.UnmarshalInput(sc.Bytes())
		if err != nil {
			continue // a line the capture could not write cleanly is not a case
		}
		if _, known := m.Export(in.Fn); !known {
			continue
		}
		in.Source = cases.SourceTests
		k := inputKey(in)
		if seen[k] || perFn[in.Fn] >= limit {
			continue
		}
		seen[k] = true
		perFn[in.Fn]++
		got = append(got, in)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("--from-tests: read calls: %w", err)
	}
	if len(got) == 0 {
		return nil, fmt.Errorf("%s: %w", strings.Join(cmd, " "), ErrNoTestCalls)
	}
	return got, nil
}

// DefaultTestCases caps the inputs taken from tests per export.
const DefaultTestCases = 256

func inputKey(in cases.Input) string {
	return in.Fn + "\x00" + value.Canonical(value.List(in.Args))
}
