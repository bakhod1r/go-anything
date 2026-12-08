package script

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/process"
	"github.com/bakhod1r/go-anything/internal/value"
	"github.com/bakhod1r/go-anything/internal/worker"
)

// ScratchDir is the directory inside a unit directory that holds the driver
// copy and run files.
const ScratchDir = ".go-anything"

// Config describes one scripting language.
type Config struct {
	ID          lang.ID
	Interpreter string   // program name looked up on PATH
	Flags       []string // flags before the driver path
	DriverFile  string   // file name of the driver copy
	Driver      []byte   // the driver source
	Exts        []string // unit file extensions, with dot
	Env         []string // extra KEY=VALUE entries for every run
	// EnvFunc adds entries that depend on the machine (the Kotlin runtime jar, for example). It gets the
	// environment and PATH lookup of the run; entries it returns are added after Env.
	EnvFunc func(environ []string, lookPath func(string) (string, error)) []string
	// Companions are extra files written next to the driver (a project file the
	// driver needs, for example), by file name.
	Companions map[string][]byte
	// AfterDriver are arguments placed between the driver path and its own
	// arguments, such as "--" for `dotnet run --project`.
	AfterDriver []string
	// UnitEnv names an environment variable that gets the absolute path of the
	// unit for every driver run that has one.
	UnitEnv string
	// Programs lists the program names (base names, such as "node") whose
	// command lines Profile handles.
	Programs []string
	// ProfileFn profiles a workload; nil means the language cannot profile yet.
	ProfileFn func(ctx context.Context, x Exec, repo string, cmd []string) ([]lang.ProfileEntry, error)
	// CaptureFn captures the calls a command makes to a unit; nil means unsupported.
	CaptureFn func(ctx context.Context, x Exec, repo string, m *manifest.Manifest, cmd []string, out string) error
}

// Exec is what a profile or capture hook gets from its plugin.
type Exec struct {
	Runtime string   // path of the interpreter
	Environ []string // environment of a run of the original (GO_ANYTHING_MODE=original)
	Driver  []byte   // the driver source
}

// Script is a lang.Language for a Config.
type Script struct {
	cfg      Config
	environ  []string
	lookPath func(string) (string, error)
}

// New returns a Script that runs under the process environment.
func New(cfg Config) *Script {
	return &Script{cfg: cfg, environ: os.Environ(), lookPath: exec.LookPath}
}

// WithEnv returns a copy that uses the given environment and PATH lookup, for tests.
func (s *Script) WithEnv(environ []string, lookPath func(string) (string, error)) *Script {
	c := *s
	c.environ, c.lookPath = environ, lookPath
	return &c
}

// ID implements lang.Language.
func (s *Script) ID() lang.ID { return s.cfg.ID }

// Exts implements lang.Language.
func (s *Script) Exts() []string { return append([]string(nil), s.cfg.Exts...) }

// Runtime implements lang.Language.
func (s *Script) Runtime() (string, error) {
	p, err := s.lookPath(s.cfg.Interpreter)
	if err != nil {
		return "", fmt.Errorf("%s units need %s on PATH: %w", s.cfg.ID, s.cfg.Interpreter, lang.ErrRuntimeMissing)
	}
	return p, nil
}

// runEnv builds the environment for one driver run.
func (s *Script) runEnv(repo string, pin bool) []string {
	drop := map[string]bool{"GO_ANYTHING_REPO": true, "GO_ANYTHING_PIN_CLOCK": true, "GO_ANYTHING_MODE": true}
	env := make([]string, 0, len(s.environ)+8)
	for _, kv := range s.environ {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] && !strings.HasPrefix(k, "GO_ANYTHING_UNIT_") {
			env = append(env, kv)
		}
	}
	env = append(env, "GO_ANYTHING_REPO="+repo, "CI=1", "PYTHONHASHSEED=0", "PYTHONDONTWRITEBYTECODE=1", "PYTHONUTF8=1", "NODE_NO_WARNINGS=1", "GO_ANYTHING_MODE=original")
	env = append(env, s.cfg.Env...)
	if s.cfg.EnvFunc != nil {
		env = append(env, s.cfg.EnvFunc(s.environ, s.lookPath)...)
	}
	if pin {
		env = append(env, "GO_ANYTHING_PIN_CLOCK=2026-01-01T00:00:00Z;seed=1")
	}
	return env
}

