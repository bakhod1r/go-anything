package cfam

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
	"sort"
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

// Plugin is the C or the C++ language plugin. Both generate a harness that
// includes the unit, compile it with the system compiler and drive the binary
// in record and serve mode.
type Plugin struct {
	id       lang.ID
	cpp      bool
	rust     bool
	environ  []string
	lookPath func(string) (string, error)
}

// NewC returns the C plugin (C11, `cc`).
func NewC() *Plugin {
	return &Plugin{id: lang.C, environ: os.Environ(), lookPath: exec.LookPath}
}

// NewCPP returns the C++ plugin (C++17, `c++`).
func NewCPP() *Plugin {
	return &Plugin{id: lang.CPP, cpp: true, environ: os.Environ(), lookPath: exec.LookPath}
}

// NewRust returns the Rust plugin (cargo, edition 2021). The units are .rs files of a
// crate; the exports are their public free functions.
func NewRust() *Plugin {
	return &Plugin{id: lang.RS, rust: true, environ: os.Environ(), lookPath: exec.LookPath}
}

// WithEnv returns a copy that uses the given environment and PATH lookup, for tests.
func (p *Plugin) WithEnv(environ []string, lookPath func(string) (string, error)) *Plugin {
	c := *p
	c.environ, c.lookPath = environ, lookPath
	return &c
}

// ID implements lang.Language.
func (p *Plugin) ID() lang.ID { return p.id }

// Exts implements lang.Language.
func (p *Plugin) Exts() []string {
	if p.rust {
		return []string{".rs"}
	}
	if p.cpp {
		return []string{".cpp", ".cc", ".cxx"}
	}
	return []string{".c"}
}

func (p *Plugin) compilerName() string {
	if p.rust {
		return "cargo"
	}
	if p.cpp {
		return "c++"
	}
	return "cc"
}

func (p *Plugin) getenv(key string) string {
	for i := len(p.environ) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(p.environ[i], "="); ok && k == key {
			return v
		}
	}
	return ""
}

// Runtime implements lang.Language: the path of the C or C++ compiler.
func (p *Plugin) Runtime() (string, error) {
	name := p.compilerName()
	if v := p.getenv(map[bool]string{false: "CC", true: "CXX"}[p.cpp]); v != "" && !p.rust {
		if words, err := process.SplitCommand(v); err == nil && len(words) > 0 {
			name = words[0]
		}
	}
	path, err := p.lookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s units need %s on PATH: %w", p.id, name, lang.ErrRuntimeMissing)
	}
	return path, nil
}

func (p *Plugin) readUnit(repo, unit string) (string, error) {
	abs, err := fsutil.Resolve(repo, unit)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	return stripBlock(string(data)), nil
}

// stripBlock removes the lines of enable's blocks, between the markers.
func stripBlock(src string) string {
	if !strings.Contains(src, ">>> go-anything:") {
		return src
	}
	var out []string
	in := false
	for _, line := range strings.SplitAfter(src, "\n") {
		switch {
		case !in && strings.Contains(line, ">>> go-anything:"):
			in = true
		case in && strings.Contains(line, "<<< go-anything:"):
			in = false
		case !in:
			out = append(out, line)
		}
	}
	return strings.Join(out, "")
}

// parse returns the exportable functions of a unit, in source order, and the
// reasons for the ones that are kept.
func (p *Plugin) parse(repo, unit string) (exports []cfunc, kept []manifest.Kept, rel string, err error) {
	src, err := p.readUnit(repo, unit)
	if err != nil {
		return nil, nil, "", err
	}
	rel = filepath.ToSlash(filepath.Clean(unit))
	count := map[string]int{}
	var funcs []cfunc
	if p.rust {
		funcs = parseRustUnit(src)
	} else {
		funcs = parseUnit(src, p.cpp)
	}
	for _, f := range funcs {
		count[f.name]++
	}
	for _, f := range funcs {
		if count[f.name] > 1 {
			f.reason = "overloaded: only one function of a name is supported"
		}
		if _, why := f.export(rel); why != "" {
			kept = append(kept, manifest.Kept{Name: f.name, Reason: why})
			continue
		}
		exports = append(exports, f)
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].Name < kept[j].Name })
	return exports, kept, rel, nil
}

