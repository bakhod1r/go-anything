//go:build e2e

package e2e

import (
	"path/filepath"
	"strings"
	"testing"
)

// rsLifecycle runs bridge, record, gate, enable, disable on the Rust fixture with one bridge.
func rsLifecycle(t *testing.T, bridge string) {
	need(t, "cargo")
	need(t, "go")
	if bridge == "cgo" {
		need(t, "cc")
	}
	repo := project(t, "rs-parse")
	unitDir := filepath.Join(repo, "go", "src_parse")
	orig := filepath.Join(repo, "src", "parse.rs")
	build := filepath.Join(repo, "build.rs")
	cargo := []string{"test", "-q", "--", "--nocapture"}
	ga(t, "bridge", repo, "src/parse.rs").must(t)
	ga(t, "build", unitDir).must(t)
	ga(t, "record", unitDir).must(t)
	installGood(t, unitDir, "rs-parse")
	beforeUnit, beforeBuild := sha(t, orig), sha(t, build)

	t.Run("the recording holds Empty and panic", func(t *testing.T) {
		got := errTypes(readCases(t, unitDir))
		if got["Empty"] == 0 || got["panic"] == 0 {
			t.Errorf("error types %v", got)
		}
	})
	t.Run("the original's tests pass and never reach Go", func(t *testing.T) {
		out, err := run(t, repo, []string{"GO_ANYTHING_TRACE=1"}, "cargo", cargo...)
		if err != nil || strings.Contains(out, "-> go") {
			t.Fatalf("%v\n%s", err, out)
		}
	})
	ga(t, "gate", unitDir).must(t)
	t.Run("enable, and the rebuilt tests call Go", func(t *testing.T) {
		ga(t, "enable", unitDir, "--bridge", bridge).must(t)
		for _, f := range []string{orig, build} {
			if !strings.Contains(string(mustRead(t, f)), ">>> go-anything:src_parse on") {
				t.Errorf("%s has no block", f)
			}
		}
		out, err := run(t, repo, []string{"GO_ANYTHING_TRACE=1"}, "cargo", cargo...)
		if err != nil || !strings.Contains(out, "-> go") {
			t.Fatalf("the rebuilt tests do not call Go: %v\n%s", err, out)
		}
	})
	t.Run("record and diff still work while enabled", func(t *testing.T) {
		ga(t, "diff", unitDir).must(t)
	})
	t.Run("bench prints a verdict", func(t *testing.T) {
		r := ga(t, "bench", unitDir, "--passes", "1").must(t)
		if !strings.Contains(r.stdout, "verdict:") {
			t.Errorf("bench:\n%s", r.stdout)
		}
	})
	t.Run("disable restores the sources", func(t *testing.T) {
		ga(t, "disable", unitDir).must(t)
		if sha(t, orig) != beforeUnit || sha(t, build) != beforeBuild {
			t.Error("a file differs from its state before enable")
		}
		out, err := run(t, repo, []string{"GO_ANYTHING_TRACE=1"}, "cargo", cargo...)
		if err != nil || strings.Contains(out, "-> go") {
			t.Fatalf("after disable: %v\n%s", err, out)
		}
	})
}

func TestRustCgoLifecycle(t *testing.T)        { rsLifecycle(t, "cgo") }
func TestRustSubprocessLifecycle(t *testing.T) { rsLifecycle(t, "subprocess") }