// withDriver writes the driver into dir (a temp dir when dir is empty) and
// calls fn with its path.
func (s *Script) withDriver(dir string, fn func(driver string) error) error {
	cleanup := func() {}
	if dir == "" {
		tmp, err := os.MkdirTemp("", "go-anything-driver-*")
		if err != nil {
			return fmt.Errorf("make driver dir: %w", err)
		}
		dir = tmp
		cleanup = func() { _ = os.RemoveAll(tmp) }
	} else if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("make driver dir: %w", err)
	}
	defer cleanup()
	path := filepath.Join(dir, s.cfg.DriverFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("make driver dir: %w", err)
	}
	if err := fsutil.WriteFileAtomic(path, s.cfg.Driver, 0o644); err != nil {
		return err
	}
	for name, data := range s.cfg.Companions {
		if err := fsutil.WriteFileAtomic(filepath.Join(filepath.Dir(path), name), data, 0o644); err != nil {
			return err
		}
	}
	return fn(path)
}

func (s *Script) run(ctx context.Context, repo, driver string, pin bool, stdin []byte, timeout time.Duration, args ...string) ([]byte, error) {
	interp, err := s.Runtime()
	if err != nil {
		return nil, err
	}
	env := s.runEnv(repo, pin)
	if s.cfg.UnitEnv != "" && len(args) > 1 {
		switch {
		case args[0] != "scan":
			env = append(env, s.cfg.UnitEnv+"="+args[1])
		case len(args) > 2: // scan <repo> <unit>: the project compiles that one unit
			env = append(env, s.cfg.UnitEnv+"="+args[2])
		}
	}
	spec := process.Spec{
		Name: interp, Args: append(append(append(append([]string(nil), s.cfg.Flags...), driver), s.cfg.AfterDriver...), args...),
		Dir: repo, Env: env, Timeout: timeout, Original: true,
	}
	if stdin != nil {
		spec.Stdin = bytes.NewReader(stdin)
	}
	res, err := process.Run(ctx, spec)
	if err != nil {
		var ee *process.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("%s driver %s: %w (exit %d): %s", s.cfg.ID, args[0], lang.ErrDriver, ee.Code, failureText(string(res.Stdout), ee.Stderr))
		}
		return nil, fmt.Errorf("%s driver %s: %w", s.cfg.ID, args[0], err)
	}
	return res.Stdout, nil
}

// tail returns the last n lines of text.
func tail(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// Discover implements lang.Language.
func (s *Script) Discover(ctx context.Context, repo, unit string) (lang.Discovery, error) {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return lang.Discovery{}, fmt.Errorf("discover %s: %w", unit, err)
	}
	abs, err := fsutil.Resolve(repo, unit)
	if err != nil {
		return lang.Discovery{}, fmt.Errorf("discover %s: %w", unit, err)
	}
	var d lang.Discovery
	err = s.withDriver("", func(driver string) error {
		out, runErr := s.run(ctx, repo, driver, false, nil, 0, "exports", abs, repo)
		if runErr != nil {
			return runErr
		}
		return decode(out, &d, unit)
	})
	if err != nil {
		return lang.Discovery{}, fmt.Errorf("discover %s: %w", unit, err)
	}
	lang.AssignGoNames(d.Exports)
	return d, nil
}

func decode(out []byte, into any, what string) error {
	dec := json.NewDecoder(bytes.NewReader(out))
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("%s: unreadable driver output: %w: %w", what, lang.ErrDriver, err)
	}
	return nil
}

