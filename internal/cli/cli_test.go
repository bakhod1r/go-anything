package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/doctor"
)

func run(t *testing.T, env Env, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = RunEnv(context.Background(), env, args, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func fakeEnv(found bool) Env {
	look := func(string) (string, error) { return "/x/tool", nil }
	if !found {
		look = func(string) (string, error) { return "", errors.New("not found") }
	}
	return Env{
		Getenv: func(string) string { return "" },
		Now:    func() time.Time { return time.Unix(0, 0) },
		Doctor: doctor.Env{LookPath: look, Version: func(context.Context, string, []string) string { return "1.2.3" }},
	}
}

func TestHelpListsEveryCommand(t *testing.T) {
	t.Parallel()
	want := []string{
		"version", "help", "doctor", "log", "analyze", "bridge", "refresh", "build", "map", "record", "diff",
		"gate", "selftest", "rules", "enable", "disable", "bench", "report", "profile", "go", "fuzz",
		"setup", "mcp", "app", "obligations",
	}
	for _, args := range [][]string{{"help"}, {}} {
		code, out, _ := run(t, fakeEnv(true), args...)
		if code != 0 {
			t.Fatalf("code %d", code)
		}
		for _, name := range want {
			if !strings.Contains(out, "\n  "+name+" ") {
				t.Errorf("help lacks %q", name)
			}
		}
	}
}

func TestEveryCommandIsBuilt(t *testing.T) {
	t.Parallel()
	for _, c := range commands() {
		if c.phase != 0 || c.run == nil {
			t.Errorf("%s is not built (phase %d)", c.name, c.phase)
		}
	}
}

func TestAppAndObligationsUsage(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"app"}, {"app", "nope", "x"}, {"obligations"}, {"obligations", "attest", "r"}, {"app", "record", "x"}} {
		if code, _, _ := run(t, fakeEnv(true), args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	t.Parallel()
	tests := [][]string{
		{"nonsense"},
		{"--bogus", "version"},
		{"doctor", "extra"},
		{"log"},
		{"log", filepath.Join(os.TempDir(), "go-anything-does-not-exist-xyz")},
	}
	for _, args := range tests {
		if code, _, _ := run(t, fakeEnv(true), args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
}

func TestVersion(t *testing.T) {
	t.Parallel()
	code, out, _ := run(t, fakeEnv(true), "version")
	if code != 0 || !strings.HasPrefix(out, "go-anything ") {
		t.Fatalf("code %d out %q", code, out)
	}
	code, out, _ = run(t, fakeEnv(true), "--json", "version")
	if code != 0 || !strings.Contains(out, `"module":"github.com/bakhod1r/go-anything"`) {
		t.Fatalf("code %d out %q", code, out)
	}
	if code, out, _ = run(t, fakeEnv(true), "version", "--json"); code != 0 || !strings.HasPrefix(out, "{") {
		t.Fatalf("flags after the command must work: %d %q", code, out)
	}
}

func TestDoctorOutput(t *testing.T) {
	t.Parallel()
	code, out, _ := run(t, fakeEnv(false), "doctor")
	if code != 3 {
		t.Fatalf("code %d, want 3 when gofmt is missing", code)
	}
	for _, name := range []string{"node", "python3", "php", "ruby", "java", "dotnet", "cc", "c++", "cargo", "gofmt", "staticcheck"} {
		if !strings.Contains(out, "Missing "+name) {
			t.Errorf("doctor output lacks Missing %s:\n%s", name, out)
		}
	}
	if strings.Count(out, "Fix: ") != 12 {
		t.Errorf("want a fix per item:\n%s", out)
	}
	code, out, _ = run(t, fakeEnv(true), "doctor")
	if code != 0 || strings.Count(out, "Found ") != 12 {
		t.Fatalf("code %d:\n%s", code, out)
	}
	code, out, _ = run(t, fakeEnv(true), "doctor", "--json")
	if code != 0 || !strings.HasPrefix(out, "[{") {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestLog(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	l := audit.Log{Path: filepath.Join(repo, "go", "audit.jsonl"), Now: func() time.Time { return time.Unix(1700000000, 0) }, Version: "1"}
	if err := l.Append(audit.Event{Cmd: "gate", Unit: "slug", Pass: true, Detail: "all checks"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Append(audit.Event{Cmd: "diff", Unit: "slug", Detail: "3 groups"}); err != nil {
		t.Fatal(err)
	}
	code, out, _ := run(t, fakeEnv(true), "log", repo)
	if code != 0 {
		t.Fatal(code)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "gate") || !strings.Contains(lines[0], "ok") || !strings.Contains(lines[1], "fail") {
		t.Fatalf("out:\n%s", out)
	}
	_, out, _ = run(t, fakeEnv(true), "log", "--json", repo)
	if strings.Count(out, "\n") != 2 || !strings.Contains(out, `"cmd":"gate"`) {
		t.Fatalf("json out:\n%s", out)
	}
	if code, out, _ = run(t, fakeEnv(true), "log", t.TempDir()); code != 0 || out != "" {
		t.Fatalf("empty log: code %d out %q", code, out)
	}
}

func TestLogCorruptAudit(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "go"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go", "audit.jsonl"), []byte("junk\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := run(t, fakeEnv(true), "log", repo); code != 1 || !strings.Contains(stderr, "audit line 1") {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
}

func TestExitCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		err  error
		want int
	}{
		{nil, 0},
		{ErrVerdict, 1},
		{errors.New("boom"), 1},
		{usagef("x"), 2},
		{&NotBuiltError{"x", 2}, 2},
		{ErrEnvMissing, 3},
	}
	for _, tc := range tests {
		if got := exitCode(tc.err); got != tc.want {
			t.Errorf("exitCode(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}

func TestHelpFlag(t *testing.T) {
	t.Parallel()
	if code, _, _ := run(t, fakeEnv(true), "doctor", "-h"); code != 0 {
		t.Fatalf("code %d", code)
	}
}

func TestObligationsAttestAndWaiveAreNotTools(t *testing.T) {
	t.Parallel()
	for _, a := range []string{"attest", "waive"} {
		if _, err := toolArgv("obligations", toolInput{Args: []string{a, "r", "id"}}); err == nil || !strings.Contains(err.Error(), "not available over MCP") {
			t.Errorf("%s over MCP: %v", a, err)
		}
	}
	if _, err := toolArgv("obligations", toolInput{Args: []string{"r"}, Flags: map[string]any{"reason": "x"}}); err == nil {
		t.Error("--reason was accepted over MCP")
	}
	if _, err := toolArgv("obligations", toolInput{Args: []string{"r"}, Flags: map[string]any{"check": true}}); err != nil {
		t.Errorf("--check over MCP: %v", err)
	}
}
