package setup

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
)

type fakeClaude struct {
	has          bool
	adds, rmoves int
	err          error
}

func (f *fakeClaude) Has(context.Context) (bool, error) { return f.has, f.err }
func (f *fakeClaude) Add(context.Context) error         { f.adds++; f.has = true; return nil }
func (f *fakeClaude) Remove(context.Context) error      { f.rmoves++; f.has = false; return nil }

func skill() fs.FS {
	return fstest.MapFS{
		"SKILL.md":            {Data: []byte("# skill\n")},
		"languages/python.md": {Data: []byte("python\n")},
	}
}

// tree returns every file under dir, relative, with its content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func names(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func ops(r *Result) map[string]int {
	out := map[string]int{}
	for _, a := range r.Actions {
		out[a.Op]++
	}
	return out
}

func run(t *testing.T, o Options) *Result {
	t.Helper()
	res, err := Run(context.Background(), o)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func TestInstallIsIdempotentForAllAgents(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	cl := &fakeClaude{}
	o := Options{Home: home, Skill: skill(), Claude: cl}
	first := run(t, o)
	if cl.adds != 1 {
		t.Errorf("claude mcp add ran %d times", cl.adds)
	}
	want := []string{
		".claude/skills/go-anything/SKILL.md", ".claude/skills/go-anything/languages/python.md",
		".codex/AGENTS.md", ".codex/config.toml", ".config/opencode/AGENTS.md", ".config/opencode/opencode.json",
		".cursor/mcp.json", ".cursor/rules/go-anything.mdc", ".gemini/GEMINI.md", ".gemini/settings.json",
	}
	got := tree(t, home)
	if strings.Join(names(got), ",") != strings.Join(want, ",") {
		t.Fatalf("files = %v\nwant %v", names(got), want)
	}
	if n := ops(first)["create"]; n != 10 {
		t.Errorf("first run created %d files, want 10: %+v", n, first.Actions)
	}

	second := run(t, o)
	for _, a := range second.Actions {
		if a.Op != "unchanged" {
			t.Errorf("second run: %+v", a)
		}
	}
	if cl.adds != 1 {
		t.Errorf("second run added the MCP server again")
	}
	again := tree(t, home)
	for k, v := range got {
		if again[k] != v {
			t.Errorf("%s changed on the second run", k)
		}
	}
}

func TestEntriesHaveTheDocumentedShape(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	run(t, Options{Home: home, Skill: skill()})
	files := tree(t, home)

	var cursor map[string]map[string]any
	if err := json.Unmarshal([]byte(files[".cursor/mcp.json"]), &cursor); err != nil {
		t.Fatal(err)
	}
	if e := cursor["mcpServers"]["go-anything"].(map[string]any); e["command"] != "go-anything" || e["args"].([]any)[0] != "mcp" {
		t.Errorf("cursor entry = %v", e)
	}
	var open map[string]map[string]any
	if err := json.Unmarshal([]byte(files[".config/opencode/opencode.json"]), &open); err != nil {
		t.Fatal(err)
	}
	oc := open["mcp"]["go-anything"].(map[string]any)
	cmd := oc["command"].([]any)
	if oc["type"] != "local" || len(cmd) != 2 || cmd[0] != "go-anything" || cmd[1] != "mcp" {
		t.Errorf("opencode entry = %v", oc)
	}
	toml := files[".codex/config.toml"]
	for _, want := range []string{"# go-anything:begin", "[mcp_servers.go-anything]", `command = "go-anything"`, `args = ["mcp"]`, "# go-anything:end"} {
		if !strings.Contains(toml, want) {
			t.Errorf("config.toml lacks %q:\n%s", want, toml)
		}
	}
	if md := files[".gemini/GEMINI.md"]; !strings.Contains(md, "<!-- go-anything:begin -->") || !strings.Contains(md, "<!-- go-anything:end -->") {
		t.Errorf("GEMINI.md:\n%s", md)
	}
	if mdc := files[".cursor/rules/go-anything.mdc"]; !strings.HasPrefix(mdc, "---\n") || !strings.Contains(mdc, "go-anything") {
		t.Errorf("rule file:\n%s", mdc)
	}
}

func TestRemoveKeepsTheUsersKeysAndText(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	write := func(rel, text string) {
		t.Helper()
		p := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".cursor/mcp.json", `{"theme": "dark", "retries": 3, "mcpServers": {"other": {"command": "x"}}}`)
	write(".gemini/settings.json", `{"mcpServers": {"other": {"command": "y"}}, "model": "m"}`)
	write(".config/opencode/opencode.json", `{"theme":"night"}`)
	write(".codex/config.toml", "model = \"gpt\"\n\n[mcp_servers.other]\ncommand = \"z\"\n")
	write(".codex/AGENTS.md", "# My rules\n\nBe kind.\n")
	write(".gemini/GEMINI.md", "Gemini notes\n")
	write(".config/opencode/AGENTS.md", "OpenCode notes\n")
	before := tree(t, home)

	run(t, Options{Home: home, Skill: skill()})
	mid := tree(t, home)
	var cur map[string]any
	if err := json.Unmarshal([]byte(mid[".cursor/mcp.json"]), &cur); err != nil || cur["theme"] != "dark" || cur["retries"] != float64(3) {
		t.Fatalf("install lost user keys: %v %v", cur, err)
	}
	if !strings.Contains(mid[".codex/config.toml"], "model = \"gpt\"") || !strings.Contains(mid[".codex/AGENTS.md"], "Be kind.") {
		t.Fatal("install lost user text")
	}

	run(t, Options{Home: home, Skill: skill(), Remove: true})
	after := tree(t, home)
	for _, rel := range []string{".codex/AGENTS.md", ".gemini/GEMINI.md", ".config/opencode/AGENTS.md", ".codex/config.toml"} {
		if after[rel] != before[rel] {
			t.Errorf("%s after remove:\n%q\nwant\n%q", rel, after[rel], before[rel])
		}
	}
	var c, g, o map[string]any
	if err := json.Unmarshal([]byte(after[".cursor/mcp.json"]), &c); err != nil {
		t.Fatal(err)
	}
	servers := c["mcpServers"].(map[string]any)
	if _, has := servers["go-anything"]; has || servers["other"] == nil || c["theme"] != "dark" {
		t.Errorf("cursor after remove: %v", c)
	}
	if err := json.Unmarshal([]byte(after[".gemini/settings.json"]), &g); err != nil || g["model"] != "m" || g["mcpServers"].(map[string]any)["other"] == nil {
		t.Errorf("gemini after remove: %v %v", g, err)
	}
	if err := json.Unmarshal([]byte(after[".config/opencode/opencode.json"]), &o); err != nil || o["theme"] != "night" || o["mcp"] != nil {
		t.Errorf("opencode after remove: %v %v", o, err)
	}
	for k := range after {
		if strings.Contains(k, "go-anything") || strings.HasPrefix(k, ".claude/") {
			t.Errorf("%s was left behind", k)
		}
	}
	// A second remove has nothing to do.
	for _, a := range run(t, Options{Home: home, Skill: skill(), Remove: true}).Actions {
		if a.Op != "unchanged" && a.Op != "print" {
			t.Errorf("second remove: %+v", a)
		}
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	cl := &fakeClaude{}
	res := run(t, Options{Home: home, Skill: skill(), Claude: cl, DryRun: true})
	if got := tree(t, home); len(got) != 0 {
		t.Errorf("dry run wrote %v", names(got))
	}
	if cl.adds != 0 || !res.DryRun || ops(res)["create"] == 0 || ops(res)["run"] != 1 {
		t.Errorf("dry run result: adds %d %+v", cl.adds, res)
	}
	// With files present, a dry run does not edit them either.
	run(t, Options{Home: home, Skill: skill()})
	before := tree(t, home)
	run(t, Options{Home: home, Skill: skill(), Remove: true, DryRun: true})
	if after := tree(t, home); strings.Join(names(after), ",") != strings.Join(names(before), ",") {
		t.Errorf("dry-run remove changed the files")
	}
}

func TestClaudeNotOnPathPrintsTheCommand(t *testing.T) {
	t.Parallel()
	res := run(t, Options{Home: t.TempDir(), Skill: skill(), Agents: []Agent{Claude}})
	var printed string
	for _, a := range res.Actions {
		if a.Op == "print" {
			printed = a.Detail
		}
	}
	if !strings.Contains(printed, "claude mcp add --scope user go-anything -- go-anything mcp") {
		t.Errorf("print = %q", printed)
	}
	res = run(t, Options{Home: t.TempDir(), Skill: skill(), Agents: []Agent{Claude}, Remove: true})
	if !strings.Contains(res.Actions[len(res.Actions)-1].Detail, "claude mcp remove") {
		t.Errorf("remove print = %+v", res.Actions)
	}
}

func TestClaudeCLIIsDriven(t *testing.T) {
	t.Parallel()
	cl := &fakeClaude{has: true}
	run(t, Options{Home: t.TempDir(), Skill: skill(), Agents: []Agent{Claude}, Claude: cl})
	if cl.adds != 0 {
		t.Error("added a server that is registered")
	}
	run(t, Options{Home: t.TempDir(), Skill: skill(), Agents: []Agent{Claude}, Claude: cl, Remove: true})
	if cl.rmoves != 1 || cl.has {
		t.Errorf("remove ran %d times", cl.rmoves)
	}
	bad := &fakeClaude{err: errors.New("boom")}
	if _, err := Run(context.Background(), Options{Home: t.TempDir(), Agents: []Agent{Claude}, Claude: bad}); err == nil {
		t.Error("a failing claude was ignored")
	}
}

func TestAgentFilter(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	run(t, Options{Home: home, Skill: skill(), Agents: []Agent{Codex, Gemini}})
	got := names(tree(t, home))
	want := ".codex/AGENTS.md,.codex/config.toml,.gemini/GEMINI.md,.gemini/settings.json"
	if strings.Join(got, ",") != want {
		t.Errorf("files = %v", got)
	}
}

func TestRefusals(t *testing.T) {
	t.Parallel()
	if _, err := Run(context.Background(), Options{Home: "relative/home"}); err == nil {
		t.Error("a relative home was accepted")
	}
	if _, err := Run(context.Background(), Options{}); err == nil {
		t.Error("an empty home was accepted")
	}
	home := t.TempDir()
	p := filepath.Join(home, ".cursor", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	const withComment = "// my notes\n{\"mcpServers\": {}}\n"
	if err := os.WriteFile(p, []byte(withComment), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Run(context.Background(), Options{Home: home, Agents: []Agent{Cursor}})
	if !errors.Is(err, ErrBadConfig) {
		t.Fatalf("err = %v, want ErrBadConfig", err)
	}
	if data, _ := os.ReadFile(p); string(data) != withComment {
		t.Error("a file that is not plain JSON was overwritten")
	}
	if err := os.WriteFile(p, []byte(`{"mcpServers": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), Options{Home: home, Agents: []Agent{Cursor}}); !errors.Is(err, ErrBadConfig) {
		t.Errorf("a non-object mcpServers: %v", err)
	}
}

func TestBlockHelpers(t *testing.T) {
	t.Parallel()
	begin, end := "<!-- b -->", "<!-- e -->"
	block := begin + "\nnew\n" + end
	tests := []struct{ name, in, put, strip string }{
		{"empty", "", block + "\n", ""},
		{"text", "hello\n", "hello\n\n" + block + "\n", "hello\n"},
		{"replace", "a\n\n" + begin + "\nold\n" + end + "\n\nz\n", "a\n\n" + block + "\n\nz\n", "a\n\nz\n"},
		{"only block", begin + "\nold\n" + end + "\n", block + "\n", ""},
	}
	for _, tc := range tests {
		if got := putBlock(tc.in, block, begin, end); got != tc.put {
			t.Errorf("%s: put = %q, want %q", tc.name, got, tc.put)
		}
		if got := stripBlock(tc.in, begin, end); got != tc.strip {
			t.Errorf("%s: strip = %q, want %q", tc.name, got, tc.strip)
		}
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	for _, st := range Status(home) {
		if st.Configured {
			t.Errorf("%s is configured in an empty home", st.Agent)
		}
	}
	run(t, Options{Home: home, Skill: skill()})
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers":{"go-anything":{}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, st := range Status(home) {
		if !st.Configured {
			t.Errorf("%s is not configured: %+v", st.Agent, st)
		}
	}
	run(t, Options{Home: home, Skill: skill(), Remove: true})
	for _, st := range Status(home) {
		if st.Agent != Claude && st.Configured {
			t.Errorf("%s still configured after remove", st.Agent)
		}
	}
}
