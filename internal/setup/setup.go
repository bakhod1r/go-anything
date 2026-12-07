package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/fsutil"
)

// Agent names a coding agent.
type Agent string

// The agents setup knows.
const (
	Claude   Agent = "claude"
	Codex    Agent = "codex"
	Cursor   Agent = "cursor"
	Gemini   Agent = "gemini"
	OpenCode Agent = "opencode"
)

// Agents lists every agent, in output order.
func Agents() []Agent { return []Agent{Claude, Codex, Cursor, Gemini, OpenCode} }

// ServerName is the name the MCP server is registered under.
const ServerName = "go-anything"

// ErrBadConfig reports a config file that is not what setup can edit safely.
var ErrBadConfig = errors.New("config file cannot be edited safely")

// Markers around every block setup adds to a shared text file.
const (
	markBegin = "go-anything:begin"
	markEnd   = "go-anything:end"
)

// ClaudeCLI is the part of the claude CLI that setup uses. The real one runs the
// program; tests use a fake.
type ClaudeCLI interface {
	// Has reports whether the MCP server is registered.
	Has(ctx context.Context) (bool, error)
	Add(ctx context.Context) error
	Remove(ctx context.Context) error
}

// Options configure Run.
type Options struct {
	Home   string    // the home directory to write under; required
	Agents []Agent   // empty means all
	Remove bool      // take the entries out instead of putting them in
	DryRun bool      // report what would change and write nothing
	Skill  fs.FS     // the skill tree: SKILL.md and languages/
	Claude ClaudeCLI // nil when the claude program is not on PATH
	// Command is the program the agents run, normally "go-anything".
	Command string
}

