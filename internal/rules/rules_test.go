package rules

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestAddAndList(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	if got, err := List(repo); err != nil || got != nil {
		t.Fatalf("empty repo: %v, %v", got, err)
	}
	tests := []struct {
		name      string
		rule      string
		wantAdded bool
		wantErr   error
		want      []string
	}{
		{"first", "slugify keeps the dash", true, nil, []string{"slugify keeps the dash"}},
		{"duplicate", "slugify keeps the dash", false, nil, []string{"slugify keeps the dash"}},
		{"spaces collapse", "  mean   of\nnothing\tthrows ", true, nil, []string{"slugify keeps the dash", "mean of nothing throws"}},
		{"empty", "   \n", false, ErrEmpty, []string{"slugify keeps the dash", "mean of nothing throws"}},
	}
	for _, tc := range tests {
		added, err := Add(repo, tc.rule)
		if added != tc.wantAdded || !errors.Is(err, tc.wantErr) {
			t.Fatalf("%s: added=%v err=%v", tc.name, added, err)
		}
		if got, _ := List(repo); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: rules = %q, want %q", tc.name, got, tc.want)
		}
	}
	data, err := os.ReadFile(Path(repo))
	if err != nil || !strings.HasPrefix(string(data), "# Rules") || !strings.HasSuffix(string(data), "- mean of nothing throws\n") {
		t.Errorf("file = %q, %v", data, err)
	}
}

func TestListIgnoresProse(t *testing.T) {
	t.Parallel()
	got := parse("# Rules\n\nsome prose\n- one\n-two\n- \n  - indented\n- two  \n")
	if want := []string{"one", "two"}; !reflect.DeepEqual(got, want) {
		t.Errorf("parse = %q, want %q", got, want)
	}
}
