package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"math"
	"path/filepath"
	"sort"

	"github.com/bakhod1r/go-anything/internal/value"
)

// Format is the "format" value of manifests this package reads and writes.
const Format = "go-anything/manifest@1"

// File is the manifest's file name inside a unit directory.
const File = "go-anything.json"

// Errors, matchable with errors.Is.
var (
	ErrUnsupportedVersion = errors.New("unsupported manifest version")
	ErrInvalid            = errors.New("invalid manifest")
)

// Languages the tool ports.
var langs = map[string]bool{"js": true, "py": true, "php": true, "rb": true, "java": true, "kt": true, "cs": true, "c": true, "cpp": true, "rs": true}

// Manifest describes one unit.
type Manifest struct {
	Format         string   `json:"format"`
	Repo           string   `json:"repo"`
	Unit           string   `json:"unit"`
	Lang           string   `json:"lang"`
	ModuleKind     string   `json:"module_kind"`
	Package        string   `json:"package"`
	EndState       string   `json:"end_state"`
	Build          Build    `json:"build"`
	Exports        []Export `json:"exports"`
	Kept           []Kept   `json:"kept"`
	Messages       bool     `json:"messages"`
	FloatTolerance *float64 `json:"float_tolerance"`
	IgnoreKeyOrder bool     `json:"ignore_key_order"`
	PinClock       bool     `json:"pin_clock"`
	ToolVersion    string   `json:"tool_version"`
}

// Build says how a compiled or JVM unit is built.
type Build struct {
	Cmd       string   `json:"cmd"`
	Classpath []string `json:"classpath"`
	Sources   []string `json:"sources"`
	Cflags    []string `json:"cflags"`
	Project   string   `json:"project"`
}

// Export is one public function or static method of the unit.
type Export struct {
	Name        string   `json:"name"`
	GoName      string   `json:"go_name"`
	Owner       string   `json:"owner"`
	File        string   `json:"file"`
	Line        int      `json:"line"`
	Params      []Param  `json:"params"`
	ReturnsHint string   `json:"returns_hint"`
	Throws      []Throw  `json:"throws"`
	Mutates     []string `json:"mutates"`
	Prints      bool     `json:"prints"`
	Async       bool     `json:"async"`
}

// Param is one parameter of an export. Default holds a tagged value as JSON
// ("null" when there is none).
type Param struct {
	Name     string          `json:"name"`
	Hint     string          `json:"hint"`
	Native   string          `json:"native"`
	Optional bool            `json:"optional"`
	Default  json.RawMessage `json:"default"`
	Out      bool            `json:"out"`
}

// Throw is a place where the original raises an error.
type Throw struct {
	Type string `json:"type"`
	Line int    `json:"line"`
}

