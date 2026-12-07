package bridge

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"go/format"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/bakhod1r/go-anything/internal/brand"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/process"
)

//go:embed templates/*.tmpl
var templateFS embed.FS

//go:embed garuntime/*.go
var runtimeFS embed.FS

// Errors, matchable with errors.Is.
var (
	// ErrExists reports a unit that is already bridged.
	ErrExists = errors.New("unit is already bridged")
	// ErrNoExports reports a unit from which nothing could be exported.
	ErrNoExports = errors.New("no exports found")
	// ErrNotBridged reports a unit directory without a manifest.
	ErrNotBridged = errors.New("unit is not bridged")
	// ErrBuild reports a Go build failure.
	ErrBuild = errors.New("go build failed")
)

// Options select what Bridge creates.
type Options struct {
	Repo     string // repository root
	Unit     string // unit path relative to Repo
	Lang     string // language id; empty means by extension
	EndState string // replace, bindings or scaffold; empty means replace
}

// Result describes what Bridge or Refresh did.
type Result struct {
	UnitDir  string
	Manifest *manifest.Manifest
	Notes    []string // things the user must do by hand
}

// Bridge creates <repo>/go/<unit>: the manifest, a stub port, the generated
// adapter and worker command, plus go.mod, .gitignore and the garuntime copy
// when missing. It refuses a unit that already has a manifest.
func Bridge(ctx context.Context, reg *lang.Registry, o Options) (*Result, error) {
	repo, err := filepath.Abs(o.Repo)
	if err != nil {
		return nil, fmt.Errorf("bridge %s: %w", o.Unit, err)
	}
	if _, xerr := fsutil.Resolve(repo, o.Unit); xerr != nil {
		return nil, fmt.Errorf("bridge %s: %w", o.Unit, xerr)
	}
	if st, xerr := os.Stat(filepath.Join(repo, o.Unit)); xerr != nil || st.IsDir() {
		return nil, fmt.Errorf("bridge %s: unit must be a file inside %s", o.Unit, repo)
	}
	l, err := reg.Resolve(o.Lang, o.Unit)
	if err != nil {
		return nil, fmt.Errorf("bridge %s: %w", o.Unit, err)
	}
	dirName := layout.UnitName(o.Unit)
	unitDir := layout.UnitDir(repo, dirName)
	if _, xerr := os.Stat(filepath.Join(unitDir, manifest.File)); xerr == nil {
		return nil, fmt.Errorf("bridge %s: %s has a manifest already; use refresh: %w", o.Unit, unitDir, ErrExists)
	}
	d, err := l.Discover(ctx, repo, o.Unit)
	if err != nil {
		return nil, fmt.Errorf("bridge %s: %w", o.Unit, err)
	}
	if len(d.Exports) == 0 {
		return nil, fmt.Errorf("bridge %s: %w: %s", o.Unit, ErrNoExports, noExportsHint(d))
	}
	end := o.EndState
	if end == "" {
		end = "replace"
	}
	m := &manifest.Manifest{
		Repo: "../..", Unit: filepath.ToSlash(filepath.Clean(o.Unit)), Lang: string(l.ID()), ModuleKind: d.ModuleKind,
		Package: packageName(o.Unit), EndState: end, Exports: d.Exports, Kept: d.Kept, ToolVersion: brand.Version,
	}
	if err := writeAll(repo, unitDir, dirName, m, true); err != nil {
		return nil, fmt.Errorf("bridge %s: %w", o.Unit, err)
	}
	return &Result{UnitDir: unitDir, Manifest: m}, nil
}

