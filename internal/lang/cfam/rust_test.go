package cfam

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/manifest"
)

const rsSource = `
pub enum E { Empty, Bad(String) }
pub fn parse(s: &str) -> Result<i64, E> {
    if s.is_empty() { return Err(E::Empty); }
    Ok(1)
}
pub fn first(s: &str) -> Option<u8> { s.bytes().next() }
pub fn boom(i: usize) -> String { vec![String::new()].get(i).unwrap().clone() }
pub fn generic<T>(x: T) -> T { x }
pub fn mutates(x: &mut i32) {}
fn private(x: i32) -> i32 { x }
impl S { pub fn method(&self) {} }
mod inner { pub fn nested() {} }
`

func TestParseRustUnit(t *testing.T) {
	t.Parallel()
	got := map[string]cfunc{}
	for _, f := range parseRustUnit(rsSource) {
		got[f.name] = f
	}
	for _, gone := range []string{"private", "method", "nested"} {
		if _, ok := got[gone]; ok {
			t.Errorf("%s was found", gone)
		}
	}
	tests := []struct {
		name   string
		reason string
		throws string
		kind   kind
	}{
		{"parse", "", "Empty", kInt},
		{"first", "", "", kOption},
		{"boom", "", "panic", kStdStr},
		{"generic", "is generic", "", kVoid},
		{"mutates", "takes a mutable reference", "", kVoid},
	}
	for _, tc := range tests {
		f, ok := got[tc.name]
		if !ok {
			t.Fatalf("%s not found", tc.name)
		}
		if !strings.Contains(f.reason, tc.reason) || (tc.reason == "" && f.reason != "") {
			t.Errorf("%s reason = %q, want %q", tc.name, f.reason, tc.reason)
		}
		if tc.throws != "" && (len(f.throws) == 0 || f.throws[0] != tc.throws) {
			t.Errorf("%s throws = %v, want %s", tc.name, f.throws, tc.throws)
		}
		if tc.reason == "" && f.ret.kind != tc.kind {
			t.Errorf("%s return kind = %v, want %v", tc.name, f.ret.kind, tc.kind)
		}
	}
}

func TestRustMainHasOneArmPerExport(t *testing.T) {
	t.Parallel()
	var fs []cfunc
	for _, f := range parseRustUnit(rsSource) {
		if f.reason == "" {
			fs = append(fs, f)
		}
	}
	src := rustMain(fs, "mod unit;")
	for _, f := range fs {
		if !strings.Contains(src, `name: "`+f.name+`"`) {
			t.Errorf("no entry for %s", f.name)
		}
	}
	if !strings.Contains(src, "catch_unwind") {
		t.Error("calls are not wrapped in catch_unwind")
	}
}

func TestWriteRustBridge(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "u.rs"), []byte(rsSource), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := NewRust().Discover(context.Background(), repo, "u.rs")
	if err != nil {
		t.Fatal(err)
	}
	m := &manifest.Manifest{Unit: "u.rs", Lang: "rs", Exports: d.Exports}
	for _, mode := range []string{"cgo", "subprocess"} {
		unit := filepath.Join(repo, "go", "u"+mode)
		file, err := NewRust().WriteRustBridge(repo, unit, m, mode, "/w/worker")
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if !strings.Contains(text, "pub fn parse(") || !strings.Contains(text, "pub fn first(") {
			t.Errorf("%s: signatures missing", mode)
		}
		if (mode == "cgo") != strings.Contains(text, `extern "C"`) {
			t.Errorf("%s: extern block mismatch", mode)
		}
	}
}
