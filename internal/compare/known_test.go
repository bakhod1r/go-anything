package compare

import (
	"errors"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/value"
)

func recorded() cases.Case {
	return cases.Case{
		ID: "f-1", Fn: "f", Args: []value.V{value.Int(1)},
		Result: cases.Result{OK: value.String("orig")}, ArgsAfter: []value.V{value.Int(1)}, Source: cases.SourceGenerated,
	}
}

func knownFor(t *testing.T, actual cases.Result) *KnownDiffs {
	t.Helper()
	k, err := NewKnownDiffs([]KnownDiff{{Fn: "f", Args: []value.V{value.Int(1)}, Actual: actual, Reason: "go is right here"}})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestJudgeBothDirections(t *testing.T) {
	t.Parallel()
	c := recorded()
	port := func(v value.V) Observed { return Observed{Result: cases.Result{OK: v}, ArgsAfter: c.ArgsAfter} }
	known := knownFor(t, cases.Result{OK: value.String("port")})

	tests := []struct {
		name string
		got  Observed
		kd   *KnownDiffs
		want Status
	}{
		{"no entry, match", port(value.String("orig")), nil, StatusMatch},
		{"no entry, differs", port(value.String("port")), nil, StatusMismatch},
		{"entry, port differs exactly as recorded", port(value.String("port")), known, StatusKnown},
		{"entry, port differs differently", port(value.String("other")), known, StatusMismatch},
		{"entry, port now equals original: stale", port(value.String("orig")), known, StatusStale},
		{"entry for another call is ignored", port(value.String("port")), mustKnown(t, "f", value.Int(2)), StatusMismatch},
		{"entry, port panics", Observed{Panic: "x"}, known, StatusMismatch},
		{"entry, matching result but stdout differs", Observed{Result: cases.Result{OK: value.String("port")}, ArgsAfter: c.ArgsAfter, Stdout: "noise"}, known, StatusKnown},
	}
	for _, tc := range tests {
		j := Judge(c, tc.got, tc.kd, Options{})
		if j.Status != tc.want {
			t.Errorf("%s: status %v, want %v", tc.name, j.Status, tc.want)
		}
		if (j.Status == StatusMismatch) != (j.At != nil) {
			t.Errorf("%s: At set = %v for status %v", tc.name, j.At != nil, j.Status)
		}
	}
}

func TestJudgeKnownErrorRequiresMessage(t *testing.T) {
	t.Parallel()
	c := recorded()
	known := knownFor(t, cases.Result{Err: &cases.Error{Type: "E", Message: "exact message"}})
	same := Observed{Result: cases.Result{Err: &cases.Error{Type: "E", Message: "exact message"}}, ArgsAfter: c.ArgsAfter}
	other := Observed{Result: cases.Result{Err: &cases.Error{Type: "E", Message: "different"}}, ArgsAfter: c.ArgsAfter}
	if got := Judge(c, same, known, Options{}).Status; got != StatusKnown {
		t.Errorf("same message: %v", got)
	}
	if got := Judge(c, other, known, Options{}).Status; got != StatusMismatch {
		t.Errorf("different message: %v", got)
	}
}

func mustKnown(t *testing.T, fn string, args ...value.V) *KnownDiffs {
	t.Helper()
	k, err := NewKnownDiffs([]KnownDiff{{Fn: fn, Args: args, Actual: cases.Result{OK: value.String("port")}, Reason: "r"}})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestNewKnownDiffsRejects(t *testing.T) {
	t.Parallel()
	ok := KnownDiff{Fn: "f", Args: []value.V{value.Int(1)}, Reason: "r"}
	for name, entries := range map[string][]KnownDiff{
		"no reason": {{Fn: "f"}},
		"no fn":     {{Reason: "r"}},
		"duplicate": {ok, ok},
	} {
		if _, err := NewKnownDiffs(entries); !errors.Is(err, ErrBadKnownDiff) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	var none *KnownDiffs
	if none.Len() != 0 {
		t.Error("nil Len")
	}
	if _, ok := none.Lookup("f", nil); ok {
		t.Error("nil Lookup")
	}
}

func TestReadKnownDiffs(t *testing.T) {
	t.Parallel()
	in := `{"fn":"f","args":[1,"a"],"actual":{"ok":"x"},"reason":"why"}` + "\n\n" +
		`{"fn":"g","args":[],"actual":{"err":{"type":"E","message":"m"}},"reason":"because"}` + "\n"
	es, err := ReadKnownDiffs(strings.NewReader(in))
	if err != nil || len(es) != 2 {
		t.Fatalf("got %d, %v", len(es), err)
	}
	if es[0].Actual.OK != value.String("x") || es[1].Actual.Err.Type != "E" || es[1].Reason != "because" {
		t.Fatalf("parsed: %+v", es)
	}
	k, err := NewKnownDiffs(es)
	if err != nil || k.Len() != 2 {
		t.Fatal(err)
	}
	if _, ok := k.Lookup("f", []value.V{value.Int(1), value.String("a")}); !ok {
		t.Error("lookup by fn and args failed")
	}
	for _, bad := range []string{
		`{"fn":"f","args":[],"actual":{},"reason":"r"}`,
		`{"fn":"f","args":[],"actual":{"ok":1,"err":{"type":"E","message":""}},"reason":"r"}`,
		`{"fn":"f","args":[],"reason":"r"}`,
		`{"fn":"f","args":[],"actual":{"ok":1}}`,
		`{"fn":"f","args":[{"$t":"x"}],"actual":{"ok":1},"reason":"r"}`,
		`{"fn":"f","args":[],"actual":{"ok":{"$t":"x"}},"reason":"r"}`,
		`{"fn":"f","args":[],"actual":{"ok":1},"reason":"r","extra":1}`,
		`nope`,
	} {
		if _, err := ReadKnownDiffs(strings.NewReader(bad)); err == nil || !strings.Contains(err.Error(), "line 1") {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
}

func TestStatusString(t *testing.T) {
	t.Parallel()
	for s, want := range map[Status]string{StatusMatch: "match", StatusMismatch: "mismatch", StatusKnown: "known difference", StatusStale: "stale known difference", 99: "unknown"} {
		if s.String() != want {
			t.Errorf("%d = %q", s, s.String())
		}
	}
}
