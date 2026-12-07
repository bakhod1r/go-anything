package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEveryCommandIsDocumented(t *testing.T) {
	t.Parallel()
	read := func(parts ...string) string {
		data, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	docs := map[string]string{"docs/reference.md": read("docs", "reference.md"), "llms.txt": read("llms.txt"), "README.md": read("README.md")}
	for _, cmd := range commands() {
		for file, text := range docs {
			if !strings.Contains(text, "`"+cmd.name+"`") && !strings.Contains(text, "`"+cmd.name+" ") && !strings.Contains(text, "`"+cmd.name+",") {
				t.Errorf("command %q is missing from %s", cmd.name, file)
			}
		}
	}
}

func TestSkillAndPluginFilesExist(t *testing.T) {
	t.Parallel()
	for _, p := range []string{
		"skills/go-anything/SKILL.md", "skills/go-anything/languages/typescript.md", "skills/go-anything/languages/python.md",
		"skills/go-anything/languages/ruby.md", "skills/go-anything/languages/php.md",
		"skills/go-anything/languages/java.md", "skills/go-anything/languages/kotlin.md", "skills/go-anything/languages/csharp.md",
		"skills/go-anything/languages/c.md", "skills/go-anything/languages/cpp.md", "skills/go-anything/languages/rust.md", "skills/go-anything/whole-app.md", "docs/whole-apps.md",
		".claude-plugin/plugin.json", ".claude-plugin/marketplace.json", ".mcp.json",
	} {
		data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(p)))
		if err != nil || len(bytes.TrimSpace(data)) == 0 {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if strings.HasSuffix(p, ".json") && !json.Valid(data) {
			t.Errorf("%s is not valid JSON", p)
		}
	}
}

// mcpSession runs `mcp` with the given request lines and returns the parsed responses.
func mcpSession(t *testing.T, env Env, flags []string, lines ...string) []map[string]any {
	t.Helper()
	var out, errb bytes.Buffer
	code := RunEnv(context.Background(), env, append([]string{"mcp"}, flags...), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, &errb)
	if code != 0 {
		t.Fatalf("mcp exited %d: %s", code, errb.String())
	}
	var msgs []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil || m["jsonrpc"] != "2.0" {
			t.Fatalf("stdout carries something that is not a protocol message: %q", l)
		}
		msgs = append(msgs, m)
	}
	return msgs
}

func toolText(m map[string]any) (string, bool) {
	r := m["result"].(map[string]any)
	return r["content"].([]any)[0].(map[string]any)["text"].(string), r["isError"].(bool)
}

