package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/layout"
)

// Formats of the files this package writes.
const (
	ConfigFormat = "go-anything/app@1"
	CaseFormat   = "go-anything/app-case@1"
	WireFormat   = "go-anything/wire@1"
)

// The two kinds of app.
const (
	KindCLI  = "cli"
	KindHTTP = "http"
)

// Errors, matchable with errors.Is.
var (
	// ErrNotRecorded reports an app with no recording.
	ErrNotRecorded = errors.New("no app recording: run `go-anything app record` first")
	// ErrNoCases reports a recording run that produced nothing.
	ErrNoCases = errors.New("no cases to record")
)

// Config is go/app/app.json: how to run the original.
type Config struct {
	Format    string            `json:"format"`
	Kind      string            `json:"kind"`
	Cmd       []string          `json:"cmd"`               // the command (cli) or the server start command (http)
	Fixture   string            `json:"fixture,omitempty"` // directory copied fresh per case, relative to the repo
	Port      int               `json:"port,omitempty"`    // the port the original listens on (http); 0 picks a free one
	Fresh     bool              `json:"fresh,omitempty"`   // http: a fresh copy and a fresh server per request
	PaceMS    int               `json:"pace_ms,omitempty"`
	Effects   []string          `json:"effects,omitempty"` // http, smtp
	EffectEnv map[string]string `json:"effect_env,omitempty"`
	DBDump    []string          `json:"db_dump,omitempty"`
}

// Request is one HTTP request of a recording.
type Request struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body,omitempty"`
}

// FileState is a file a CLI case created or changed.
type FileState struct {
	SHA256 string `json:"sha256"`
	Text   string `json:"text,omitempty"`
}

// Effect is one thing the original sent to an effect sink.
type Effect struct {
	Kind   string `json:"kind"` // http or smtp
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"`
	Body   any    `json:"body,omitempty"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	Data   string `json:"data,omitempty"`
}

// Case is one recorded (or replayed) interaction.
type Case struct {
	Format  string               `json:"format"`
	Kind    string               `json:"kind"`
	Args    []string             `json:"args,omitempty"`
	Stdin   string               `json:"stdin,omitempty"`
	Env     map[string]string    `json:"env,omitempty"`
	Exit    int                  `json:"exit"`
	Stdout  string               `json:"stdout,omitempty"`
	Stderr  string               `json:"stderr,omitempty"`
	Files   map[string]FileState `json:"files,omitempty"`
	Removed []string             `json:"removed,omitempty"`
	Request *Request             `json:"request,omitempty"`
	Status  int                  `json:"status,omitempty"`
	Headers map[string]string    `json:"headers,omitempty"`
	Body    any                  `json:"body,omitempty"`
	Effects []Effect             `json:"effects,omitempty"`
	DB      string               `json:"db,omitempty"`
}

// Dir returns <repo>/go/app.
func Dir(repo string) string { return filepath.Join(layout.GoDir(repo), "app") }

// CasesDir returns <repo>/go/app/cases.
func CasesDir(repo string) string { return filepath.Join(Dir(repo), "cases") }

// ConfigPath returns <repo>/go/app/app.json.
func ConfigPath(repo string) string { return filepath.Join(Dir(repo), "app.json") }

// WirePath returns <repo>/go/app/wire.json.
func WirePath(repo string) string { return filepath.Join(Dir(repo), "wire.json") }

// FallbacksPath returns <repo>/go/app/fallbacks.jsonl.
func FallbacksPath(repo string) string { return filepath.Join(Dir(repo), "fallbacks.jsonl") }

// BinPath returns the built front-door, <repo>/go/bin/app.
func BinPath(repo string) string { return filepath.Join(layout.GoDir(repo), "bin", "app") }

// LiftedBinPath returns the built lifted program, <repo>/go/bin/app-lifted.
func LiftedBinPath(repo string) string { return filepath.Join(layout.GoDir(repo), "bin", "app-lifted") }

// ReadConfig loads app.json.
func ReadConfig(repo string) (*Config, error) {
	data, err := os.ReadFile(ConfigPath(repo))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotRecorded
	}
	if err != nil {
		return nil, fmt.Errorf("read app.json: %w", err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse app.json: %w", err)
	}
	if c.Format != ConfigFormat {
		return nil, fmt.Errorf("app.json has format %q, want %q", c.Format, ConfigFormat)
	}
	return &c, nil
}

func writeJSONFile(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", filepath.Base(path), err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return fsutil.WriteFileAtomic(path, append(data, '\n'), 0o644)
}

// caseID names case i of a recording.
func caseID(i int) string { return fmt.Sprintf("c%03d", i+1) }

// ReadCases loads the recording, ordered by id.
func ReadCases(repo string) (ids []string, cs []Case, err error) {
	entries, err := os.ReadDir(CasesDir(repo))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, ErrNotRecorded
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read app cases: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(CasesDir(repo), e.Name())) //nolint:gosec // our own recording
		if rerr != nil {
			return nil, nil, fmt.Errorf("read app case %s: %w", e.Name(), rerr)
		}
		var c Case
		if jerr := json.Unmarshal(data, &c); jerr != nil {
			return nil, nil, fmt.Errorf("parse app case %s: %w", e.Name(), jerr)
		}
		if c.Format != CaseFormat {
			return nil, nil, fmt.Errorf("app case %s has format %q, want %q", e.Name(), c.Format, CaseFormat)
		}
		ids = append(ids, strings.TrimSuffix(e.Name(), ".json"))
		cs = append(cs, c)
	}
	if len(cs) == 0 {
		return nil, nil, ErrNotRecorded
	}
	sort.SliceStable(cs, func(i, j int) bool { return ids[i] < ids[j] })
	sort.Strings(ids)
	return ids, cs, nil
}

// writeCases replaces the recording with cs.
func writeCases(repo string, cs []Case) error {
	dir := CasesDir(repo)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("app cases: %w", err)
	}
	// Write the new recording over the old one first, and only then drop the cases the old one had
	// beyond it, so a failure half way never leaves less than one complete recording.
	keep := map[string]bool{}
	for i, c := range cs {
		keep[caseID(i)+".json"] = true
		if err := writeJSONFile(filepath.Join(dir, caseID(i)+".json"), c); err != nil {
			return err
		}
	}
	old, _ := os.ReadDir(dir)
	for _, e := range old {
		if strings.HasSuffix(e.Name(), ".json") && !keep[e.Name()] {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return fmt.Errorf("clear app cases: %w", err)
			}
		}
	}
	return nil
}
