//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const caseJS = `'use strict';

function lower(s) {
  return s.toLowerCase();
}

function upper(s) {
  return s.toUpperCase();
}

module.exports = { lower, upper };
`

// The naive port is what the first change-case port did (docs/verification/js-change-case.md): Go's own case
// mappings. They differ from JavaScript on final sigma, U+0130 and the sharp s.
const naivePort = `package text

import (
	"strings"

	"goanything.local/%s/internal/garuntime"
)

func Lower(s garuntime.Value) (garuntime.Value, error) {
	x, ok := s.(string)
	if !ok {
		return nil, garuntime.Errorf("TypeError", "s.toLowerCase is not a function")
	}
	return strings.ToLower(x), nil
}

func Upper(s garuntime.Value) (garuntime.Value, error) {
	x, ok := s.(string)
	if !ok {
		return nil, garuntime.Errorf("TypeError", "s.toUpperCase is not a function")
	}
	return strings.ToUpper(x), nil
}
`

// TestGeneratedInputsCatchANaiveCaseMappingPort: with no hand-made inputs, record must produce cases on which a
// port that uses strings.ToLower and strings.ToUpper fails diff. The first verification run needed 2806
// hand-written inputs to find this.
func TestGeneratedInputsCatchANaiveCaseMappingPort(t *testing.T) {
	need(t, "node")
	need(t, "go")
	repo := filepath.Join(t.TempDir(), "casemap")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "text.js"), []byte(caseJS), 0o644); err != nil {
		t.Fatal(err)
	}
	ga(t, "bridge", repo, "text.js").must(t)
	unitDir := filepath.Join(repo, "go", "text")
	ga(t, "build", unitDir).must(t)
	ga(t, "record", unitDir, "--allow-dropped", "100").must(t)
	if err := os.WriteFile(filepath.Join(unitDir, "port.go"), []byte(strings.Replace(naivePort, "%s", "casemap", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	r := ga(t, "diff", unitDir)
	if r.code == 0 {
		t.Fatalf("a naive case-mapping port passed the generated recording:\n%s", r.stdout)
	}
	for _, want := range []string{"lower", "upper"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("no mismatch group for %s:\n%s", want, r.stdout)
		}
	}
	// A recording is deterministic: recording again gives the same cases.
	first := string(mustRead(t, filepath.Join(unitDir, "cases.jsonl")))
	ga(t, "record", unitDir, "--allow-dropped", "100").must(t)
	if string(mustRead(t, filepath.Join(unitDir, "cases.jsonl"))) != first {
		t.Error("recording twice gave different cases")
	}
}
