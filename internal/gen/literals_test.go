package gen

import (
	"slices"
	"testing"
)

func TestSourceLiteralsFindsStringsAndRegexWords(t *testing.T) {
	t.Parallel()
	src := "const SEP = \"-\";\nconst x = 'it\\'s';\n// \"ignored comment\"\nconst re = /^(?:foo|barbaz)\\s+\\d/g;\nfunction f(s) { return s.replace(/[^a-z]+/g, SEP); }\nlet big = \"" + string(make([]byte, 0)) + "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\";\n"
	got := SourceLiterals(src)
	for _, want := range []string{"-", "it's", "foo", "barbaz", " \t", "7"} {
		if !slices.Contains(got, want) {
			t.Errorf("literals lack %q: %q", want, got)
		}
	}
	for _, bad := range []string{"ignored comment", "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"} {
		if slices.Contains(got, bad) {
			t.Errorf("literals hold %q", bad)
		}
	}
	if !slices.IsSorted(got) || !slices.Equal(got, SourceLiterals(src)) {
		t.Error("the result is not sorted and stable")
	}
}