func TestMCPServerOverTheCLI(t *testing.T) {
	t.Parallel()
	fx := newCLIFixture(t)
	call := func(id int, name, args string) string {
		return `{"jsonrpc":"2.0","id":` + string(rune('0'+id)) + `,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
	}
	msgs := mcpSession(t, fx.env, nil,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		call(3, "map", `{"args":["`+fx.repo+`"]}`),
		call(4, "bridge", `{"args":["`+fx.repo+`","src/a.fake"]}`),
		call(5, "analyze", `{"args":["`+fx.repo+`"],"flags":{"o":"/tmp/x"}}`),
		call(6, "version", `{}`),
	)
	if len(msgs) != 6 {
		t.Fatalf("%d responses: %v", len(msgs), msgs)
	}
	listed := map[string]bool{}
	for _, tool := range msgs[1]["result"].(map[string]any)["tools"].([]any) {
		listed[tool.(map[string]any)["name"].(string)] = true
	}
	for _, cmd := range commands() {
		want := cmd.phase == 0 && !toolSkip[cmd.name]
		if listed[strings.ReplaceAll(cmd.name, "-", "_")] != want {
			t.Errorf("tool %s listed = %v, want %v", cmd.name, !want, want)
		}
	}
	if txt, isErr := toolText(msgs[2]); isErr || !json.Valid([]byte(txt)) {
		t.Errorf("map = %q, %v", txt, isErr)
	}
	if txt, isErr := toolText(msgs[3]); !isErr || !strings.Contains(txt, "--write") {
		t.Errorf("bridge without --write = %q, %v", txt, isErr)
	}
	if _, err := os.Stat(filepath.Join(fx.repo, "go")); err == nil {
		t.Error("a read-only server wrote to the repo")
	}
	if txt, isErr := toolText(msgs[4]); !isErr || !strings.Contains(txt, "not available over MCP") {
		t.Errorf("analyze with a flag = %q, %v", txt, isErr)
	}
	if txt, isErr := toolText(msgs[5]); isErr || !strings.Contains(txt, `"name":"go-anything"`) {
		t.Errorf("version = %q, %v", txt, isErr)
	}

	// With --write the writing tools run, and the loosening flags are still refused.
	w := mcpSession(t, fx.env, []string{"--write"},
		call(1, "bridge", `{"args":["`+fx.repo+`","src/a.fake"]}`),
		call(2, "gate", `{"args":["x"],"flags":{"accept-known-diffs":true}}`),
		call(3, "enable", `{"args":["x"],"flags":{"force":true}}`),
		call(4, "go", `{"flags":{"agent":"rm -rf /"},"workload":["node","x.js"]}`),
		call(5, "diff", `{"args":["--force"]}`),
	)
	if txt, isErr := toolText(w[0]); isErr || !strings.Contains(txt, "src_a") {
		t.Errorf("bridge with --write = %q, %v", txt, isErr)
	}
	for i, flag := range map[int]string{1: "accept-known-diffs", 2: "force", 3: "agent"} {
		if txt, isErr := toolText(w[i]); !isErr || !strings.Contains(txt, "--"+flag) || !strings.Contains(txt, "not available over MCP") {
			t.Errorf("flag %s = %q, %v", flag, txt, isErr)
		}
	}
	if txt, isErr := toolText(w[4]); !isErr || !strings.Contains(txt, "starts with a dash") {
		t.Errorf("a flag smuggled in args = %q, %v", txt, isErr)
	}
	for _, name := range []string{"setup", "mcp", "help", "app"} {
		if listed[name] {
			t.Errorf("%s must not be a tool", name)
		}
	}
}

func TestToolArgv(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		tool  string
		in    string
		want  string
		fails string
	}{
		{"plain", "diff", `{"args":["u"]}`, "--json diff u", ""},
		{"flags sorted", "record", `{"args":["u"],"flags":{"pin-clock":true,"max-cases":50,"inputs":"a.jsonl"}}`, "--json record --inputs=a.jsonl --max-cases=50 --pin-clock=true u", ""},
		{"workload", "profile", `{"args":["r"],"workload":["node","a.js"]}`, "--json profile r -- node a.js", ""},
		{"read-only lang", "map", `{"args":["r"],"flags":{"lang":"py"}}`, "--json map --lang=py r", ""},
		{"read-only other flag", "map", `{"flags":{"q":true}}`, "", "read-only tool"},
		{"denied", "gate", `{"flags":{"accept-dropped":3}}`, "", "not available over MCP"},
		{"record build refused", "record", `{"args":["u"],"flags":{"build":"x"}}`, "", "not available over MCP"},
		{"flag not on the tool allowlist", "diff", `{"args":["u"],"flags":{"max-cases":5}}`, "", "does not take"},
		{"tool without flags", "gate", `{"args":["u"],"flags":{"jobs":2}}`, "", "does not take"},
		{"bad flag name", "diff", `{"flags":{"X y":1}}`, "", "bad flag name"},
		{"array flag", "diff", `{"flags":{"jobs":[1]}}`, "", "boolean, number or string"},
		{"dash arg", "diff", `{"args":["-x"]}`, "", "starts with a dash"},
	}
	for _, tc := range tests {
		var in toolInput
		dec := json.NewDecoder(strings.NewReader(tc.in))
		dec.UseNumber()
		if err := dec.Decode(&in); err != nil {
			t.Fatal(err)
		}
		got, err := toolArgv(tc.tool, in)
		switch {
		case tc.fails != "":
			if err == nil || !strings.Contains(err.Error(), tc.fails) {
				t.Errorf("%s: err = %v, want %q", tc.name, err, tc.fails)
			}
		case err != nil || strings.Join(got, " ") != tc.want:
			t.Errorf("%s: got %q, %v; want %q", tc.name, strings.Join(got, " "), err, tc.want)
		}
	}
}

func TestSetupCommandUsesTheGivenHome(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	fx := newCLIFixture(t)
	env := fx.env
	env.Home = home
	env.Doctor.Home = home
	env.Doctor.LookPath = func(string) (string, error) { return "", errors.New("not on PATH") } // no real claude may run
	code, out, errOut := run(t, env, "setup", "--dry-run")
	if code != 0 || !strings.Contains(out, "dry run: nothing was written") || !strings.Contains(out, "claude") {
		t.Fatalf("dry run: code %d\n%s\n%s", code, out, errOut)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Fatalf("dry run wrote %d entries", len(entries))
	}
	for i := 0; i < 2; i++ {
		if code, out, errOut = run(t, env, "setup"); code != 0 {
			t.Fatalf("setup: code %d\n%s\n%s", code, out, errOut)
		}
	}
	if !strings.Contains(out, "unchanged") || strings.Contains(out, "create") {
		t.Errorf("a second setup is not idempotent:\n%s", out)
	}
	skill, err := os.ReadFile(filepath.Join(home, ".claude", "skills", "go-anything", "SKILL.md"))
	if err != nil || !strings.HasPrefix(string(skill), "---\nname: go-anything") {
		t.Errorf("skill: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "go-anything", "languages", "python.md")); err != nil {
		t.Error(err)
	}
	// doctor reports the agents.
	_, dr, _ := run(t, env, "doctor")
	if !strings.Contains(dr, "agent-codex") || !strings.Contains(dr, "agent-cursor") {
		t.Errorf("doctor:\n%s", dr)
	}
	if code, out, _ = run(t, env, "--json", "setup", "--remove", "--agent", "cursor,codex"); code != 0 || !strings.Contains(out, `"op":"remove"`) {
		t.Errorf("remove: code %d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor", "rules", "go-anything.mdc")); err == nil {
		t.Error("remove left the cursor rule")
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "settings.json")); err != nil {
		t.Error("remove --agent cursor,codex touched gemini")
	}
}

func TestSetupRefusals(t *testing.T) {
	t.Parallel()
	fx := newCLIFixture(t)
	env := fx.env // Home is empty
	if code, _, errOut := run(t, env, "setup"); code != ExitEnv || !strings.Contains(errOut, "home") {
		t.Errorf("no home: code %d %s", code, errOut)
	}
	env.Home = t.TempDir()
	env.Doctor.LookPath = func(string) (string, error) { return "", errors.New("not on PATH") }
	if code, _, _ := run(t, env, "setup", "--agent", "vim"); code != ExitUsage {
		t.Errorf("unknown agent: code %d", code)
	}
	if code, _, _ := run(t, env, "setup", "extra"); code != ExitUsage {
		t.Errorf("extra argument: code %d", code)
	}
}

func TestP6UsageErrors(t *testing.T) {
	t.Parallel()
	fx := newCLIFixture(t)
	for _, args := range [][]string{
		{"profile"}, {"profile", "repo"}, {"profile", "--", "node", "x.js"},
		{"go"}, {"go", "--end-state", "weird", "--", "node", "x.js"}, {"go", "a", "b"},
		{"fuzz"}, {"record", "unit", "--from-tests"}, {"record", "unit", "--", "node", "--test"}, {"mcp", "extra"},
	} {
		if code, _, errOut := run(t, fx.env, args...); code != ExitUsage {
			t.Errorf("%v: code %d, stderr %q, want usage error", args, code, errOut)
		}
	}
	// A workload in a language that cannot be profiled yet names the profiler to use.
	if code, _, errOut := run(t, fx.env, "profile", fx.repo, "--", "ruby", "x.rb"); code == 0 || !strings.Contains(errOut, "stackprof") {
		t.Errorf("ruby: code %d %s", code, errOut)
	}
}

func TestSplitDashes(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, before, after string }{
		{"a b", "a b", ""},
		{"a -- b c", "a", "b c"},
		{"-- b", "", "b"},
		{"a -- b -- c", "a", "b -- c"},
	}
	for _, tc := range tests {
		b, a := splitDashes(strings.Fields(tc.in))
		if strings.Join(b, " ") != tc.before || strings.Join(a, " ") != tc.after {
			t.Errorf("%q: before %q after %q", tc.in, b, a)
		}
	}
}
