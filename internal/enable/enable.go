package enable

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/diff"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/manifest"
)

//go:embed shims/shim.mjs
var shimJS []byte

//go:embed shims/shim.py
var shimPY []byte

//go:embed shims/go_anything.rb
var shimRB []byte

//go:embed shims/GoAnything.php
var shimPHP []byte

//go:embed shims/GoAnything.java
var shimJava []byte

//go:embed shims/GoAnything.cs
var shimCS []byte

// StateFile is the name, inside <unit>/.go-anything, of the record of what enable changed.
const StateFile = "enable.json"

const stateFormat = "go-anything/enable@1"

// Errors, matchable with errors.Is.
var (
	// ErrNotGated reports an enable without a passing gate for the current port and cases.
	ErrNotGated = errors.New("the unit has not passed the gate")
	// ErrAlreadyEnabled reports a unit whose original already carries the block.
	ErrAlreadyEnabled = errors.New("the unit is already enabled")
	// ErrNotEnabled reports a disable of a unit that is not enabled.
	ErrNotEnabled = errors.New("the unit is not enabled")
	// ErrUnsupported reports a language with no shim yet.
	ErrUnsupported = errors.New("enable does not support this language yet")
	// ErrBadRepo reports a manifest whose repo is not the parent of the go/ directory.
	ErrBadRepo = errors.New("manifest repo is not the parent of the go directory")
	// ErrCannotRebind reports an export the block cannot rebind.
	ErrCannotRebind = errors.New("an export cannot be rebound")
)

// Options configure Enable and Disable.
type Options struct {
	UnitDir string
	Force   bool       // enable without a passing gate; audited
	Bridge  string     // Rust only: "cgo" (default) or "subprocess"
	Audit   *audit.Log // nil skips the audit event
}

// Result says what Enable or Disable did.
type Result struct {
	Unit     string   `json:"unit"`
	Files    []string `json:"files"` // original files edited, repo-relative
	Shim     string   `json:"shim,omitempty"`
	Forced   bool     `json:"forced,omitempty"`
	Restored bool     `json:"restored"` // disable: the file matches its sha256 from before enable
	Notes    []string `json:"notes,omitempty"`
}

type fileState struct {
	Path         string `json:"path"`
	SHA256Before string `json:"sha256_before"`
	AddedNewline bool   `json:"added_newline"`
}

type state struct {
	Format string      `json:"format"`
	Unit   string      `json:"unit"`
	Files  []fileState `json:"files"`
}

type unit struct {
	dir  string
	name string
	repo string
	m    *manifest.Manifest
}

func load(unitDir string) (*unit, error) {
	dir, err := filepath.Abs(unitDir)
	if err != nil {
		return nil, err
	}
	m, err := bridge.LoadManifest(dir)
	if err != nil {
		return nil, err
	}
	repo := filepath.Clean(filepath.Join(dir, filepath.FromSlash(m.Repo)))
	goDir := filepath.Dir(dir)
	if filepath.Base(goDir) != layout.GoDirName || repo != filepath.Dir(goDir) {
		return nil, fmt.Errorf("manifest repo %q resolves to %s, want the parent of the %s directory: %w", m.Repo, repo, layout.GoDirName, ErrBadRepo)
	}
	return &unit{dir: dir, name: filepath.Base(dir), repo: repo, m: m}, nil
}

// shimLiteral encodes s as a string literal of the shim's language.
func shimLiteral(lang, s string) string {
	if lang == "rb" || lang == "php" {
		return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
	}
	b, _ := json.Marshal(s) // a string always marshals
	return string(b)
}

// fillShim replaces the quoted placeholders of a shim with encoded literals.
func fillShim(src []byte, lang, dir, name string) []byte {
	for _, p := range []struct{ key, val string }{{"__GA_UNIT_DIR__", filepath.ToSlash(dir)}, {"__GA_UNIT__", name}} {
		lit := []byte(shimLiteral(lang, p.val))
		for _, q := range []string{`"`, `'`} {
			src = bytes.ReplaceAll(src, []byte(q+p.key+q), lit)
		}
	}
	return src
}

func (u *unit) origPath() string { return filepath.Join(u.repo, filepath.FromSlash(u.m.Unit)) }

// ShimFile returns the file name of the shim for a language.
func ShimFile(lang string) (string, error) {
	switch lang {
	case "js":
		return "shim.mjs", nil
	case "py":
		return "shim.py", nil
	case "rb":
		return "go_anything.rb", nil
	case "php":
		return "GoAnything.php", nil
	case "java", "kt":
		return "goanything/GoAnything.java", nil
	case "cs":
		return "GoAnything.cs", nil
	case "c", "cpp", "rs":
		return "libga.a", nil // the c-archive built from <unit>/cabi
	}
	return "", fmt.Errorf("language %q: %w", lang, ErrUnsupported)
}

