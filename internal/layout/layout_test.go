package layout

import (
	"path/filepath"
	"testing"
)

func TestUnitName(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"src/slug.ts", "src_slug"},
		{"src/Slug-Utils.ts", "src_slug_utils"},
		{"colorsys.py", "colorsys"},
		{"lib/a.b/c.rb", "lib_a_b_c"},
		{"9lives.js", "u9lives"},
		{"__init__.py", "init"},
		{"", "unit"},
		{"///", "unit"},
	}
	for _, tc := range tests {
		if got := UnitName(tc.in); got != tc.want {
			t.Errorf("UnitName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPaths(t *testing.T) {
	t.Parallel()
	if got, want := AuditFile("r"), filepath.Join("r", "go", "audit.jsonl"); got != want {
		t.Errorf("AuditFile = %q, want %q", got, want)
	}
	if got, want := UnitDir("r", "slug"), filepath.Join("r", "go", "slug"); got != want {
		t.Errorf("UnitDir = %q, want %q", got, want)
	}
}