// Scan implements lang.Language.
func (s *Script) Scan(ctx context.Context, repo string, units []string) ([]lang.UnitScan, error) {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	var scans []lang.UnitScan
	err = s.withDriver("", func(driver string) error {
		if s.cfg.UnitEnv != "" { // a compiled harness holds one unit at a time
			for _, u := range units {
				abs, rerr := fsutil.Resolve(repo, u)
				if rerr != nil {
					return rerr
				}
				out, runErr := s.run(ctx, repo, driver, false, []byte(u+"\n"), 5*time.Minute, "scan", repo, abs)
				if runErr != nil {
					return runErr
				}
				var one []lang.UnitScan
				if derr := decode(out, &one, "scan"); derr != nil {
					return derr
				}
				scans = append(scans, one...)
			}
			return nil
		}
		in := []byte(strings.Join(units, "\n") + "\n")
		out, runErr := s.run(ctx, repo, driver, false, in, 5*time.Minute, "scan", repo)
		if runErr != nil {
			return runErr
		}
		return decode(out, &scans, "scan")
	})
	if err != nil {
		return nil, fmt.Errorf("scan %s units: %w", s.cfg.ID, err)
	}
	for i := range scans {
		lang.AssignGoNames(scans[i].Exports)
	}
	return scans, nil
}

// Runner implements lang.Language.
func (s *Script) Runner(_ context.Context, repo, unitDir string, m *manifest.Manifest, o lang.RunOptions) (lang.Runner, error) {
	if _, err := s.Runtime(); err != nil {
		return nil, err
	}
	repo, err := filepath.Abs(repo)
	if err != nil {
		return nil, fmt.Errorf("runner: %w", err)
	}
	unit, err := fsutil.Resolve(repo, m.Unit)
	if err != nil {
		return nil, fmt.Errorf("runner: %w", err)
	}
	return &runner{s: s, repo: repo, unit: unit, scratch: filepath.Join(unitDir, ScratchDir), opts: o}, nil
}

type runner struct {
	s       *Script
	repo    string
	unit    string
	scratch string
	opts    lang.RunOptions
}

type outcomeLine struct {
	Drop *string `json:"drop"`
}