// Discover implements lang.Language.
func (p *Plugin) Discover(_ context.Context, repo, unit string) (lang.Discovery, error) {
	exports, kept, rel, err := p.parse(repo, unit)
	if err != nil {
		return lang.Discovery{}, fmt.Errorf("discover %s: %w", unit, err)
	}
	d := lang.Discovery{ModuleKind: string(p.id), Kept: kept}
	for _, f := range exports {
		e, _ := f.export(rel)
		d.Exports = append(d.Exports, e)
	}
	if d.Kept == nil {
		d.Kept = []manifest.Kept{}
	}
	lang.AssignGoNames(d.Exports)
	return d, nil
}

var (
	includeRE = regexp.MustCompile(`(?m)^\s*#\s*include\s*([<"])([^>"]+)[>"]`)
	riskREs   = map[string]*regexp.Regexp{
		"filesystem": regexp.MustCompile(`\b(fopen|open|opendir|unlink|remove|rename|mkdir|rmdir|fread|fwrite|ifstream|ofstream)\s*\(|<fstream>|std::filesystem`),
		"network":    regexp.MustCompile(`\b(socket|connect|bind|listen|accept|getaddrinfo)\s*\(|<sys/socket.h>|<netinet`),
		"subprocess": regexp.MustCompile(`\b(system|popen|fork|execv?p?e?|posix_spawn)\s*\(`),
		"randomness": regexp.MustCompile(`\b(rand|srand|random|arc4random|getrandom)\s*\(|<random>|std::mt19937`),
		"clock":      regexp.MustCompile(`\b(time|clock|gettimeofday|clock_gettime|localtime|gmtime)\s*\(|<chrono>`),
	}
	regexRE = regexp.MustCompile(`<regex(\.h)?>|\bregcomp\s*\(|std::regex`)
)

// stdHeaders are the headers that never count as an external dependency.
var stdHeaders = regexp.MustCompile(`^(assert|ctype|errno|float|limits|locale|math|setjmp|signal|stdarg|stdbool|stddef|stdint|stdio|stdlib|string|strings|time|unistd|fcntl|regex|pthread|inttypes|complex|fenv|iso646|wchar|wctype|stdatomic|threads|stdalign|stdnoreturn|tgmath|uchar|sys/.*|netinet/.*|arpa/.*|c?(algorithm|array|bitset|cassert|cctype|cerrno|cfloat|chrono|climits|cmath|complex|cstddef|cstdint|cstdio|cstdlib|cstring|ctime|deque|exception|filesystem|fstream|functional|initializer_list|iomanip|ios|iostream|istream|iterator|limits|list|locale|map|memory|mutex|new|numeric|optional|ostream|queue|random|regex|set|sstream|stack|stdexcept|string|string_view|thread|tuple|type_traits|typeinfo|unordered_map|unordered_set|utility|variant|vector|cxxabi))(\.h)?$`)

