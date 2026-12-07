package lang

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/value"
	"github.com/bakhod1r/go-anything/internal/worker"
)

// ID names a source language as the manifest does.
type ID string

// The languages built so far.
const (
	JS   ID = "js"
	PY   ID = "py"
	PHP  ID = "php"
	RB   ID = "rb"
	JAVA ID = "java"
	KT   ID = "kt"
	CS   ID = "cs"
	C    ID = "c"
	CPP  ID = "cpp"
	RS   ID = "rs"
)

// Errors, matchable with errors.Is.
var (
	// ErrRuntimeMissing reports that the language's interpreter is not installed.
	ErrRuntimeMissing = errors.New("language runtime is missing")
	// ErrUnknownLanguage reports a language id or file extension nobody serves.
	ErrUnknownLanguage = errors.New("unknown language")
	// ErrDriver reports a driver that failed or answered with something unreadable.
	ErrDriver = errors.New("language driver failed")
	// ErrUnsupported reports a language that cannot do what was asked yet.
	ErrUnsupported = errors.New("language does not support this yet")
)

// Discovery is what a language plugin finds in one unit.
type Discovery struct {
	ModuleKind string            `json:"module_kind"` // "esm", "cjs", "py", "php" or "rb"
	Exports    []manifest.Export `json:"exports"`
	Kept       []manifest.Kept   `json:"kept"`
}

// Imports lists what a unit imports.
type Imports struct {
	Local    []string `json:"local"`    // repo-relative paths of files inside the repo
	External []string `json:"external"` // package or module names
}

// UnitScan is the result of scanning one unit: discovery plus the facts
// analyze and the fingerprint need.
type UnitScan struct {
	Unit     string   `json:"unit"`
	Lines    int      `json:"lines"`
	Size     int      `json:"size"`
	Imports  Imports  `json:"imports"`
	Regex    bool     `json:"regex"`
	EnvReads int      `json:"env_reads"`
	Risks    []string `json:"risks"`
	Error    string   `json:"error"`
	Discovery
}

// RunOptions configure a Runner.
type RunOptions struct {
	// PinClock sets GO_ANYTHING_PIN_CLOCK for the original.
	PinClock bool
	// Timeout bounds one driver run or one served call; zero means a default.
	Timeout time.Duration
}

// Outcome is what the original did for one input: a recorded result, or a
// reason the case cannot be recorded.
type Outcome struct {
	Drop     string // empty when the call was recorded
	Observed compare.Observed
}

// Session is a long-lived connection to a worker or driver.
type Session interface {
	Call(ctx context.Context, fn string, args []value.V) (worker.Response, error)
	Exports(ctx context.Context) ([]string, error)
	Close() error
}

// Runner runs the original.
type Runner interface {
	// Record runs the inputs in one fresh process and returns one Outcome per input.
	Record(ctx context.Context, inputs []cases.Input) ([]Outcome, error)
	// Serve starts a long-lived driver that answers the worker protocol.
	Serve(ctx context.Context) (Session, error)
}

// Language is one source language plugin.
type Language interface {
	ID() ID
	// Exts lists the file extensions (with dot) of units this plugin ports.
	Exts() []string
	// Runtime returns the path of the interpreter, or an error wrapping ErrRuntimeMissing.
	Runtime() (string, error)
	// Discover reads the exports of one unit (a path relative to repo).
	Discover(ctx context.Context, repo, unit string) (Discovery, error)
	// Scan discovers and summarizes many units in one driver run.
	Scan(ctx context.Context, repo string, units []string) ([]UnitScan, error)
	// Runner prepares to run the original of the unit in m.
	Runner(ctx context.Context, repo, unitDir string, m *manifest.Manifest, o RunOptions) (Runner, error)
}

// BenchStats is what a language's bench driver measured: the same recorded
// calls, run in process against the original and through the enable shim to
// the Go worker. The times are totals over all calls and passes.
type BenchStats struct {
	Calls      int   `json:"calls"`
	Passes     int   `json:"passes"`
	OriginalNS int64 `json:"original_ns"`
	ShimNS     int64 `json:"shim_ns"`
}

// Benchmarker is implemented by plugins that can time the original against the
// Go port through the shim. shim is the path of the shim file enable writes.
type Benchmarker interface {
	Bench(ctx context.Context, repo, unitDir string, m *manifest.Manifest, casesFile, shim string, passes int) (BenchStats, error)
}

// ProfileEntry is one function seen by a profiler, measured under a workload.
type ProfileEntry struct {
	File    string `json:"file"` // repo-relative, slash separated
	Func    string `json:"func"`
	Line    int    `json:"line"`
	Calls   int64  `json:"calls"`
	SelfNS  int64  `json:"self_ns"`
	TotalNS int64  `json:"total_ns"`
}

// Profiler is implemented by plugins that can profile a workload. cmd is the
// workload command line; the plugin runs it in repo and returns the functions
// that live inside repo.
type Profiler interface {
	Profile(ctx context.Context, repo string, cmd []string) ([]ProfileEntry, error)
	// Handles reports whether program (a command's first word) runs under this language.
	Handles(program string) bool
}

// Capturer is implemented by plugins that can watch a command (usually a test
// run) call the unit's exports, and write the calls as input lines.
type Capturer interface {
	// Capture runs cmd in repo with the unit's exports wrapped, and writes one
	// {"fn":...,"args":[...]} line per call to out. The unit's source files are not changed.
	Capture(ctx context.Context, repo string, m *manifest.Manifest, cmd []string, out string) error
}

// Registry finds plugins by id or file extension. Build it with NewRegistry.
type Registry struct {
	langs []Language
}

// NewRegistry returns a registry of the given plugins, in order.
func NewRegistry(langs ...Language) *Registry { return &Registry{langs: langs} }

// All returns the plugins in registration order.
func (r *Registry) All() []Language { return append([]Language(nil), r.langs...) }

// ByID finds a plugin by language id.
func (r *Registry) ByID(id ID) (Language, error) {
	for _, l := range r.langs {
		if l.ID() == id {
			return l, nil
		}
	}
	return nil, fmt.Errorf("language %q is not built yet: %w", id, ErrUnknownLanguage)
}

// ByUnit finds the plugin for a unit path by its extension.
func (r *Registry) ByUnit(unit string) (Language, error) {
	ext := strings.ToLower(filepath.Ext(unit))
	for _, l := range r.langs {
		for _, e := range l.Exts() {
			if e == ext {
				return l, nil
			}
		}
	}
	return nil, fmt.Errorf("no language plugin for %q: %w", unit, ErrUnknownLanguage)
}

// Resolve picks a plugin from an explicit id when given, else from the unit's extension.
func (r *Registry) Resolve(id, unit string) (Language, error) {
	if id != "" {
		return r.ByID(ID(id))
	}
	return r.ByUnit(unit)
}