// Action is one change setup made or would make.
type Action struct {
	Agent  Agent  `json:"agent"`
	Op     string `json:"op"` // create, update, remove, unchanged, run, print
	Path   string `json:"path,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Result lists the actions in order.
type Result struct {
	DryRun  bool     `json:"dry_run"`
	Actions []Action `json:"actions"`
}

// Run installs or removes the entries for the chosen agents.
func Run(ctx context.Context, o Options) (*Result, error) {
	if o.Home == "" || !filepath.IsAbs(o.Home) {
		return nil, fmt.Errorf("setup: home %q must be an absolute path", o.Home)
	}
	if o.Command == "" {
		o.Command = "go-anything"
	}
	want := o.Agents
	if len(want) == 0 {
		want = Agents()
	}
	res := &Result{DryRun: o.DryRun}
	s := &setup{o: o, res: res}
	for _, a := range Agents() {
		if !contains(want, a) {
			continue
		}
		var err error
		switch a {
		case Claude:
			err = s.claude(ctx)
		case Codex:
			err = s.codex()
		case Cursor:
			err = s.cursor()
		case Gemini:
			err = s.gemini()
		case OpenCode:
			err = s.opencode()
		}
		if err != nil {
			return res, fmt.Errorf("setup %s: %w", a, err)
		}
	}
	return res, nil
}

func contains(as []Agent, a Agent) bool {
	for _, x := range as {
		if x == a {
			return true
		}
	}
	return false
}

type setup struct {
	o   Options
	res *Result
}

func (s *setup) path(parts ...string) string {
	return filepath.Join(append([]string{s.o.Home}, parts...)...)
}

func (s *setup) add(a Agent, op, p, detail string) {
	s.res.Actions = append(s.res.Actions, Action{Agent: a, Op: op, Path: p, Detail: detail})
}

// write puts data at p unless that is what is there already.
func (s *setup) write(a Agent, p string, data []byte) error {
	old, err := os.ReadFile(p)
	switch {
	case err == nil && bytes.Equal(old, data):
		s.add(a, "unchanged", p, "")
		return nil
	case err == nil:
		s.add(a, "update", p, "")
	case errors.Is(err, fs.ErrNotExist):
		s.add(a, "create", p, "")
	default:
		return err
	}
	if s.o.DryRun {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(p, data, 0o644)
}

// removeFile deletes a file setup owns outright.
func (s *setup) removeFile(a Agent, p string) error {
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		s.add(a, "unchanged", p, "")
		return nil
	}
	s.add(a, "remove", p, "")
	if s.o.DryRun {
		return nil
	}
	return os.Remove(p)
}

// block edits the marked block of a shared text file. comment turns a marker
// into a comment line of the file's syntax.
func (s *setup) block(a Agent, p, body string, comment func(string) string) error {
	old, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	existed := err == nil
	begin, end := comment(markBegin), comment(markEnd)
	var next string
	if s.o.Remove {
		next = stripBlock(string(old), begin, end)
	} else {
		next = putBlock(string(old), begin+"\n"+strings.TrimRight(body, "\n")+"\n"+end, begin, end)
	}
	switch {
	case !existed && s.o.Remove, existed && next == string(old):
		s.add(a, "unchanged", p, "")
		return nil
	case s.o.Remove && strings.TrimSpace(next) == "":
		s.add(a, "remove", p, "the file held only the go-anything block")
		if s.o.DryRun {
			return nil
		}
		return os.Remove(p)
	case !existed:
		s.add(a, "create", p, "")
	case s.o.Remove:
		s.add(a, "remove", p, "the go-anything block")
	default:
		s.add(a, "update", p, "")
	}
	if s.o.DryRun {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(p, []byte(next), 0o644)
}

// putBlock replaces the marked block in text, or appends it.
func putBlock(text, block, begin, end string) string {
	if i, j, ok := findBlock(text, begin, end); ok {
		return text[:i] + block + text[j:]
	}
	if strings.TrimSpace(text) == "" {
		return block + "\n"
	}
	return strings.TrimRight(text, "\n") + "\n\n" + block + "\n"
}

// stripBlock removes the marked block and the blank line before it.
func stripBlock(text, begin, end string) string {
	i, j, ok := findBlock(text, begin, end)
	if !ok {
		return text
	}
	head, tail := strings.TrimRight(text[:i], "\n"), strings.TrimLeft(text[j:], "\n")
	switch {
	case head == "":
		return tail
	case tail == "":
		return head + "\n"
	}
	return head + "\n\n" + tail
}

// findBlock returns the byte range of the block, markers included, without the
// newline after the end marker.
func findBlock(text, begin, end string) (int, int, bool) {
	i := strings.Index(text, begin)
	if i < 0 {
		return 0, 0, false
	}
	j := strings.Index(text[i:], end)
	if j < 0 {
		return 0, 0, false
	}
	return i, i + j + len(end), true
}

func mdComment(s string) string   { return "<!-- " + s + " -->" }
func hashComment(s string) string { return "# " + s }

// jsonEntry sets or removes one server entry in a JSON config. The rest of the
// file is kept, key for key; a file that is not plain JSON is refused.
func (s *setup) jsonEntry(a Agent, p, topKey string, entry any) error {
	raw, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	existed := err == nil
	doc := map[string]any{}
	if existed && len(bytes.TrimSpace(raw)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if derr := dec.Decode(&doc); derr != nil {
			return fmt.Errorf("%s is not plain JSON: %w: %w", p, ErrBadConfig, derr)
		}
	}
	section, _ := doc[topKey].(map[string]any)
	if doc[topKey] != nil && section == nil {
		return fmt.Errorf("%s: %q is not an object: %w", p, topKey, ErrBadConfig)
	}
	if s.o.Remove {
		if _, has := section[ServerName]; !has {
			s.add(a, "unchanged", p, "")
			return nil
		}
		delete(section, ServerName)
		if len(section) == 0 {
			delete(doc, topKey)
		}
		s.add(a, "remove", p, topKey+"."+ServerName)
	} else {
		want := roundTrip(entry)
		if reflect.DeepEqual(section[ServerName], want) {
			s.add(a, "unchanged", p, "")
			return nil
		}
		if section == nil {
			section = map[string]any{}
		}
		section[ServerName] = want
		doc[topKey] = section
		op := "update"
		if !existed {
			op = "create"
		}
		s.add(a, op, p, topKey+"."+ServerName)
	}
	if s.o.DryRun {
		return nil
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", p, err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	// Configs can hold tokens: new files are 0600, an existing file keeps its mode.
	return fsutil.WriteFileAtomic(p, append(data, '\n'), 0o600)
}

// roundTrip turns v into what json.Decode with UseNumber would give for it.
func roundTrip(v any) any {
	data, err := json.Marshal(v)
	if err != nil {
		return v
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return v
	}
	return out
}

func (s *setup) claude(ctx context.Context) error {
	dir := s.path(".claude", "skills", "go-anything")
	if s.o.Remove {
		if _, err := os.Stat(dir); err == nil {
			s.add(Claude, "remove", dir, "the skill")
			if !s.o.DryRun {
				if err := os.RemoveAll(dir); err != nil {
					return err
				}
			}
		} else {
			s.add(Claude, "unchanged", dir, "")
		}
	} else if s.o.Skill != nil {
		var files []string
		err := fs.WalkDir(s.o.Skill, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			return err
		}
		sort.Strings(files)
		for _, f := range files {
			data, err := fs.ReadFile(s.o.Skill, f)
			if err != nil {
				return err
			}
			if err := s.write(Claude, filepath.Join(dir, filepath.FromSlash(f)), data); err != nil {
				return err
			}
		}
	}
	cmd := fmt.Sprintf("claude mcp add --scope user %s -- %s mcp", ServerName, s.o.Command)
	if s.o.Remove {
		cmd = fmt.Sprintf("claude mcp remove --scope user %s", ServerName)
	}
	if s.o.Claude == nil {
		s.add(Claude, "print", "", "the claude program is not on PATH; run: "+cmd)
		return nil
	}
	has, err := s.o.Claude.Has(ctx)
	if err != nil {
		return err
	}
	switch {
	case has == !s.o.Remove:
		s.add(Claude, "unchanged", "", "mcp server "+ServerName)
	case s.o.DryRun:
		s.add(Claude, "run", "", cmd)
	case s.o.Remove:
		s.add(Claude, "run", "", cmd)
		return s.o.Claude.Remove(ctx)
	default:
		s.add(Claude, "run", "", cmd)
		return s.o.Claude.Add(ctx)
	}
	return nil
}

func (s *setup) codex() error {
	toml := "[mcp_servers." + ServerName + "]\ncommand = " + quoteTOML(s.o.Command) + "\nargs = [\"mcp\"]"
	if err := s.block(Codex, s.path(".codex", "config.toml"), toml, hashComment); err != nil {
		return err
	}
	return s.block(Codex, s.path(".codex", "AGENTS.md"), AgentRules, mdComment)
}

func (s *setup) cursor() error {
	entry := map[string]any{"command": s.o.Command, "args": []string{"mcp"}}
	if err := s.jsonEntry(Cursor, s.path(".cursor", "mcp.json"), "mcpServers", entry); err != nil {
		return err
	}
	rule := s.path(".cursor", "rules", "go-anything.mdc")
	if s.o.Remove {
		return s.removeFile(Cursor, rule)
	}
	front := "---\ndescription: Port hot code to Go with go-anything\nalwaysApply: false\n---\n\n"
	return s.write(Cursor, rule, []byte(front+AgentRules+"\n"))
}

func (s *setup) gemini() error {
	entry := map[string]any{"command": s.o.Command, "args": []string{"mcp"}}
	if err := s.jsonEntry(Gemini, s.path(".gemini", "settings.json"), "mcpServers", entry); err != nil {
		return err
	}
	return s.block(Gemini, s.path(".gemini", "GEMINI.md"), AgentRules, mdComment)
}

func (s *setup) opencode() error {
	entry := map[string]any{"type": "local", "command": []string{s.o.Command, "mcp"}}
	if err := s.jsonEntry(OpenCode, s.path(".config", "opencode", "opencode.json"), "mcp", entry); err != nil {
		return err
	}
	return s.block(OpenCode, s.path(".config", "opencode", "AGENTS.md"), AgentRules, mdComment)
}

func quoteTOML(s string) string {
	b, _ := json.Marshal(s) // a JSON string is a valid TOML basic string for plain program names
	return string(b)
}

// AgentStatus says whether one agent has the go-anything entries.
type AgentStatus struct {
	Agent      Agent  `json:"agent"`
	Configured bool   `json:"configured"`
	Detail     string `json:"detail"`
}

// Status reads the agents' config under home and says which have go-anything.
// It writes nothing. A missing file means not configured.
func Status(home string) []AgentStatus {
	has := func(parts ...string) bool {
		_, err := os.Stat(filepath.Join(append([]string{home}, parts...)...))
		return err == nil
	}
	hasText := func(needle string, parts ...string) bool {
		data, err := os.ReadFile(filepath.Join(append([]string{home}, parts...)...))
		return err == nil && strings.Contains(string(data), needle)
	}
	out := []AgentStatus{
		{Agent: Claude, Configured: has(".claude", "skills", "go-anything", "SKILL.md") && hasText(`"`+ServerName+`"`, ".claude.json"), Detail: "skill in ~/.claude/skills and the server in ~/.claude.json"},
		{Agent: Codex, Configured: hasText(markBegin, ".codex", "config.toml"), Detail: "[mcp_servers.go-anything] in ~/.codex/config.toml"},
		{Agent: Cursor, Configured: hasText(`"`+ServerName+`"`, ".cursor", "mcp.json"), Detail: "mcpServers in ~/.cursor/mcp.json"},
		{Agent: Gemini, Configured: hasText(`"`+ServerName+`"`, ".gemini", "settings.json"), Detail: "mcpServers in ~/.gemini/settings.json"},
		{Agent: OpenCode, Configured: hasText(`"`+ServerName+`"`, ".config", "opencode", "opencode.json"), Detail: "mcp in ~/.config/opencode/opencode.json"},
	}
	return out
}

// AgentRules is the short text added to each agent's instructions file.
const AgentRules = `## go-anything

go-anything ports slow or critical code to Go one unit at a time, and checks each port against what the original really did.
Use it when the user asks to speed up a hot path, or to port code to Go.

- Start with ` + "`go-anything go -- <the slow command>`" + `, or follow the go-anything skill step by step.
- Read ` + "`go-anything help`" + ` and the skill's languages/ notes before writing a port.
- Done means ` + "`go-anything gate <unit-dir>`" + ` passes. Never edit a recording to make a port pass, and never loosen a verdict without quoting the loosening line to the user.
- Enabling a port edits the original. Do it only when the user says yes.`