// Scan implements lang.Language.
func (p *Plugin) Scan(_ context.Context, repo string, units []string) ([]lang.UnitScan, error) {
	var out []lang.UnitScan
	for _, u := range units {
		s := lang.UnitScan{Unit: u, Lines: 1, Imports: lang.Imports{Local: []string{}, External: []string{}}, Risks: []string{}}
		src, err := p.readUnit(repo, u)
		if err != nil {
			s.Error = err.Error()
			out = append(out, s)
			continue
		}
		s.Size, s.Lines = len(src), strings.Count(src, "\n")+1
		abs, _ := fsutil.Resolve(repo, u)
		local, external := map[string]bool{}, map[string]bool{}
		for _, m := range includeRE.FindAllStringSubmatch(src, -1) {
			name := m[2]
			if m[1] == `"` {
				cand := filepath.Join(filepath.Dir(abs), filepath.FromSlash(name))
				if rel, rerr := filepath.Rel(repo, cand); rerr == nil && filepath.IsLocal(rel) {
					if _, serr := os.Stat(cand); serr == nil {
						local[filepath.ToSlash(rel)] = true
						continue
					}
				}
			}
			if !stdHeaders.MatchString(name) {
				external[strings.SplitN(strings.TrimSuffix(name, ".h"), "/", 2)[0]] = true
			}
		}
		for k := range local {
			if k != filepath.ToSlash(filepath.Clean(u)) {
				s.Imports.Local = append(s.Imports.Local, k)
			}
		}
		for k := range external {
			s.Imports.External = append(s.Imports.External, k)
		}
		sort.Strings(s.Imports.Local)
		sort.Strings(s.Imports.External)
		for name, re := range riskREs {
			if re.MatchString(src) {
				s.Risks = append(s.Risks, name)
			}
		}
		s.EnvReads = len(regexp.MustCompile(`\b(getenv|secure_getenv)\s*\(`).FindAllString(src, -1))
		if s.EnvReads > 0 {
			s.Risks = append(s.Risks, "environment")
		}
		sort.Strings(s.Risks)
		s.Regex = regexRE.MatchString(src)
		d, derr := p.Discover(context.Background(), repo, u)
		if derr != nil {
			s.Error = derr.Error()
		}
		s.Discovery = d
		out = append(out, s)
	}
	return out, nil
}

// build compiles the harness of the unit into dir and returns the binary. With
// archive set it is the variant whose exports are the Go ones: it is built with
// GO_ANYTHING_ON and linked with the c-archive.
func (p *Plugin) build(ctx context.Context, repo, dir string, m *manifest.Manifest, archive string) (string, error) {
	if p.rust {
		return p.buildRust(ctx, repo, dir, m, archive)
	}
	cc, err := p.Runtime()
	if err != nil {
		return "", err
	}
	exports, _, _, err := p.parse(repo, m.Unit)
	if err != nil {
		return "", err
	}
	want := map[string]bool{}
	for _, e := range m.Exports {
		want[e.Name] = true
	}
	var funcs []cfunc
	for _, f := range exports {
		if want[f.name] {
			funcs = append(funcs, f)
		}
	}
	if len(funcs) == 0 {
		return "", fmt.Errorf("the unit has no exports to build a harness for: %w", lang.ErrDriver)
	}
	if merr := os.MkdirAll(dir, 0o755); merr != nil {
		return "", merr
	}
	for _, f := range []string{"ga_json.h", "ga_json.c", "harness_main.inc"} {
		data, rerr := csrc.ReadFile("csrc/" + f)
		if rerr != nil {
			return "", rerr
		}
		if werr := fsutil.WriteFileAtomic(filepath.Join(dir, f), data, 0o644); werr != nil {
			return "", werr
		}
	}
	unitAbs, err := fsutil.Resolve(repo, m.Unit)
	if err != nil {
		return "", err
	}
	srcName, bin := "harness.c", "harness"
	if p.cpp {
		srcName = "harness.cpp"
	}
	if archive != "" {
		bin = "harness_go"
	}
	if werr := fsutil.WriteFileAtomic(filepath.Join(dir, srcName), []byte(harnessSource(unitAbs, funcs, p.cpp)), 0o644); werr != nil {
		return "", werr
	}
	flags := []string{"-w", "-O1", "-I" + dir, "-I" + repo, "-I" + filepath.Dir(unitAbs)}
	if extra := p.getenv("GO_ANYTHING_CFLAGS"); extra != "" {
		words, serr := process.SplitCommand(extra)
		if serr != nil {
			return "", fmt.Errorf("GO_ANYTHING_CFLAGS: %w", serr)
		}
		flags = append(flags, words...)
	}
	var sources []string
	listed, perr := parseSources(p.getenv("GO_ANYTHING_SOURCES"))
	if perr != nil {
		return "", perr
	}
	for _, s := range listed {
		abs, rerr := fsutil.Resolve(repo, s)
		if rerr != nil {
			return "", rerr
		}
		sources = append(sources, abs)
	}
	var args []string
	if p.cpp {
		cxx := cc
		cobj := filepath.Join(dir, "ga_json.o")
		ccPath, cerr := p.lookPath("cc")
		if cerr != nil {
			return "", fmt.Errorf("c++ units also need cc to build the JSON helper: %w", lang.ErrRuntimeMissing)
		}
		if _, rerr := process.Run(ctx, process.Spec{Name: ccPath, Args: []string{"-std=c11", "-w", "-O1", "-c", "-I" + dir, filepath.Join(dir, "ga_json.c"), "-o", cobj}, Env: p.environ, Timeout: 2 * time.Minute}); rerr != nil {
			return "", compileError(rerr)
		}
		args = append([]string{"-std=c++17"}, flags...)
		args = append(args, filepath.Join(dir, srcName), cobj)
		cc = cxx
	} else {
		args = append([]string{"-std=gnu11"}, flags...)
		args = append(args, filepath.Join(dir, srcName), filepath.Join(dir, "ga_json.c"))
	}
	args = append(args, sources...)
	if archive != "" {
		args = append(args, "-DGO_ANYTHING_ON", archive, "-lpthread")
	}
	args = append(args, "-lm", "-o", filepath.Join(dir, bin))
	if _, rerr := process.Run(ctx, process.Spec{Name: cc, Args: args, Dir: repo, Env: p.environ, Timeout: 5 * time.Minute}); rerr != nil {
		return "", compileError(rerr)
	}
	return filepath.Join(dir, bin), nil
}

