package enable

import (
	"errors"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/manifest"
)

func TestRustUnitEdit(t *testing.T) {
	t.Parallel()
	m := &manifest.Manifest{Unit: "src/p.rs", Exports: []manifest.Export{{Name: "add"}}}
	tests := []struct {
		name    string
		src     string
		want    []string
		wantErr bool
	}{
		{"guard at entry", "pub fn add(a: i32, mut b: i32) -> i32 {\n    a + b\n}\n", []string{"ga_bridge::add(a, b)", "mod ga_bridge", `include!("../b.rs")`}, false},
		{"body on the brace line", "pub fn add(a: i32) -> i32 { a }\n", nil, true},
		{"declared twice", "pub fn add(a: i32) -> i32 {\n a\n}\npub fn add(a: i32) -> i32 {\n a\n}\n", nil, true},
		{"takes self", "pub fn add(self, a: i32) -> i32 {\n a\n}\n", nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, _, err := rustUnitEdit(m, "u", []byte(tc.src), "../b.rs")
			if tc.wantErr {
				if !errors.Is(err, ErrCannotRebind) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tc.want {
				if !strings.Contains(string(out), w) {
					t.Errorf("missing %q in\n%s", w, out)
				}
			}
		})
	}
}

func TestRustBuildRS(t *testing.T) {
	t.Parallel()
	out, _, err := rustBuildRS([]byte("fn main() {\n    println!(\"x\");\n}\n"), "u", BridgeCgo, "go/bin/libga_u.a")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"__go_anything();", "GO_ANYTHING_MODE", "rustc-link-lib=static=ga_u"} {
		if !strings.Contains(string(out), w) {
			t.Errorf("missing %q", w)
		}
	}
	if _, _, err := rustBuildRS([]byte("// nothing\n"), "u", BridgeCgo, "a/libx.a"); !errors.Is(err, ErrCannotRebind) {
		t.Errorf("no main: %v", err)
	}
}
