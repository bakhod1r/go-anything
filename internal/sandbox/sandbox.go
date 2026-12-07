package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/bakhod1r/go-anything/internal/process"
)

// Mode is the value of --sandbox.
type Mode string

// The sandbox modes.
const (
	Auto   Mode = "auto"   // sandbox when a backend exists, otherwise warn and use rlimits
	Strict Mode = "strict" // refuse to run unsandboxed
	Off    Mode = "off"    // no sandbox, no limits
)

// ErrUnavailable is returned in strict mode when no isolating backend exists.
var ErrUnavailable = errors.New("no sandbox available")

// ParseMode parses a --sandbox value. The empty string means auto.
func ParseMode(s string) (Mode, error) {
	switch Mode(s) {
	case "", Auto:
		return Auto, nil
	case Strict, Off:
		return Mode(s), nil
	}
	return "", fmt.Errorf("--sandbox must be auto, strict or off, not %q", s)
}

// Policy says what the original code may do.
type Policy struct {
	Network    bool          // allow network access
	Writable   []string      // directories the child may write to; everything else is read-only
	EnvAllow   []string      // environment names to pass; a trailing * is a prefix; nil passes all
	CPUSeconds int           // CPU time limit per process; zero means none
	MemoryMB   int           // address space limit where the OS supports it; zero means none
	Timeout    time.Duration // wall-clock cap that tightens a command's own timeout; zero means none
	MaxOutput  int64         // bytes of stdout and of stderr kept per command; zero means no cap
}

// DefaultPolicy returns the policy used by --sandbox auto and strict: no
// network, writes only to the temporary directory, 10 minutes of CPU, 16 MiB
// of output per stream for one-shot commands.
func DefaultPolicy() Policy {
	return Policy{Writable: []string{os.TempDir()}, CPUSeconds: 600, MaxOutput: 16 << 20}
}

// Status says what Resolve decided. Callers print Notice and log it.
type Status struct {
	Mode      Mode
	Backend   string // "sandbox-exec", "bwrap", "unshare", "rlimit" or "none"
	Sandboxed bool   // true when filesystem and network isolation are in force
	Notice    string // one line for the user and the audit log
}

// Resolve picks a backend for mode and returns the wrapper to give to
// process.WithWrapper. The wrapper is nil when mode is off.
func Resolve(mode Mode, p Policy) (process.Wrapper, Status, error) {
	return resolve(mode, p, detect())
}

func resolve(mode Mode, p Policy, b backend) (process.Wrapper, Status, error) {
	if mode == Off {
		return nil, Status{Mode: Off, Backend: "none", Notice: "sandbox: off, the original code runs with full access to files and network"}, nil
	}
	st := Status{Mode: mode, Backend: b.name, Sandboxed: b.isolates}
	switch {
	case b.isolates:
		st.Notice = fmt.Sprintf("sandbox: %s, network %s, writes limited to %s", b.name, onOff(p.Network), strings.Join(p.Writable, ", "))
	case mode == Strict:
		return nil, st, fmt.Errorf("%w: --sandbox strict needs sandbox-exec (macOS) or bwrap (Linux); use --sandbox auto to run with limits only", ErrUnavailable)
	default:
		st.Notice = fmt.Sprintf("sandbox: NOT SANDBOXED, no isolating backend found (%s); the original code can reach files and network, only resource limits apply", b.name)
	}
	return func(s process.Spec) (process.Spec, error) { return wrap(s, p, b) }, st, nil
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// backend is one way to run a command. build rewrites argv; it is nil for
// the rlimit-only fallback.
type backend struct {
	name     string
	isolates bool
	build    func(p Policy, argv []string, cwd string) ([]string, error)
}

// wrap applies the policy to s.
func wrap(s process.Spec, p Policy, b backend) (process.Spec, error) {
	argv := append([]string{s.Name}, s.Args...)
	argv = limitArgv(p, argv)
	if b.build != nil {
		out, err := b.build(p, argv, s.Dir)
		if err != nil {
			return s, err
		}
		argv = out
	}
	s.Name, s.Args = argv[0], argv[1:]
	s.Env = filterEnv(s.Env, p.EnvAllow)
	if p.Timeout > 0 && (s.Timeout <= 0 || s.Timeout > p.Timeout) {
		s.Timeout = p.Timeout
	}
	if p.MaxOutput > 0 {
		s.MaxOutput = p.MaxOutput
	}
	return s, nil
}

// limitArgv prefixes argv with a shell that sets rlimits and execs the command.
func limitArgv(p Policy, argv []string) []string {
	if runtime.GOOS == "windows" {
		return argv
	}
	var lim []string
	if p.CPUSeconds > 0 {
		lim = append(lim, fmt.Sprintf("ulimit -t %d", p.CPUSeconds))
	}
	if p.MemoryMB > 0 && memoryLimitWorks {
		lim = append(lim, fmt.Sprintf("ulimit -v %d", p.MemoryMB*1024))
	}
	if len(lim) == 0 {
		return argv
	}
	script := strings.Join(lim, " && ") + ` && exec "$@"`
	return append([]string{"/bin/sh", "-c", script, "sh"}, argv...)
}

// filterEnv keeps the entries of env named by allow. A nil allow keeps all;
// a nil env means the parent environment.
func filterEnv(env, allow []string) []string {
	if allow == nil {
		return env
	}
	if env == nil {
		env = os.Environ()
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		for _, a := range allow {
			if a == name || (strings.HasSuffix(a, "*") && strings.HasPrefix(name, strings.TrimSuffix(a, "*"))) {
				out = append(out, kv)
				break
			}
		}
	}
	return out
}

// realPaths cleans dirs and resolves symlinks, so a profile names the paths
// the kernel sees (macOS /tmp and /var are links). Missing dirs are kept.
func realPaths(dirs []string) []string {
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if abs, err := filepath.Abs(d); err == nil {
			d = abs
		}
		if r, err := filepath.EvalSymlinks(d); err == nil {
			d = r
		}
		out = append(out, d)
	}
	return out
}