// Record implements lang.Runner.
func (r *runner) Record(ctx context.Context, inputs []cases.Input) ([]lang.Outcome, error) {
	var in bytes.Buffer
	for _, c := range inputs {
		in.WriteString(`{"fn":`)
		fn, err := value.AppendString(nil, c.Fn)
		if err != nil {
			return nil, fmt.Errorf("record input %q: %w", c.Fn, err)
		}
		in.Write(fn)
		in.WriteString(`,"args":[`)
		for i, a := range c.Args {
			if i > 0 {
				in.WriteByte(',')
			}
			enc, err := value.Marshal(a)
			if err != nil {
				return nil, fmt.Errorf("record input %q: %w", c.Fn, err)
			}
			in.Write(enc)
		}
		in.WriteString("]}\n")
	}
	var outcomes []lang.Outcome
	err := r.s.withDriver(r.scratch, func(driver string) error {
		// Each call gets its own files: record runs two passes at once.
		runDir, err := os.MkdirTemp(r.scratch, "run-*")
		if err != nil {
			return fmt.Errorf("make run dir: %w", err)
		}
		defer func() { _ = os.RemoveAll(runDir) }()
		inPath := filepath.Join(runDir, "inputs.jsonl")
		outPath := filepath.Join(runDir, "run.jsonl")
		if xerr := fsutil.WriteFileAtomic(inPath, in.Bytes(), 0o644); xerr != nil {
			return xerr
		}
		if _, xerr := r.s.run(ctx, r.repo, driver, r.opts.PinClock, nil, r.opts.Timeout, "record", r.unit, inPath, outPath); xerr != nil {
			return xerr
		}
		data, err := os.ReadFile(outPath)
		if err != nil {
			return fmt.Errorf("read driver output: %w", err)
		}
		lines := bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
		if len(inputs) == 0 {
			return nil
		}
		if len(lines) != len(inputs) {
			return fmt.Errorf("driver answered %d of %d inputs: %w", len(lines), len(inputs), lang.ErrDriver)
		}
		for i, line := range lines {
			var probe outcomeLine
			if err := json.Unmarshal(line, &probe); err != nil {
				return fmt.Errorf("driver line %d: %w: %w", i+1, lang.ErrDriver, err)
			}
			if probe.Drop != nil {
				outcomes = append(outcomes, lang.Outcome{Drop: *probe.Drop})
				continue
			}
			resp, err := worker.DecodeResponse(line)
			if err != nil {
				return fmt.Errorf("driver line %d: %w: %w", i+1, lang.ErrDriver, err)
			}
			outcomes = append(outcomes, lang.Outcome{Observed: compare.Observed{Result: resp.Result, ArgsAfter: resp.ArgsAfter, Stdout: resp.Stdout}})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("record %s: %w", r.unit, err)
	}
	return outcomes, nil
}

// Serve implements lang.Runner.
func (r *runner) Serve(ctx context.Context) (lang.Session, error) {
	var driverPath string
	if err := r.s.withDriver(r.scratch, func(driver string) error { driverPath = driver; return nil }); err != nil {
		return nil, err
	}
	interp, err := r.s.Runtime()
	if err != nil {
		return nil, err
	}
	timeout := r.opts.Timeout
	env := r.s.runEnv(r.repo, r.opts.PinClock)
	if r.s.cfg.UnitEnv != "" {
		env = append(env, r.s.cfg.UnitEnv+"="+r.unit)
	}
	c, err := worker.Start(ctx, interp, worker.Options{
		Args: append(append(append([]string(nil), r.s.cfg.Flags...), driverPath), append(append([]string(nil), r.s.cfg.AfterDriver...), "serve", r.unit)...),
		Dir:  r.repo, Env: env, Timeout: timeout,
	})
	if err != nil {
		return nil, fmt.Errorf("serve %s: %w", r.unit, err)
	}
	return c, nil
}

// Bench implements lang.Benchmarker.
func (s *Script) Bench(ctx context.Context, repo, unitDir string, m *manifest.Manifest, casesFile, shim string, passes int) (lang.BenchStats, error) {
	if _, err := s.Runtime(); err != nil {
		return lang.BenchStats{}, err
	}
	repo, err := filepath.Abs(repo)
	if err != nil {
		return lang.BenchStats{}, fmt.Errorf("bench: %w", err)
	}
	unit, err := fsutil.Resolve(repo, m.Unit)
	if err != nil {
		return lang.BenchStats{}, fmt.Errorf("bench: %w", err)
	}
	var st lang.BenchStats
	err = s.withDriver(filepath.Join(unitDir, ScratchDir), func(driver string) error {
		out, runErr := s.run(ctx, repo, driver, false, nil, 10*time.Minute, "bench", unit, casesFile, shim, fmt.Sprint(passes))
		if runErr != nil {
			return runErr
		}
		return decode(out, &st, "bench")
	})
	if err != nil {
		return lang.BenchStats{}, fmt.Errorf("bench %s: %w", unit, err)
	}
	return st, nil
}

// exec builds the Exec for one run in repo.
func (s *Script) exec(repo string) (Exec, string, error) {
	rt, err := s.Runtime()
	if err != nil {
		return Exec{}, "", err
	}
	abs, err := filepath.Abs(repo)
	if err != nil {
		return Exec{}, "", fmt.Errorf("%s: %w", repo, err)
	}
	return Exec{Runtime: rt, Environ: s.runEnv(abs, false), Driver: s.cfg.Driver}, abs, nil
}

// Handles implements lang.Profiler.
func (s *Script) Handles(program string) bool {
	base := filepath.Base(program)
	for _, p := range s.cfg.Programs {
		if base == p || (strings.HasSuffix(p, "*") && strings.HasPrefix(base, strings.TrimSuffix(p, "*"))) {
			return true
		}
	}
	return false
}

// Profile implements lang.Profiler.
func (s *Script) Profile(ctx context.Context, repo string, cmd []string) ([]lang.ProfileEntry, error) {
	if s.cfg.ProfileFn == nil {
		return nil, fmt.Errorf("profile %s: %w", s.cfg.ID, lang.ErrUnsupported)
	}
	x, abs, err := s.exec(repo)
	if err != nil {
		return nil, err
	}
	return s.cfg.ProfileFn(ctx, x, abs, cmd)
}

// Capture implements lang.Capturer.
func (s *Script) Capture(ctx context.Context, repo string, m *manifest.Manifest, cmd []string, out string) error {
	if s.cfg.CaptureFn == nil {
		return fmt.Errorf("capture %s: %w", s.cfg.ID, lang.ErrUnsupported)
	}
	x, abs, err := s.exec(repo)
	if err != nil {
		return err
	}
	return s.cfg.CaptureFn(ctx, x, abs, m, cmd, out)
}

// SetEnv returns environ with the given KEY=VALUE entries replacing any entry
// of the same key.
func SetEnv(environ []string, kv ...string) []string {
	drop := make(map[string]bool, len(kv))
	for _, e := range kv {
		k, _, _ := strings.Cut(e, "=")
		drop[k] = true
	}
	out := make([]string, 0, len(environ)+len(kv))
	for _, e := range environ {
		k, _, _ := strings.Cut(e, "=")
		if !drop[k] {
			out = append(out, e)
		}
	}
	return append(out, kv...)
}

// Getenv returns the value of key in environ, or "".
func Getenv(environ []string, key string) string {
	for i := len(environ) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(environ[i], "="); ok && k == key {
			return v
		}
	}
	return ""
}

// ExportNames lists the unit's export names for a capture hook.
func ExportNames(m *manifest.Manifest) []string {
	names := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		names = append(names, e.FullName())
	}
	return names
}

