package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/brand"
	"github.com/bakhod1r/go-anything/internal/mcp"
	"github.com/bakhod1r/go-anything/internal/setup"
	"github.com/bakhod1r/go-anything/skills"
)

type setupFlags struct {
	remove, dryRun bool
	agent          string
}

func bindSetup(fs *flag.FlagSet) any {
	f := &setupFlags{}
	fs.BoolVar(&f.remove, "remove", false, "take the skill and MCP entries out again")
	fs.BoolVar(&f.dryRun, "dry-run", false, "print what would change and write nothing")
	fs.StringVar(&f.agent, "agent", "", "comma-separated agents: claude,codex,cursor,gemini,opencode (default all)")
	return f
}

func runSetup(ctx context.Context, c *call) error {
	if len(c.args) != 0 {
		return usagef("usage: setup [--remove] [--dry-run] [--agent claude,codex,cursor,gemini,opencode]")
	}
	f := c.opts.(*setupFlags)
	home := c.env.Home
	if home == "" {
		return fmt.Errorf("cannot tell the home directory: set HOME or use a test Env with Home: %w", ErrEnvMissing)
	}
	var agents []setup.Agent
	if f.agent != "" {
		valid := map[string]bool{}
		for _, a := range setup.Agents() {
			valid[string(a)] = true
		}
		for _, name := range strings.Split(f.agent, ",") {
			name = strings.TrimSpace(name)
			if !valid[name] {
				return usagef("unknown agent %q (claude, codex, cursor, gemini, opencode)", name)
			}
			agents = append(agents, setup.Agent(name))
		}
	}
	skill, err := fs.Sub(skills.FS, "go-anything")
	if err != nil {
		return fmt.Errorf("embedded skill: %w", err)
	}
	o := setup.Options{Home: home, Agents: agents, Remove: f.remove, DryRun: f.dryRun, Skill: skill}
	if c.env.Doctor.LookPath != nil {
		if path, lerr := c.env.Doctor.LookPath("claude"); lerr == nil {
			o.Claude = setup.ExecClaude{Path: path, Home: home, Environ: c.env.environ()}
		}
	}
	res, err := setup.Run(ctx, o)
	if res != nil {
		if c.g.JSON {
			if werr := writeJSON(c.stdout, res); werr != nil {
				return werr
			}
		} else {
			for _, a := range res.Actions {
				line := fmt.Sprintf("%-8s %-9s %s", a.Agent, a.Op, a.Path)
				if a.Detail != "" {
					line += "  (" + a.Detail + ")"
				}
				_, _ = fmt.Fprintln(c.stdout, strings.TrimRight(line, " "))
			}
			if res.DryRun {
				_, _ = fmt.Fprintln(c.stdout, "dry run: nothing was written")
			}
		}
	}
	return err
}

type mcpFlags struct{ write bool }

func bindMCP(fs *flag.FlagSet) any {
	f := &mcpFlags{}
	fs.BoolVar(&f.write, "write", false, "allow tools that write files or run commands (the server is read-only without it)")
	return f
}

