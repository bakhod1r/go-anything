package compare

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/goldentest"
	"github.com/bakhod1r/go-anything/internal/value"
)

func at(channel, path, kind string) *At { return &At{Channel: channel, Path: path, Kind: kind} }

func TestStripIndexes(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"$":                "$",
		"$[0]":             "$[]",
		"$.items[12].name": "$.items[].name",
		"$[0][3]":          "$[][]",
		`$["a b"]`:         `$["a b"]`,
		`$["1"]`:           `$["1"]`,
		"${1}":             "${1}",
		"$.a[1x]":          "$.a[1x]",
		"$.a[":             "$.a[",
		"$[12":             "$[12",
	}
	for in, want := range tests {
		if got := StripIndexes(in); got != want {
			t.Errorf("StripIndexes(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGroups(t *testing.T) {
	t.Parallel()
	ms := []Mismatch{
		{"f", "f-1", at(ChanReturn, "$.items[0].name", KindText)},
		{"g", "g-1", at(ChanThrow, "$.type", KindType)},
		{"f", "f-2", at(ChanReturn, "$.items[7].name", KindText)},
		{"f", "f-3", at(ChanReturn, "$.items[2].name", KindText)},
		{"f", "f-4", at(ChanStdout, "$", KindText)},
		{"a", "a-1", at(ChanStdout, "$", KindText)},
	}
	gs := Groups(ms)
	if len(gs) != 4 {
		t.Fatalf("got %d groups: %+v", len(gs), gs)
	}
	if gs[0].Count != 3 || gs[0].Path != "$.items[].name" || !reflect.DeepEqual(gs[0].CaseIDs, []string{"f-1", "f-2", "f-3"}) || gs[0].First.Path != "$.items[0].name" {
		t.Fatalf("largest group: %+v", gs[0])
	}
	// the three singletons sort by fn, channel, path, kind
	if gs[1].Fn != "a" || gs[2].Fn != "f" || gs[3].Fn != "g" {
		t.Fatalf("tie order: %s %s %s", gs[1].Fn, gs[2].Fn, gs[3].Fn)
	}
	for _, g := range gs {
		if len(g.ID) != 6 {
			t.Errorf("id %q is not 6 hex digits", g.ID)
		}
	}
}

func TestGroupIDsAreStableAndDistinct(t *testing.T) {
	t.Parallel()
	a := Groups([]Mismatch{{"f", "1", at(ChanReturn, "$[3]", KindValue)}})
	b := Groups([]Mismatch{{"f", "9", at(ChanReturn, "$[8]", KindValue)}})
	if a[0].ID != b[0].ID {
		t.Fatalf("same cause, different ids: %s %s", a[0].ID, b[0].ID)
	}
	c := Groups([]Mismatch{{"f", "1", at(ChanReturn, "$[3]", KindText)}})
	d := Groups([]Mismatch{{"g", "1", at(ChanReturn, "$[3]", KindValue)}})
	if a[0].ID == c[0].ID || a[0].ID == d[0].ID {
		t.Fatalf("different causes share an id: %s %s %s", a[0].ID, c[0].ID, d[0].ID)
	}
	if a[0].ID != "" && fmt.Sprint(Groups(nil)) != "[]" {
		t.Fatal("no mismatches, no groups")
	}
}

// TestGoldenVerdict renders a verdict the way diff will print it: header,
// then each group largest first. It must never change by accident.
func TestGoldenVerdict(t *testing.T) {
	t.Parallel()
	o := Options{FloatTolerance: 1e-9, IgnoreKeyOrder: true}
	type call struct {
		fn   string
		want value.V
		got  value.V
	}
	calls := []call{
		{"slugify", value.String("hello-world"), value.String("hello_world")},
		{"slugify", value.String("a-b"), value.String("a_b")},
		{"slugify", value.String("same"), value.String("same")},
		{"stats", obj("items", value.List{value.Int(1), value.Int(2)}), obj("items", value.List{value.Int(1), value.Int(3)})},
		{"stats", obj("items", value.List{value.Int(5), value.Int(2)}), obj("items", value.List{value.Int(6), value.Int(2)})},
		{"stats", obj("n", value.Float(1)), obj("n", value.Int(1))},
		{"stats", obj("a", value.Int(1)), obj("a", value.Int(1), "b", value.Int(2))},
	}
	var ms []Mismatch
	for i, c := range calls {
		if at := Compare(ret(c.want), ret(c.got), o); at != nil {
			ms = append(ms, Mismatch{Fn: c.fn, CaseID: fmt.Sprintf("%s-%04d", c.fn, i), At: at})
		}
	}
	var b strings.Builder
	b.WriteString(Loosening{Options: o, KnownDiffs: 1, DroppedInputs: 2}.Header() + "\n")
	b.WriteString(MessagesNote(o, 3) + "\n")
	for _, g := range Groups(ms) {
		fmt.Fprintf(&b, "%s %s %s %s %s x%d\n", g.ID, g.Fn, g.Channel, g.Path, g.Kind, g.Count)
		fmt.Fprintf(&b, "  first: %s\n  cases: %s\n", g.First, strings.Join(g.CaseIDs, " "))
	}
	goldentest.Check(t, "verdict.txt", []byte(b.String()))
}