// RunHook runs a workload or test command in repo with a bounded time and
// returns an error that carries its stderr tail when it fails.
func RunHook(ctx context.Context, repo string, env, cmd []string) error {
	if len(cmd) == 0 {
		return errors.New("no command given: pass it after --")
	}
	_, err := process.Run(ctx, process.Spec{Name: cmd[0], Args: cmd[1:], Dir: repo, Env: env, Timeout: 30 * time.Minute})
	if err != nil {
		var ee *process.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("%s exited with code %d: %s", strings.Join(cmd, " "), ee.Code, tail(ee.Stderr, 15))
		}
		return fmt.Errorf("run %s: %w", strings.Join(cmd, " "), err)
	}
	return nil
}

// compilerLineRE matches the lines a compiler or build tool uses for its errors: "error CS1002", "error MSB1009",
// "error NU1101", "error:" and javac-style "error:".
var compilerLineRE = regexp.MustCompile(`(?i)\berror\b\s*(?:[A-Z]{2,5}\d+|:)`)

// failureText says why a driver failed. Build tools such as dotnet print their errors on standard output, so
// the text holds the error lines of both streams first and falls back to the tail of the error stream.
func failureText(stdout, stderr string) string {
	var errs []string
	seen := map[string]bool{}
	for _, text := range []string{stderr, stdout} {
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line != "" && compilerLineRE.MatchString(line) && !seen[line] {
				seen[line] = true
				errs = append(errs, line)
			}
		}
	}
	if len(errs) > 0 {
		if len(errs) > 25 {
			errs = errs[:25]
		}
		return strings.Join(errs, "\n") + "\n--- end of error lines; the last lines of output:\n" + tail(strings.TrimSpace(stderr+"\n"+stdout), 8)
	}
	if strings.TrimSpace(stderr) == "" {
		return tail(stdout, 25)
	}
	return tail(stderr, 25)
}
