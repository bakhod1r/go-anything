package fuzz

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/value"
)

func TestSaveRecordsAppendedCases(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	c := cases.Case{ID: "f-1", Fn: "f", Args: []value.V{value.Int(1)}, Result: cases.Result{OK: value.Int(2)}, ArgsAfter: []value.V{}, Source: cases.SourceGenerated}
	line, err := cases.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	data := append(append([]byte(nil), line...), '\n')
	hash, n, _ := cases.HashLines(strings.NewReader(string(data)), -1)
	rf, _ := cases.MarshalRecordedFrom(cases.RecordedFrom{Fingerprint: "fp", Cases: n, CasesHash: hash})
	for name, b := range map[string][]byte{cases.CasesFile: data, cases.RecordedFromFile: rf} {
		if werr := os.WriteFile(filepath.Join(dir, name), b, 0o644); werr != nil {
			t.Fatal(werr)
		}
	}
	found := []finding{{
		in:   cases.Input{Fn: "f", Args: []value.V{value.Int(5)}},
		want: compare.Observed{Result: cases.Result{OK: value.Int(6)}},
	}}
	saved, err := save(dir, nil, found, nil)
	if err != nil || saved != 1 {
		t.Fatalf("save = %d, %v", saved, err)
	}
	if _, verr := cases.Verify(os.DirFS(dir), "fp"); verr != nil {
		t.Fatalf("Verify after save: %v", verr)
	}
	// A line added by hand afterwards is tampering.
	f, err := os.OpenFile(filepath.Join(dir, cases.CasesFile), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(string(line) + "\n")
	_ = f.Close()
	if _, err := cases.Verify(os.DirFS(dir), "fp"); !errors.Is(err, cases.ErrTampered) {
		t.Fatalf("hand append: err = %v, want ErrTampered", err)
	}
}
