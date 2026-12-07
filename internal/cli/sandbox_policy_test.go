package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSandboxPolicyAllowsTheUnitRunDir(t *testing.T) {
	t.Parallel()
	unit := filepath.Join(t.TempDir(), "go", "u")
	if err := os.MkdirAll(unit, 0o755); err != nil {
		t.Fatal(err)
	}
	p := sandboxPolicy(unit)
	want, err := filepath.EvalSymlinks(unit)
	if err != nil {
		t.Fatal(err)
	}
	want = filepath.Join(want, ".go-anything")
	if !slices.Contains(p.Writable, want) {
		t.Errorf("writable = %v, want it to hold %s", p.Writable, want)
	}
	if !slices.Contains(p.Writable, os.TempDir()) {
		t.Errorf("the temporary directory is no longer writable: %v", p.Writable)
	}
}