// WriteShim writes the shim of the unit into <unit>/bindings and returns its path.
func WriteShim(ctx context.Context, unitDir string) (string, error) {
	u, err := load(unitDir)
	if err != nil {
		return "", err
	}
	return u.writeShim(ctx)
}

func (u *unit) writeShim(ctx context.Context) (string, error) {
	file, err := ShimFile(u.m.Lang)
	if err != nil {
		return "", err
	}
	if cgoLangs[u.m.Lang] || u.m.Lang == "rs" {
		return u.writeCgo(ctx) // for C, C++ and Rust the shim is the c-archive
	}
	src := shimJS
	switch u.m.Lang {
	case "py":
		src = shimPY
	case "rb":
		src = shimRB
	case "php":
		src = shimPHP
	case "java", "kt":
		src = shimJava
	case "cs":
		src = shimCS
	}
	data := fillShim(src, u.m.Lang, u.dir, u.name)
	dir := filepath.Join(u.dir, "bindings")
	path := filepath.Join(dir, file)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	return path, fsutil.WriteFileAtomic(path, data, 0o644)
}

// Enable switches the original's callers to the Go port.
func Enable(ctx context.Context, o Options) (*Result, error) {
	u, err := load(o.UnitDir)
	if err != nil {
		return nil, fmt.Errorf("enable: %w", err)
	}
	res, err := enable(ctx, u, o)
	if err != nil {
		return nil, fmt.Errorf("enable %s: %w", u.name, err)
	}
	return res, nil
}