// Kept is an export that stays in the original, with the reason.
type Kept struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Parse decodes a manifest and validates it. Unknown fields fail: a manifest
// of this format has exactly these fields.
func Parse(data []byte) (*Manifest, error) {
	var probe struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	if probe.Format != Format {
		return nil, &VersionError{Format: probe.Format}
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w: %w", ErrInvalid, err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// VersionError reports a manifest in a format this tool does not read.
type VersionError struct{ Format string }

func (e *VersionError) Error() string {
	return fmt.Sprintf("manifest format %q is not supported (this tool reads %q): upgrade go-anything, or re-run bridge", e.Format, Format)
}

// Is makes errors.Is(err, ErrUnsupportedVersion) true.
func (e *VersionError) Is(target error) bool { return target == ErrUnsupportedVersion }

// Marshal validates m and encodes it indented, with a trailing newline. Lists
// that are nil encode as [] and the format is filled in.
func Marshal(m *Manifest) ([]byte, error) {
	c := *m
	c.Format = Format
	c.normalize()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(&c, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	return append(b, '\n'), nil
}

// normalize replaces nil lists and missing defaults so they encode as [] and null.
func (m *Manifest) normalize() {
	nz := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return s
	}
	m.Build.Classpath, m.Build.Sources, m.Build.Cflags = nz(m.Build.Classpath), nz(m.Build.Sources), nz(m.Build.Cflags)
	if m.Exports == nil {
		m.Exports = []Export{}
	}
	if m.Kept == nil {
		m.Kept = []Kept{}
	}
	exports := make([]Export, len(m.Exports))
	for i, e := range m.Exports {
		e.Mutates = nz(e.Mutates)
		if e.Params == nil {
			e.Params = []Param{}
		}
		if e.Throws == nil {
			e.Throws = []Throw{}
		}
		ps := make([]Param, len(e.Params))
		for j, p := range e.Params {
			if len(p.Default) == 0 {
				p.Default = json.RawMessage("null")
			}
			ps[j] = p
		}
		e.Params = ps
		exports[i] = e
	}
	m.Exports = exports
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("manifest: %s: %w", fmt.Sprintf(format, args...), ErrInvalid)
}

// Validate checks the manifest's structure and values.
func (m *Manifest) Validate() error {
	switch {
	case m.Format != Format:
		return &VersionError{Format: m.Format}
	case m.Unit == "" || !filepath.IsLocal(m.Unit):
		return invalid("unit %q must be a relative path inside the repo", m.Unit)
	case m.Repo == "":
		return invalid("repo is required")
	case !langs[m.Lang]:
		return invalid("lang %q is not one of js, py, php, rb, java, kt, cs, c, cpp, rs", m.Lang)
	case !token.IsIdentifier(m.Package) || m.Package == "_":
		return invalid("package %q is not a Go identifier", m.Package)
	}
	switch m.EndState {
	case "replace", "bindings", "scaffold":
	default:
		return invalid("end_state %q must be replace, bindings or scaffold", m.EndState)
	}
	if t := m.FloatTolerance; t != nil && (math.IsNaN(*t) || *t < 0 || *t >= 1) {
		return invalid("float_tolerance %v must satisfy 0 <= t < 1", *t)
	}
	names, goNames := map[string]bool{}, map[string]bool{}
	for i, e := range m.Exports {
		key := e.Owner + "\x00" + e.Name
		switch {
		case e.Name == "":
			return invalid("exports[%d] has no name", i)
		case names[key]:
			return invalid("export %q is listed twice", e.Name)
		case !token.IsExported(e.GoName) || !token.IsIdentifier(e.GoName):
			return invalid("export %q: go_name %q must be an exported Go identifier", e.Name, e.GoName)
		case goNames[e.GoName]:
			return invalid("go_name %q is used twice", e.GoName)
		case e.File != "" && !filepath.IsLocal(e.File):
			return invalid("export %q: file %q must be relative", e.Name, e.File)
		}
		names[key], goNames[e.GoName] = true, true
		seen := map[string]bool{}
		for j, p := range e.Params {
			if p.Name == "" || seen[p.Name] {
				return invalid("export %q: parameter %d has an empty or repeated name", e.Name, j)
			}
			seen[p.Name] = true
			if len(p.Default) > 0 {
				if _, err := value.Unmarshal(p.Default); err != nil {
					return invalid("export %q: parameter %q default: %v", e.Name, p.Name, err)
				}
			}
		}
		for _, th := range e.Throws {
			if th.Type == "" {
				return invalid("export %q: a throw site has no type", e.Name)
			}
		}
	}
	for _, k := range m.Kept {
		if k.Name == "" || k.Reason == "" {
			return invalid("kept entry %q needs a name and a reason", k.Name)
		}
	}
	return nil
}

// FullName is the name used in case lines: "Owner.method" for static methods.
func (e Export) FullName() string {
	if e.Owner == "" {
		return e.Name
	}
	return e.Owner + "." + e.Name
}

// ExportNames returns the case-line names of all exports, sorted. The gate's
// api check compares it with what the worker reports.
func (m *Manifest) ExportNames() []string {
	out := make([]string, len(m.Exports))
	for i, e := range m.Exports {
		out[i] = e.FullName()
	}
	sort.Strings(out)
	return out
}

// Export finds an export by its case-line name.
func (m *Manifest) Export(fullName string) (Export, bool) {
	for _, e := range m.Exports {
		if e.FullName() == fullName {
			return e, true
		}
	}
	return Export{}, false
}

// ThrowTypes returns the distinct error types the exports can throw, sorted.
func (m *Manifest) ThrowTypes() []string {
	set := map[string]bool{}
	for _, e := range m.Exports {
		for _, th := range e.Throws {
			set[th.Type] = true
		}
	}
	out := make([]string, 0, len(set))
	for t := range set {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}