func compileError(err error) error {
	var ee *process.ExitError
	if errors.As(err, &ee) {
		lines := strings.Split(strings.TrimSpace(ee.Stderr), "\n")
		if len(lines) > 25 {
			lines = lines[:25]
		}
		return fmt.Errorf("the harness did not compile: %w: %s", lang.ErrDriver, strings.Join(lines, "\n"))
	}
	return err
}

func (p *Plugin) runEnv(repo string) []string {
	env := make([]string, 0, len(p.environ)+3)
	for _, kv := range p.environ {
		k, _, _ := strings.Cut(kv, "=")
		if k != "GO_ANYTHING_MODE" && !strings.HasPrefix(k, "GO_ANYTHING_UNIT_") {
			env = append(env, kv)
		}
	}
	return append(env, "GO_ANYTHING_REPO="+repo, "CI=1", "GO_ANYTHING_MODE=original")
}

// Runner implements lang.Language.
func (p *Plugin) Runner(ctx context.Context, repo, unitDir string, m *manifest.Manifest, o lang.RunOptions) (lang.Runner, error) {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return nil, fmt.Errorf("runner: %w", err)
	}
	bin, err := p.build(ctx, repo, filepath.Join(unitDir, ".go-anything", "harness"), m, "")
	if err != nil {
		return nil, err
	}
	return &runner{p: p, repo: repo, bin: bin, unitDir: unitDir, opts: o}, nil
}

type runner struct {
	p       *Plugin
	repo    string
	bin     string
	unitDir string
	opts    lang.RunOptions
}

type dropProbe struct {
	Drop *string `json:"drop"`
}