func enable(ctx context.Context, u *unit, o Options) (*Result, error) {
	if _, err := ShimFile(u.m.Lang); err != nil {
		return nil, err
	}
	portSHA, err := diff.PortSHA(u.dir)
	if err != nil {
		return nil, err
	}
	casesHash, gateErr := u.checkGate(portSHA)
	if gateErr != nil && !o.Force {
		return nil, fmt.Errorf("%w: %w (run `go-anything gate %s`; --force skips this check and is audited)", ErrNotGated, gateErr, filepath.ToSlash(u.dir))
	}
	orig, err := os.ReadFile(u.origPath())
	if err != nil {
		return nil, fmt.Errorf("read the original: %w", err)
	}
	if hasBlock(orig, u.name) {
		return nil, ErrAlreadyEnabled
	}
	shimPath := filepath.Join(u.dir, "bindings")
	file, _ := ShimFile(u.m.Lang)
	rel, err := relImport(filepath.Dir(u.origPath()), filepath.Join(shimPath, file))
	if err != nil {
		return nil, err
	}
	body, comment, err := bindLines(u.m, string(orig), rel)
	if err != nil {
		return nil, err
	}
	if _, berr := bridge.Build(ctx, u.dir); berr != nil {
		return nil, fmt.Errorf("the worker must build before enable: %w", berr)
	}
	switch {
	case u.m.Lang == "rs":
		return enableRust(ctx, u, o, portSHA, casesHash, gateErr, orig)
	case cgoLangs[u.m.Lang]:
		return enableCgo(ctx, u, o, portSHA, casesHash, gateErr, orig)
	}
	if _, werr := u.writeShim(ctx); werr != nil {
		return nil, werr
	}

	sum := sha256.Sum256(orig)
	fs0 := fileState{Path: filepath.ToSlash(u.m.Unit), SHA256Before: hex.EncodeToString(sum[:])}
	var next []byte
	if guardLangs[u.m.Lang] {
		next, err = insertGuards(u.m, u.name, orig)
		if err != nil {
			return nil, err
		}
	} else {
		next, err = renameOriginals(u.m, orig)
		if err != nil {
			return nil, err
		}
		if len(next) > 0 && next[len(next)-1] != '\n' {
			next = append(next, '\n')
			fs0.AddedNewline = true
		}
		next = append(next, renderBlock(u.name, comment, body)...)
	}
	mode := fs.FileMode(0o644)
	if st, serr := os.Stat(u.origPath()); serr == nil {
		mode = st.Mode().Perm()
	}
	// The state goes first: if the edit fails, disable still knows what to restore.
	if err := writeState(u, state{Format: stateFormat, Unit: u.name, Files: []fileState{fs0}}); err != nil {
		return nil, err
	}
	if err := fsutil.WriteFileAtomic(u.origPath(), next, mode); err != nil {
		return nil, err
	}
	res := &Result{Unit: u.name, Files: []string{fs0.Path}, Shim: path.Join("bindings", file), Forced: gateErr != nil}
	if o.Audit != nil {
		detail := fmt.Sprintf("enabled %s through bindings/%s", fs0.Path, file)
		if gateErr != nil {
			detail = fmt.Sprintf("FORCED past the gate (%s): %s", gateErr, detail)
		}
		if err := o.Audit.Append(audit.Event{Cmd: "enable", Unit: u.name, Pass: true, Detail: detail, PortSHA: portSHA, CasesHash: casesHash}); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// checkGate returns the cases hash and nil when the last gate event for the
// unit passed for the current port and cases; otherwise the reason.
func (u *unit) checkGate(portSHA string) (string, error) {
	data, err := os.ReadFile(filepath.Join(u.dir, cases.RecordedFromFile))
	if err != nil {
		return "", fmt.Errorf("the recording is missing (%w)", err)
	}
	rf, err := cases.ParseRecordedFrom(data)
	if err != nil {
		return "", err
	}
	var last *audit.Event
	for e, rerr := range audit.Read(layout.AuditFile(u.repo)) {
		if rerr != nil {
			return rf.CasesHash, rerr
		}
		if e.Cmd == "gate" && e.Unit == u.name {
			ev := e
			last = &ev
		}
	}
	switch {
	case last == nil:
		return rf.CasesHash, errors.New("no gate run is on record")
	case !last.Pass:
		return rf.CasesHash, errors.New("the last gate failed")
	case last.PortSHA != portSHA:
		return rf.CasesHash, errors.New("the port changed since the last passing gate")
	case last.CasesHash != rf.CasesHash:
		return rf.CasesHash, errors.New("the recording changed since the last passing gate")
	}
	return rf.CasesHash, nil
}

// Disable removes the block and restores the original byte for byte.
func Disable(_ context.Context, o Options) (*Result, error) {
	u, err := load(o.UnitDir)
	if err != nil {
		return nil, fmt.Errorf("disable: %w", err)
	}
	res, err := disable(u, o)
	if err != nil {
		return nil, fmt.Errorf("disable %s: %w", u.name, err)
	}
	return res, nil
}

func disable(u *unit, o Options) (*Result, error) {
	st, haveState, err := readState(u)
	if err != nil {
		return nil, err
	}
	files := st.Files
	if !haveState || len(files) == 0 {
		files = []fileState{{Path: filepath.ToSlash(u.m.Unit)}} // no record: strip the block anyway
	}
	res := &Result{Unit: u.name, Restored: true}
	removed := 0
	for _, f := range files {
		path := filepath.Join(u.repo, filepath.FromSlash(f.Path))
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", f.Path, err)
		}
		rest, found, err := stripUnitBlock(data, u.name)
		if err != nil {
			return nil, fmt.Errorf("disable %s: %w", f.Path, err)
		}
		if !found {
			continue
		}
		rest = restoreOriginals(u.m.Lang, rest)
		removed++
		if f.AddedNewline {
			rest = bytes.TrimSuffix(rest, []byte("\n"))
		}
		mode := fs.FileMode(0o644)
		if info, serr := os.Stat(path); serr == nil {
			mode = info.Mode().Perm()
		}
		if err := fsutil.WriteFileAtomic(path, rest, mode); err != nil {
			return nil, err
		}
		res.Files = append(res.Files, f.Path)
		sum := sha256.Sum256(rest)
		switch {
		case f.SHA256Before == "":
			res.Restored = false
			res.Notes = append(res.Notes, f.Path+": no record of the file before enable; the block is removed")
		case hex.EncodeToString(sum[:]) != f.SHA256Before:
			res.Restored = false
			res.Notes = append(res.Notes, f.Path+": the file was edited after enable, so it differs from its state before enable; the block is removed")
		}
	}
	if removed == 0 {
		return nil, ErrNotEnabled
	}
	if err := writeState(u, state{Format: stateFormat, Unit: u.name, Files: []fileState{}}); err != nil {
		return nil, err
	}
	if o.Audit != nil {
		detail := "disabled " + strings.Join(res.Files, ", ")
		if res.Restored {
			detail += ": restored byte for byte"
		}
		if err := o.Audit.Append(audit.Event{Cmd: "disable", Unit: u.name, Pass: true, Detail: detail}); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// Enabled reports whether the unit's original carries the block.
func Enabled(unitDir string) (bool, error) {
	u, err := load(unitDir)
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(u.origPath())
	if err != nil {
		return false, err
	}
	return hasBlock(data, u.name), nil
}

func statePath(u *unit) string { return filepath.Join(u.dir, ".go-anything", StateFile) }

func writeState(u *unit, st state) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(statePath(u)), 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(statePath(u), append(data, '\n'), 0o644)
}

func readState(u *unit) (state, bool, error) {
	data, err := os.ReadFile(statePath(u))
	if errors.Is(err, fs.ErrNotExist) {
		return state{}, false, nil
	}
	if err != nil {
		return state{}, false, err
	}
	var st state
	if err := json.Unmarshal(data, &st); err != nil {
		return state{}, false, fmt.Errorf("parse %s: %w", StateFile, err)
	}
	if st.Format != stateFormat {
		return state{}, false, fmt.Errorf("%s has format %q, want %q", StateFile, st.Format, stateFormat)
	}
	return st, true, nil
}