// Refresh rediscovers the unit and regenerates the manifest, the adapter, the
// worker command and the garuntime copy. port.go is replaced only while it
// still equals the untouched stub of the old manifest; otherwise it is left
// alone and the Result notes which functions need new signatures.
func Refresh(ctx context.Context, reg *lang.Registry, unitDir string) (*Result, error) {
	unitDir, err := filepath.Abs(unitDir)
	if err != nil {
		return nil, fmt.Errorf("refresh: %w", err)
	}
	old, err := LoadManifest(unitDir)
	if err != nil {
		return nil, fmt.Errorf("refresh %s: %w", unitDir, err)
	}
	repo := filepath.Clean(filepath.Join(unitDir, filepath.FromSlash(old.Repo)))
	l, err := reg.ByID(lang.ID(old.Lang))
	if err != nil {
		return nil, fmt.Errorf("refresh %s: %w", unitDir, err)
	}
	d, err := l.Discover(ctx, repo, old.Unit)
	if err != nil {
		return nil, fmt.Errorf("refresh %s: %w", unitDir, err)
	}
	for i := range d.Exports { // keep Go names the user already relies on
		if prev, ok := old.Export(d.Exports[i].FullName()); ok {
			d.Exports[i].GoName = prev.GoName
		}
	}
	for i := range d.Exports { // keep what the user edited in the manifest
		if prev, ok := old.Export(d.Exports[i].FullName()); ok {
			mergeParams(&d.Exports[i], prev)
		}
	}
	lang.AssignGoNames(d.Exports)
	next := *old
	next.ModuleKind, next.Exports, next.Kept, next.ToolVersion = d.ModuleKind, d.Exports, d.Kept, brand.Version

	res := &Result{UnitDir: unitDir, Manifest: &next}
	oldStub, err := render("port.go.tmpl", portData(old, moduleName(repo)), true)
	if err != nil {
		return nil, fmt.Errorf("refresh %s: %w", unitDir, err)
	}
	port, err := os.ReadFile(filepath.Join(unitDir, "port.go"))
	pristine := err == nil && bytes.Equal(port, oldStub)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("refresh %s: %w", unitDir, err)
	}
	if !pristine {
		res.Notes = signatureNotes(old, &next)
	}
	if xerr := writeAll(repo, unitDir, filepath.Base(unitDir), &next, pristine || errors.Is(err, fs.ErrNotExist)); xerr != nil {
		return nil, fmt.Errorf("refresh %s: %w", unitDir, xerr)
	}
	return res, nil
}

// LoadManifest reads the manifest of a unit directory.
func LoadManifest(unitDir string) (*manifest.Manifest, error) {
	data, err := os.ReadFile(filepath.Join(unitDir, manifest.File))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s has no %s: %w", unitDir, manifest.File, ErrNotBridged)
	}
	if err != nil {
		return nil, err
	}
	return manifest.Parse(data)
}

// Build compiles the unit's package and its worker into <repo>/go/bin.
func Build(ctx context.Context, unitDir string) (string, error) {
	unitDir, err := filepath.Abs(unitDir)
	if err != nil {
		return "", fmt.Errorf("build: %w", err)
	}
	if _, err := LoadManifest(unitDir); err != nil {
		return "", fmt.Errorf("build %s: %w", unitDir, err)
	}
	goDir := filepath.Dir(unitDir)
	name := filepath.Base(unitDir)
	bin := WorkerPath(unitDir)
	env := append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=-buildvcs=false", "GOWORK=off")
	run := func(args ...string) error {
		_, err := process.Run(ctx, process.Spec{Name: "go", Args: args, Dir: goDir, Env: env})
		var ee *process.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("%w: %s", ErrBuild, lastLines(ee.Stderr, 25))
		}
		return err
	}
	if err := run("build", "./"+name+"/..."); err != nil {
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	if err := run("build", "-trimpath", "-o", bin, "./"+name+"/cmd/worker"); err != nil {
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	return bin, nil
}

// WorkerPath is where Build puts the worker binary of a unit directory.
func WorkerPath(unitDir string) string {
	return filepath.Join(filepath.Dir(unitDir), "bin", filepath.Base(unitDir)+"-worker")
}

func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

var badModuleChars = regexp.MustCompile(`[^a-z0-9._~-]+`)

// moduleName is the Go module path of <repo>/go.
func moduleName(repo string) string {
	base := badModuleChars.ReplaceAllString(strings.ToLower(filepath.Base(repo)), "-")
	base = strings.Trim(base, "-.")
	if base == "" {
		base = "repo"
	}
	return "goanything.local/" + base
}

// packageName is the Go package of a unit: its base name as an identifier.
func packageName(unit string) string {
	name := layout.UnitName(filepath.Base(unit))
	if token.IsKeyword(name) || name == "main" || name == "garuntime" || name == "unit" || name == "strings" {
		name += "_port"
	}
	return name
}

// writeAll writes every file of a unit. rewritePort says whether port.go may
// be (re)written; port_test.go is only written when missing.
func writeAll(repo, unitDir, dirName string, m *manifest.Manifest, rewritePort bool) error {
	goDir := filepath.Dir(unitDir)
	module := moduleName(repo)
	if err := os.MkdirAll(filepath.Join(unitDir, "cmd", "worker"), 0o755); err != nil {
		return err
	}
	if err := writeIfMissing(filepath.Join(goDir, "go.mod"), []byte("module "+module+"\n\ngo 1.23\n")); err != nil {
		return err
	}
	ignore, err := templateFS.ReadFile("templates/gitignore.tmpl")
	if err != nil {
		return err
	}
	if xerr := writeIfMissing(filepath.Join(goDir, ".gitignore"), ignore); xerr != nil {
		return xerr
	}
	if xerr := copyRuntime(filepath.Join(goDir, "internal", "garuntime")); xerr != nil {
		return xerr
	}
	mj, err := manifest.Marshal(m)
	if err != nil {
		return err
	}
	if xerr := fsutil.WriteFileAtomic(filepath.Join(unitDir, manifest.File), mj, 0o644); xerr != nil {
		return xerr
	}
	if rewritePort {
		port, perr := render("port.go.tmpl", portData(m, module), true)
		if perr != nil {
			return perr
		}
		if werr := fsutil.WriteFileAtomic(filepath.Join(unitDir, "port.go"), port, 0o644); werr != nil {
			return werr
		}
	}
	test, err := render("port_test.go.tmpl", map[string]any{"Package": m.Package}, true)
	if err != nil {
		return err
	}
	if err2 := writeIfMissing(filepath.Join(unitDir, "port_test.go"), test); err2 != nil {
		return err2
	}
	dispatch, err := render("dispatch.go.tmpl", dispatchData(m, module), true)
	if err != nil {
		return err
	}
	if err2 := fsutil.WriteFileAtomic(filepath.Join(unitDir, "dispatch_gen.go"), dispatch, 0o644); err2 != nil {
		return err2
	}
	worker, err := render("worker.go.tmpl", map[string]any{"Module": module, "UnitDir": dirName, "Lang": m.Lang}, true)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(unitDir, "cmd", "worker", "main.go"), worker, 0o644)
}

