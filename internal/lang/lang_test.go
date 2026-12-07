package lang_test

import (
	"errors"
	"testing"

	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/langtest"
	"github.com/bakhod1r/go-anything/internal/manifest"
)

func TestGoName(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"slugify": "Slugify", "hex_to_rgb": "HexToRgb", "wordCount": "WordCount", "_private": "Private",
		"9lives": "X9lives", "": "X", "snake_case_2": "SnakeCase2", "über": "Über", "a-b.c": "ABC",
	}
	for in, want := range tests {
		if got := lang.GoName(in); got != want {
			t.Errorf("GoName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAssignGoNamesResolvesCollisions(t *testing.T) {
	t.Parallel()
	ex := []manifest.Export{{Name: "a_b"}, {Name: "aB"}, {Name: "a_b", Owner: "K"}, {Name: "keep", GoName: "Keep"}, {Name: "keep2", GoName: "Keep2"}}
	lang.AssignGoNames(ex)
	want := []string{"AB", "AB2", "KAB", "Keep", "Keep2"}
	for i, e := range ex {
		if e.GoName != want[i] {
			t.Errorf("export %d GoName = %q, want %q", i, e.GoName, want[i])
		}
	}
	many := make([]manifest.Export, 12)
	for i := range many {
		many[i].Name = "x"
		many[i].Owner = ""
	}
	lang.AssignGoNames(many)
	seen := map[string]bool{}
	for _, e := range many {
		if seen[e.GoName] {
			t.Errorf("duplicate GoName %q", e.GoName)
		}
		seen[e.GoName] = true
	}
}

func TestRegistry(t *testing.T) {
	t.Parallel()
	js := &langtest.Fake{LangID: lang.JS, Extensions: []string{".js", ".ts"}}
	py := &langtest.Fake{LangID: lang.PY, Extensions: []string{".py"}}
	r := lang.NewRegistry(js, py)
	if got := r.All(); len(got) != 2 || got[0].ID() != lang.JS {
		t.Errorf("All = %v", got)
	}
	tests := []struct {
		id, unit string
		want     lang.ID
		err      bool
	}{
		{"", "src/a.TS", lang.JS, false},
		{"", "a.py", lang.PY, false},
		{"py", "a.js", lang.PY, false},
		{"", "a.rb", "", true},
		{"rb", "a.rb", "", true},
	}
	for _, tc := range tests {
		l, err := r.Resolve(tc.id, tc.unit)
		if tc.err {
			if !errors.Is(err, lang.ErrUnknownLanguage) {
				t.Errorf("Resolve(%q,%q) = %v", tc.id, tc.unit, err)
			}
			continue
		}
		if err != nil || l.ID() != tc.want {
			t.Errorf("Resolve(%q,%q) = %v, %v", tc.id, tc.unit, l, err)
		}
	}
}