// Record implements lang.Runner.
func (r *runner) Record(ctx context.Context, inputs []cases.Input) ([]lang.Outcome, error) {
	var in bytes.Buffer
	for _, c := range inputs {
		fn, err := value.AppendString(nil, c.Fn)
		if err != nil {
			return nil, fmt.Errorf("record input %q: %w", c.Fn, err)
		}
		in.WriteString(`{"fn":`)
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
	runDir, err := os.MkdirTemp(filepath.Dir(r.bin), "run-*")
	if err != nil {
		return nil, fmt.Errorf("make run dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(runDir) }()
	inPath, outPath := filepath.Join(runDir, "inputs.jsonl"), filepath.Join(runDir, "run.jsonl")
	if werr := fsutil.WriteFileAtomic(inPath, in.Bytes(), 0o644); werr != nil {
		return nil, werr
	}
	timeout := r.opts.Timeout
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	if _, rerr := process.Run(ctx, process.Spec{Name: r.bin, Args: []string{"record", inPath, outPath}, Dir: r.repo, Env: r.p.runEnv(r.repo), Timeout: timeout, Original: true}); rerr != nil {
		var ee *process.ExitError
		if errors.As(rerr, &ee) {
			return nil, fmt.Errorf("record: the harness exited with code %d: %w: %s", ee.Code, lang.ErrDriver, strings.TrimSpace(ee.Stderr))
		}
		return nil, fmt.Errorf("record: %w", rerr)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return nil, fmt.Errorf("read harness output: %w", err)
	}
	if len(inputs) == 0 {
		return nil, nil
	}
	lines := bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
	if len(lines) != len(inputs) {
		return nil, fmt.Errorf("the harness answered %d of %d inputs: %w", len(lines), len(inputs), lang.ErrDriver)
	}
	out := make([]lang.Outcome, 0, len(lines))
	for i, line := range lines {
		var probe dropProbe
		if err := json.Unmarshal(line, &probe); err != nil {
			return nil, fmt.Errorf("harness line %d: %w: %w", i+1, lang.ErrDriver, err)
		}
		if probe.Drop != nil {
			out = append(out, lang.Outcome{Drop: *probe.Drop})
			continue
		}
		resp, err := worker.DecodeResponse(line)
		if err != nil {
			return nil, fmt.Errorf("harness line %d: %w: %w", i+1, lang.ErrDriver, err)
		}
		out = append(out, lang.Outcome{Observed: compare.Observed{Result: resp.Result, ArgsAfter: resp.ArgsAfter, Stdout: resp.Stdout}})
	}
	return out, nil
}

// Serve implements lang.Runner.
func (r *runner) Serve(ctx context.Context) (lang.Session, error) {
	c, err := worker.Start(ctx, r.bin, worker.Options{Args: []string{"serve"}, Dir: r.repo, Env: r.p.runEnv(r.repo), Timeout: r.opts.Timeout})
	if err != nil {
		return nil, fmt.Errorf("serve: %w", err)
	}
	return c, nil
}

// Bench implements lang.Benchmarker. The harness times the recorded calls twice:
// against the original, and built with GO_ANYTHING_ON and linked with the
// c-archive (shim) so that every call goes through cgo into the Go port.
func (p *Plugin) Bench(ctx context.Context, repo, unitDir string, m *manifest.Manifest, casesFile, shim string, passes int) (lang.BenchStats, error) {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return lang.BenchStats{}, fmt.Errorf("bench: %w", err)
	}
	dir := filepath.Join(unitDir, ".go-anything", "harness")
	times := make([]benchRun, 2)
	for i, archive := range []string{"", shim} {
		bin, berr := p.build(ctx, repo, dir, m, archive)
		if berr != nil {
			return lang.BenchStats{}, berr
		}
		res, rerr := process.Run(ctx, process.Spec{Name: bin, Args: []string{"bench", casesFile, fmt.Sprint(passes)}, Dir: repo, Env: p.runEnv(repo), Timeout: 10 * time.Minute, Original: true})
		if rerr != nil {
			return lang.BenchStats{}, fmt.Errorf("bench: %w", rerr)
		}
		if err := json.Unmarshal(res.Stdout, &times[i]); err != nil {
			return lang.BenchStats{}, fmt.Errorf("bench: unreadable harness output: %w: %w", lang.ErrDriver, err)
		}
	}
	return lang.BenchStats{Calls: times[0].Calls, Passes: times[0].Passes, OriginalNS: times[0].NS, ShimNS: times[1].NS}, nil
}

type benchRun struct {
	Calls  int   `json:"calls"`
	Passes int   `json:"passes"`
	NS     int64 `json:"ns"`
}