func runMCP(ctx context.Context, c *call) error {
	if len(c.args) != 0 {
		return usagef("usage: mcp [--write]")
	}
	srv := &mcp.Server{
		Name: brand.Command, Version: brand.Version, Tools: mcpTools(),
		AllowWrite: c.opts.(*mcpFlags).write, Log: c.log,
	}
	srv.Handler = func(ctx context.Context, tool string, args json.RawMessage) (string, bool, error) {
		return callTool(ctx, c.env, tool, args)
	}
	c.log.Info("mcp server ready", "write", srv.AllowWrite)
	if err := srv.Serve(ctx, c.stdin, c.stdout); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// toolSkip lists commands that are not tools: setup edits the user's agent
// config, mcp is this server, and help only repeats the tool list.
var toolSkip = map[string]bool{"help": true, "setup": true, "mcp": true, "app": true}

// toolReadOnly lists the tools that never write and never run the user's commands.
var toolReadOnly = map[string]bool{"version": true, "doctor": true, "log": true, "analyze": true, "map": true, "rules": true, "selftest": true}

// toolUsage is the argument shape of each tool, shown in its description.
var toolUsage = map[string]string{
	"version": "no arguments", "doctor": "no arguments", "log": "args: [repo]", "analyze": "args: [repo]",
	"bridge": "args: [repo, unit]; flags: end-state", "refresh": "args: [unit-dir]", "build": "args: [unit-dir]",
	"map": "args: [repo]", "record": "args: [unit-dir]; flags: inputs, messages, pin-clock, max-cases; workload with from-tests",
	"diff": "args: [unit-dir]; flags: redact, jobs", "gate": "args: [unit-dir]", "selftest": "no arguments; flags: lang",
	"rules": "args: [repo] (lists the rules)", "enable": "args: [unit-dir]", "disable": "args: [unit-dir]",
	"bench": "args: [unit-dir]; flags: passes", "report": "args: [unit-dir]",
	"profile": "args: [repo]; workload: the command to profile", "go": "args: [repo]; flags: unit, rounds, no-enable; workload: the command to profile",
	"fuzz":        "args: [unit-dir]; flags: rounds, seed, save",
	"obligations": "args: [repo]; flags: evidence, check (attest and waive are not available over MCP)",
}

// toolFlags is the allowlist of flags each tool takes over MCP. A tool not
// listed takes none (read-only tools also take lang). Anything outside the
// list is refused, so a new CLI flag is closed to MCP until it is added here.
var toolFlags = map[string][]string{
	"bridge":      {"end-state"},
	"record":      {"inputs", "messages", "pin-clock", "max-cases", "from-tests"},
	"diff":        {"redact", "jobs"},
	"bench":       {"passes"},
	"go":          {"unit", "rounds", "no-enable"},
	"fuzz":        {"rounds", "seed", "save"},
	"selftest":    {"lang"},
	"obligations": {"evidence", "check"},
}

// toolFlagDenied names flags that loosen a verdict or run a command the user
// did not write (build runs a compile command). They get a specific message;
// the allowlist above already refuses them. The user passes them on the command line.
var toolFlagDenied = map[string]bool{
	"build": true,
	"force": true, "accept-known-diffs": true, "accept-dropped": true, "accept-smaller-tests": true, "accept-slower": true,
	"allow-large-tolerance": true, "float-tolerance": true, "ignore-key-order": true, "allow-dropped": true,
	"agent": true, "o": true, "add": true, "reason": true, "exclude": true, "accept-size": true,
}

var flagName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

const toolSchema = `{"type":"object","properties":{` +
	`"args":{"type":"array","items":{"type":"string"},"description":"positional arguments, in order"},` +
	`"flags":{"type":"object","description":"flags by name without dashes, such as {\"max-cases\": 50, \"pin-clock\": true}"},` +
	`"workload":{"type":"array","items":{"type":"string"},"description":"the command that follows -- (profile, go, record with from-tests)"}}}`

// mcpTools lists one tool per built command.
func mcpTools() []mcp.Tool {
	var out []mcp.Tool
	for _, cmd := range commands() {
		if cmd.phase > 0 || toolSkip[cmd.name] {
			continue
		}
		ro := toolReadOnly[cmd.name]
		desc := cmd.summary + " (" + toolUsage[cmd.name] + ")."
		if !ro {
			desc += " Writes files or runs commands: needs the server started with --write."
		}
		out = append(out, mcp.Tool{
			Name: strings.ReplaceAll(cmd.name, "-", "_"), Description: desc, InputSchema: json.RawMessage(toolSchema),
			Annotations: mcp.Annotations{ReadOnlyHint: ro}, ReadOnly: ro,
		})
	}
	return out
}

type toolInput struct {
	Args     []string       `json:"args"`
	Flags    map[string]any `json:"flags"`
	Workload []string       `json:"workload"`
}

// callTool runs one command in process, always with --json, and returns its
// output. The command's stdout goes to a buffer, never to the server's output.
func callTool(ctx context.Context, env Env, tool string, raw json.RawMessage) (string, bool, error) {
	name := strings.ReplaceAll(tool, "_", "-")
	var in toolInput
	if len(bytes.TrimSpace(raw)) > 0 && string(bytes.TrimSpace(raw)) != "null" {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			return "bad arguments: " + err.Error(), true, nil
		}
	}
	argv, err := toolArgv(name, in)
	if err != nil {
		return err.Error(), true, nil
	}
	var out, errb bytes.Buffer
	runErr := dispatch(ctx, env, argv, bytes.NewReader(nil), &out, &errb)
	text := strings.TrimRight(out.String(), "\n")
	if runErr != nil && !errors.Is(runErr, ErrVerdict) {
		if text != "" {
			text += "\n"
		}
		text += "error: " + runErr.Error()
	}
	return text, runErr != nil, nil
}

// toolArgv builds the command line for a tool call, or says why it is refused.
func toolArgv(name string, in toolInput) ([]string, error) {
	argv := []string{"--json", name}
	keys := make([]string, 0, len(in.Flags))
	for k := range in.Flags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch {
		case !flagName.MatchString(k):
			return nil, fmt.Errorf("bad flag name %q", k)
		case toolFlagDenied[k]:
			return nil, fmt.Errorf("the flag --%s is not available over MCP: it loosens a verdict or runs a command the user did not write; ask the user to run it", k)
		case toolReadOnly[name] && k != "lang":
			return nil, fmt.Errorf("the read-only tool %s takes no flags except lang", name)
		case !slices.Contains(toolFlags[name], k) && !toolReadOnly[name]:
			return nil, fmt.Errorf("the tool %s does not take the flag --%s over MCP", name, k)
		}
		switch v := in.Flags[k].(type) {
		case bool:
			argv = append(argv, fmt.Sprintf("--%s=%t", k, v))
		case string:
			argv = append(argv, "--"+k+"="+v)
		case json.Number, float64:
			argv = append(argv, fmt.Sprintf("--%s=%v", k, v))
		default:
			return nil, fmt.Errorf("flag %q must be a boolean, number or string", k)
		}
	}
	for _, a := range in.Args {
		if name == "obligations" && (a == "attest" || a == "waive") {
			return nil, fmt.Errorf("obligations %s is not available over MCP: it records a decision a person must make; ask the user to run it", a)
		}
		if strings.HasPrefix(a, "-") {
			return nil, fmt.Errorf("argument %q starts with a dash: pass flags in flags, not in args", a)
		}
	}
	argv = append(argv, in.Args...)
	if len(in.Workload) > 0 {
		argv = append(argv, "--")
		argv = append(argv, in.Workload...)
	}
	return argv, nil
}