func writeIfMissing(path string, data []byte) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return fsutil.WriteFileAtomic(path, data, 0o644)
}

// copyRuntime writes the garuntime sources, skipping tests.
func copyRuntime(dir string) error {
	entries, err := fs.ReadDir(runtimeFS, "garuntime")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		data, err := runtimeFS.ReadFile("garuntime/" + e.Name())
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := fsutil.WriteFileAtomic(filepath.Join(dir, e.Name()), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func render(name string, data any, gofmt bool) ([]byte, error) {
	src, err := templateFS.ReadFile("templates/" + name)
	if err != nil {
		return nil, err
	}
	t, err := template.New(name).Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("template %s: %w", name, err)
	}
	var buf bytes.Buffer
	if xerr := t.Execute(&buf, data); xerr != nil {
		return nil, fmt.Errorf("template %s: %w", name, xerr)
	}
	if !gofmt {
		return buf.Bytes(), nil
	}
	out, err := format.Source(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("format generated %s: %w\n%s", name, err, buf.String())
	}
	return out, nil
}

type portExport struct {
	Name, GoName, Params, Results, Zero string
}

func portData(m *manifest.Manifest, module string) map[string]any {
	var exports []portExport
	imports := []string{}
	for _, e := range m.Exports {
		var params []string
		if e.Prints {
			params = append(params, "out *strings.Builder")
		}
		mutated := map[string]bool{}
		for _, n := range e.Mutates {
			mutated[n] = true
		}
		for _, p := range e.Params {
			t := GoType(p.Hint, p.Native, m.Lang)
			if mutated[p.Name] {
				t = "*" + t
			}
			params = append(params, goIdent(p.Name)+" "+t)
		}
		ret := GoType(e.ReturnsHint, "", m.Lang)
		exports = append(exports, portExport{
			Name: e.FullName(), GoName: e.GoName, Params: strings.Join(params, ", "),
			Results: "(" + ret + ", error)", Zero: zeroValue(ret) + ", ",
		})
		if e.Prints && !contains(imports, "strings") {
			imports = append(imports, "strings")
		}
	}
	return map[string]any{"Package": m.Package, "Unit": m.Unit, "Exports": exports, "Imports": imports, "Module": module}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func zeroValue(goType string) string {
	switch {
	case goType == "string":
		return `""`
	case goType == "bool":
		return "false"
	case goType == "float64" || goType == "int64":
		return "0"
	case strings.HasPrefix(goType, "[]") || strings.HasPrefix(goType, "*") || goType == "garuntime.Value":
		return "nil"
	}
	return goType + "{}"
}

// goIdent makes a parameter name usable in Go: not a keyword, not blank, and
// not shadowing the garuntime import or the out builder.
func goIdent(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	id := b.String()
	if id == "" || id[0] >= '0' && id[0] <= '9' {
		id = "p" + id
	}
	if token.IsKeyword(id) || id == "out" || id == "garuntime" || id == "strings" || id == "_" {
		id += "_"
	}
	return id
}

type dispatchParam struct {
	Conv       string
	Default    string
	HasDefault bool
}

type dispatchExport struct {
	FullName      string
	Params        []dispatchParam
	Call          string
	Mutates       bool
	MutatedParams []struct{ Index int }
}

func dispatchData(m *manifest.Manifest, module string) map[string]any {
	var exports []dispatchExport
	for _, e := range m.Exports {
		de := dispatchExport{FullName: e.FullName(), Mutates: len(e.Mutates) > 0}
		mutated := map[string]bool{}
		for _, n := range e.Mutates {
			mutated[n] = true
		}
		var callArgs []string
		if e.Prints {
			callArgs = append(callArgs, "out")
		}
		for i, p := range e.Params {
			def := "null"
			if p.Optional && len(p.Default) > 0 {
				def = string(p.Default)
			}
			de.Params = append(de.Params, dispatchParam{Conv: converter(p.Hint, p.Native, m.Lang), Default: def, HasDefault: p.Optional})
			arg := "a" + strconv.Itoa(i)
			if mutated[p.Name] {
				arg = "&" + arg
				de.MutatedParams = append(de.MutatedParams, struct{ Index int }{i})
			}
			callArgs = append(callArgs, arg)
		}
		verb := ":="
		if len(e.Params) > 0 {
			verb = ":=" // res is new even when err exists
		}
		de.Call = "res, err " + verb + " " + e.GoName + "(" + strings.Join(callArgs, ", ") + ")"
		exports = append(exports, de)
	}
	return map[string]any{"Package": m.Package, "Module": module, "Exports": exports}
}

// signatureNotes lists exports whose signature changed or that are new or gone,
// for a port.go the user has already edited.
func signatureNotes(old, next *manifest.Manifest) []string {
	var notes []string
	oldBy := map[string]manifest.Export{}
	for _, e := range old.Exports {
		oldBy[e.FullName()] = e
	}
	seen := map[string]bool{}
	for _, e := range next.Exports {
		seen[e.FullName()] = true
		prev, ok := oldBy[e.FullName()]
		switch {
		case !ok:
			notes = append(notes, fmt.Sprintf("new export %s: add func %s to port.go", e.FullName(), e.GoName))
		case sig(prev, old.Lang) != sig(e, next.Lang):
			notes = append(notes, fmt.Sprintf("signature of %s changed: update %s in port.go to (%s)", e.FullName(), e.GoName, sig(e, next.Lang)))
		}
	}
	for n := range oldBy {
		if !seen[n] {
			notes = append(notes, fmt.Sprintf("export %s is gone: remove it from port.go", n))
		}
	}
	sort.Strings(notes)
	return notes
}

func sig(e manifest.Export, lang string) string {
	var parts []string
	for _, p := range e.Params {
		parts = append(parts, p.Name+" "+GoType(p.Hint, p.Native, lang))
	}
	return strings.Join(parts, ", ") + " -> " + GoType(e.ReturnsHint, "", lang)
}

// noExportsHint says why a unit has nothing to port.
func noExportsHint(d lang.Discovery) string {
	if len(d.Kept) == 0 {
		return "the unit defines no function this tool can see (check that it is the file that holds the functions, and see the language file in the skill for the shapes it reads)"
	}
	var parts []string
	for _, k := range d.Kept {
		parts = append(parts, k.Name+": "+k.Reason)
	}
	return "every function was kept (" + strings.Join(parts, "; ") + ")"
}

// mergeParams keeps the user's manifest edits when a refresh finds the same
// parameters: a parameter that was optional stays optional, and an edited hint
// or default is not replaced by the guess of discovery.
func mergeParams(next *manifest.Export, prev manifest.Export) {
	if len(next.Params) != len(prev.Params) {
		return
	}
	for i := range next.Params {
		if next.Params[i].Name != prev.Params[i].Name {
			return
		}
	}
	for i := range next.Params {
		n, p := &next.Params[i], prev.Params[i]
		n.Optional = n.Optional || p.Optional
		if p.Hint != "" {
			n.Hint = p.Hint
		}
		if len(p.Default) > 0 && string(p.Default) != "null" {
			n.Default = p.Default
		}
	}
}
