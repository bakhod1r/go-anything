package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/bakhod1r/go-anything/internal/brand"
	"github.com/bakhod1r/go-anything/internal/doctor"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/registry"
)

// Env carries everything a command reads from its surroundings, so tests can
// replace it.
type Env struct {
	Getenv   func(string) string
	Environ  func() []string
	Now      func() time.Time
	Doctor   doctor.Env
	Registry *lang.Registry
	// Home is the home directory setup writes under. Empty means setup refuses
	// to run, so a test that forgets to set it never reaches the real one.
	Home string
}

// registry returns the language registry, defaulting to the built-in one.
func (e Env) registry() *lang.Registry {
	if e.Registry != nil {
		return e.Registry
	}
	return registry.Default()
}

// environ returns the process environment as KEY=VALUE entries.
func (e Env) environ() []string {
	if e.Environ != nil {
		return e.Environ()
	}
	return os.Environ()
}

// now returns the current time.
func (e Env) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// DefaultEnv returns the real process environment.
func DefaultEnv() Env {
	d := doctor.DefaultEnv()
	d.Home = homeDir(os.Getenv)
	return Env{Getenv: os.Getenv, Environ: os.Environ, Now: time.Now, Doctor: d, Registry: registry.Default(), Home: d.Home}
}

// globals are the flags every command accepts.
type globals struct {
	JSON    bool
	Quiet   bool
	Verbose bool
	LogJSON bool
	Lang    string
}

func (g *globals) register(fs *flag.FlagSet) {
	fs.BoolVar(&g.JSON, "json", g.JSON, "print machine-readable JSON")
	fs.BoolVar(&g.Quiet, "q", g.Quiet, "print less")
	fs.BoolVar(&g.Verbose, "verbose", g.Verbose, "log debug detail to stderr")
	fs.BoolVar(&g.LogJSON, "log-json", g.LogJSON, "log as JSON lines on stderr")
	fs.StringVar(&g.Lang, "lang", g.Lang, "source language: js|py|php|rb|java|kt|cs|c|cpp|rs")
}

// call is what a command handler receives.
type call struct {
	args   []string // arguments after the command name and its flags
	rest   []string // the command after a bare "--", for profile, go and record --from-tests
	opts   any      // the command's own flags, as returned by command.bind
	g      *globals
	env    Env
	log    *slog.Logger
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

// command is one entry of the command table.
type command struct {
	name    string
	summary string
	phase   int                        // phase that builds it; 0 means built
	bind    func(fs *flag.FlagSet) any // registers the command's own flags and returns where they land
	run     func(ctx context.Context, c *call) error
}

// Run executes the command line and returns the process exit code.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return RunEnv(ctx, DefaultEnv(), args, stdin, stdout, stderr)
}

// RunEnv is Run with an explicit environment.
func RunEnv(ctx context.Context, env Env, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	err := dispatch(ctx, env, args, stdin, stdout, stderr)
	if err != nil && !errors.Is(err, flag.ErrHelp) && !errors.Is(err, ErrVerdict) {
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", brand.Command, err)
	}
	if errors.Is(err, flag.ErrHelp) {
		return ExitOK
	}
	return exitCode(err)
}

func dispatch(ctx context.Context, env Env, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	var g globals
	lead := newFlagSet("go-anything", stderr)
	g.register(lead)
	if err := lead.Parse(args); err != nil {
		return parseErr(err)
	}
	rest := lead.Args()
	if len(rest) == 0 {
		return writeHelp(stdout, commands())
	}
	name, cmdArgs := rest[0], rest[1:]
	cmd, ok := find(commands(), name)
	if !ok {
		return usagef("unknown command %q (run `%s help`)", name, brand.Command)
	}
	if cmd.phase > 0 {
		return &NotBuiltError{Cmd: cmd.name, Phase: cmd.phase}
	}
	fs := newFlagSet(cmd.name, stderr)
	g.register(fs)
	var opts any
	if cmd.bind != nil {
		opts = cmd.bind(fs)
	}
	var after []string
	cmdArgs, after = splitDashes(cmdArgs)
	positional, err := parseInterleaved(fs, cmdArgs)
	if err != nil {
		return parseErr(err)
	}
	return cmd.run(ctx, &call{
		args: positional, rest: after, opts: opts, g: &g, env: env, log: newLogger(stderr, g),
		stdin: stdin, stdout: stdout, stderr: stderr,
	})
}

// splitDashes splits args at the first bare "--". What follows is a command to
// run, so it is never parsed as flags.
func splitDashes(args []string) (before, after []string) {
	for i, a := range args {
		if a == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}

// parseInterleaved parses flags that appear before, between or after the
// positional arguments, and returns the positional ones in order.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

func newFlagSet(name string, out io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(out)
	return fs
}

func parseErr(err error) error {
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	return fmt.Errorf("%w: %w", err, ErrUsage)
}

func newLogger(w io.Writer, g globals) *slog.Logger {
	level := slog.LevelWarn
	switch {
	case g.Verbose:
		level = slog.LevelDebug
	case g.Quiet:
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	if g.LogJSON {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

func find(cmds []command, name string) (command, bool) {
	for _, c := range cmds {
		if c.name == name {
			return c, true
		}
	}
	return command{}, false
}

func writeHelp(w io.Writer, cmds []command) error {
	var b strings.Builder
	b.WriteString("go-anything: port code to Go piece by piece, checked against what the original did.\n\n")
	b.WriteString("Usage: go-anything [flags] <command> [args]\n\nCommands:\n")
	for _, c := range cmds {
		suffix := ""
		if c.phase > 0 {
			suffix = fmt.Sprintf(" (coming: phase %d)", c.phase)
		}
		fmt.Fprintf(&b, "  %-11s %s%s\n", c.name, c.summary, suffix)
	}
	b.WriteString("\nFlags (any command):\n  --json        print machine-readable JSON\n  --lang <id>   js|py|php|rb|java|kt|cs|c|cpp|rs\n  -q            print less\n  --verbose     log debug detail to stderr\n  --log-json    log as JSON lines on stderr\n")
	b.WriteString("\nExit codes: 0 ok, 1 verdict failed, 2 usage error or not built yet, 3 environment missing.\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// homeDir returns the user's home directory, or "" when it cannot be told.
func homeDir(getenv func(string) string) string {
	if h := getenv("HOME"); h != "" {
		return h
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return ""
}
