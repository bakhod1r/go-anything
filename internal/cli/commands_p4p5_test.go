package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestP4P5UsageErrors(t *testing.T) {
	t.Parallel()
	tests := [][]string{
		{"gate"}, {"gate", "a", "b"}, {"selftest", "extra"}, {"rules"}, {"rules", "a", "b"},
		{"enable"}, {"disable"}, {"bench"}, {"report"}, {"bench", "a", "b"},
		{"gate", "--accept-dropped"},
	}
	for _, args := range tests {
		if code, _, _ := run(t, fakeEnv(true), args...); code != ExitUsage {
			t.Errorf("%v: code %d, want %d", args, code, ExitUsage)
		}
	}
}

func TestP4P5NeedABridgedUnit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, cmd := range []string{"gate", "enable", "disable", "bench", "report"} {
		code, _, stderr := run(t, fakeEnv(true), cmd, dir)
		if code != ExitVerdict || !strings.Contains(stderr, "not bridged") {
			t.Errorf("%s: code %d stderr %q", cmd, code, stderr)
		}
	}
}

func TestRulesAddAndList(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	env := fakeEnv(true)
	if code, out, _ := run(t, env, "rules", repo); code != 0 || out != "" {
		t.Fatalf("empty list: code %d out %q", code, out)
	}
	if code, out, _ := run(t, env, "rules", repo, "--add", "mean of nothing throws RangeError"); code != 0 || !strings.HasPrefix(out, "added: ") {
		t.Fatalf("add: code %d out %q", code, out)
	}
	if code, out, _ := run(t, env, "rules", repo, "--add", "mean of nothing throws RangeError"); code != 0 || !strings.HasPrefix(out, "already listed: ") {
		t.Fatalf("add again: code %d out %q", code, out)
	}
	if code, out, _ := run(t, env, "rules", repo); code != 0 || out != "- mean of nothing throws RangeError\n" {
		t.Fatalf("list: code %d out %q", code, out)
	}
	code, out, _ := run(t, env, "--json", "rules", repo)
	var list []string
	if code != 0 || json.Unmarshal([]byte(out), &list) != nil || len(list) != 1 {
		t.Fatalf("json: code %d out %q", code, out)
	}
	if code, _, stderr := run(t, env, "rules", repo, "--add", "   "); code != ExitVerdict || !strings.Contains(stderr, "needs some text") {
		t.Errorf("blank add: code %d stderr %q", code, stderr)
	}
	log, err := os.ReadFile(filepath.Join(repo, "go", "audit.jsonl"))
	if err != nil || strings.Count(string(log), `"cmd":"rules"`) != 1 {
		t.Errorf("audit = %q, %v", log, err)
	}
}
