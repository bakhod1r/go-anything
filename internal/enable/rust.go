package enable

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/lang/cfam"
	"github.com/bakhod1r/go-anything/internal/manifest"
)

// Bridges a Rust unit can use.
const (
	BridgeCgo        = "cgo"
	BridgeSubprocess = "subprocess"
)

// rustGuard returns the offset after the opening brace of the exported function and the guard text.
func rustGuard(m *manifest.Manifest, e manifest.Export, text string) (int, string, error) {
	re := regexp.MustCompile(`\bpub\s+fn\s+` + regexp.QuoteMeta(e.Name) + `\s*\(`)
	locs := re.FindAllStringIndex(text, -1)
	if len(locs) != 1 {
		return 0, "", fmt.Errorf("%s is not declared exactly once as a pub fn in %s: %w", e.Name, m.Unit, ErrCannotRebind)
	}
	open := locs[0][1] - 1
	closeP := matchParen(text, open)
	if closeP < 0 {
		return 0, "", fmt.Errorf("cannot read the parameters of %s: %w", e.Name, ErrCannotRebind)
	}
	var args []string
	for _, piece := range splitTop(text[open+1 : closeP]) {
		name, _, ok := strings.Cut(piece, ":")
		if !ok {
			return 0, "", fmt.Errorf("%s takes self or an unreadable parameter: %w", e.Name, ErrCannotRebind)
		}
		args = append(args, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "mut ")))
	}
	brace := strings.IndexByte(text[closeP:], '{')
	if brace < 0 {
		return 0, "", fmt.Errorf("%s has no body: %w", e.Name, ErrCannotRebind)
	}
	at := closeP + brace + 1
	for k := at; k < len(text) && text[k] != '\n'; k++ {
		if text[k] != ' ' && text[k] != '\t' && text[k] != '\r' {
			return 0, "", fmt.Errorf("the body of %s starts on the line of its brace: put its first statement on a new line, then enable again: %w", e.Name, ErrCannotRebind)
		}
	}
	return at, fmt.Sprintf("#[cfg(go_anything)] { return ga_bridge::%s(%s); }", e.Name, strings.Join(args, ", ")), nil
}

// rustUnitEdit inserts the guards, then appends the block that includes the bridge module.
func rustUnitEdit(m *manifest.Manifest, unit string, src []byte, bridgeRel string) ([]byte, bool, error) {
	text := string(src)
	type edit struct {
		at   int
		text string
	}
	var edits []edit
	for _, e := range m.Exports {
		if len(e.Mutates) > 0 {
			return nil, false, fmt.Errorf("%s changes its arguments: %w", e.Name, ErrCannotRebind)
		}
		at, guard, err := rustGuard(m, e, text)
		if err != nil {
			return nil, false, err
		}
		indent := lineIndent(text, at) + "    "
		edits = append(edits, edit{at, "\n" + indent + "// " + beginLine(unit) + "\n" + indent + guard + "\n" + indent + "// " + endLine(unit)})
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].at > edits[j].at })
	for _, ed := range edits {
		text = text[:ed.at] + ed.text + text[ed.at:]
	}
	added := false
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
		added = true
	}
	body := []string{
		"#[cfg(go_anything)]",
		"#[allow(unused_imports, unused_mut, unused_unsafe, dead_code)]",
		"mod ga_bridge {",
		fmt.Sprintf("    include!(%q);", bridgeRel),
		"}",
	}
	return append([]byte(text), renderBlock(unit, "//", body)...), added, nil
}

// rustBuildRS edits build.rs: a call at the top of main and the function it calls.
func rustBuildRS(src []byte, unit, mode, archiveRel string) ([]byte, bool, error) {
	text := string(src)
	re := regexp.MustCompile(`\bfn\s+main\s*\(\s*\)\s*(?:->[^{]*)?\{`)
	loc := re.FindStringIndex(text)
	if loc == nil {
		return nil, false, fmt.Errorf("build.rs has no fn main: %w", ErrCannotRebind)
	}
	at := loc[1]
	for k := at; k < len(text) && text[k] != '\n'; k++ {
		if text[k] != ' ' && text[k] != '\t' && text[k] != '\r' {
			return nil, false, fmt.Errorf("the body of main in build.rs starts on the line of its brace: %w", ErrCannotRebind)
		}
	}
	call := "\n    // " + beginLine(unit) + "\n    __go_anything();\n    // " + endLine(unit)
	text = text[:at] + call + text[at:]
	added := false
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
		added = true
	}
	lib := strings.TrimSuffix(strings.TrimPrefix(path.Base(archiveRel), "lib"), ".a")
	body := []string{
		"fn __go_anything() {",
		"    println!(\"cargo:rustc-check-cfg=cfg(go_anything)\");",
		"    println!(\"cargo:rerun-if-env-changed=GO_ANYTHING_MODE\");",
		"    if std::env::var(\"GO_ANYTHING_MODE\").as_deref() == Ok(\"original\") {",
		"        return; // the recording and the original's own build never reach Go",
		"    }",
		"    println!(\"cargo:rustc-cfg=go_anything\");",
	}
	if mode == BridgeCgo {
		extra := []string{"pthread"}
		if runtime.GOOS == "linux" {
			extra = append(extra, "dl", "m")
		}
		body = append(body,
			fmt.Sprintf("    let dir = format!(\"{}/%s\", std::env::var(\"CARGO_MANIFEST_DIR\").unwrap());", path.Dir(archiveRel)),
			fmt.Sprintf("    println!(\"cargo:rerun-if-changed={}/%s\", dir);", path.Base(archiveRel)),
			"    println!(\"cargo:rustc-link-search=native={}\", dir);",
			fmt.Sprintf("    println!(\"cargo:rustc-link-lib=static=%s\");", lib))
		for _, l := range extra {
			body = append(body, fmt.Sprintf("    println!(\"cargo:rustc-link-lib=%s\");", l))
		}
	}
	body = append(body, "}")
	return append([]byte(text), renderBlock(unit, "//", body)...), added, nil
}

// enableRust is enable for Rust: a bridge module included into the unit, a guard at the
// entry of each exported function, and a cfg (and the link, for cgo) set from build.rs.
func enableRust(ctx context.Context, u *unit, o Options, portSHA, casesHash string, gateErr error, orig []byte) (*Result, error) {
	mode := o.Bridge
	if mode == "" {
		mode = BridgeCgo
	}
	if mode != BridgeCgo && mode != BridgeSubprocess {
		return nil, fmt.Errorf("--bridge %q must be cgo or subprocess: %w", mode, ErrCannotRebind)
	}
	crateDir := filepath.Dir(u.origPath())
	for ; ; crateDir = filepath.Dir(crateDir) {
		if _, err := os.Stat(filepath.Join(crateDir, "Cargo.toml")); err == nil {
			break
		}
		if len(crateDir) <= len(u.repo) {
			return nil, fmt.Errorf("no Cargo.toml above %s: %w", u.m.Unit, ErrCannotRebind)
		}
	}
	buildRS := filepath.Join(crateDir, "build.rs")
	buildData, err := os.ReadFile(buildRS)
	if err != nil {
		return nil, fmt.Errorf("add a build.rs with an empty `fn main() {}` next to Cargo.toml, then enable again: %w", ErrCannotRebind)
	}
	p := cfam.NewRust()
	var archive string
	if mode == BridgeCgo {
		if archive, err = u.writeCgo(ctx); err != nil {
			return nil, err
		}
	}
	worker := bridge.WorkerPath(u.dir)
	bridgeFile, err := p.WriteRustBridge(u.repo, u.dir, u.m, mode, worker)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCannotRebind, err)
	}
	bridgeRel, err := filepath.Rel(filepath.Dir(u.origPath()), bridgeFile)
	if err != nil {
		return nil, err
	}
	unitNext, unitAdded, err := rustUnitEdit(u.m, u.name, orig, filepath.ToSlash(bridgeRel))
	if err != nil {
		return nil, err
	}
	archiveRel := ""
	if archive != "" {
		r, rerr := filepath.Rel(crateDir, archive)
		if rerr != nil {
			return nil, rerr
		}
		archiveRel = filepath.ToSlash(r)
	}
	buildNext, buildAdded, err := rustBuildRS(buildData, u.name, mode, archiveRel)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(orig)
	bsum := sha256.Sum256(buildData)
	relBuild, _ := filepath.Rel(u.repo, buildRS)
	files := []fileState{
		{Path: filepath.ToSlash(u.m.Unit), SHA256Before: hex.EncodeToString(sum[:]), AddedNewline: unitAdded},
		{Path: filepath.ToSlash(relBuild), SHA256Before: hex.EncodeToString(bsum[:]), AddedNewline: buildAdded},
	}
	if err := writeState(u, state{Format: stateFormat, Unit: u.name, Files: files}); err != nil {
		return nil, err
	}
	if err := fsutil.WriteFileAtomic(u.origPath(), unitNext, fileMode(u.origPath())); err != nil {
		return nil, err
	}
	if err := fsutil.WriteFileAtomic(buildRS, buildNext, fileMode(buildRS)); err != nil {
		return nil, err
	}
	res := &Result{Unit: u.name, Files: []string{files[0].Path, files[1].Path}, Forced: gateErr != nil}
	if archive != "" {
		r, _ := filepath.Rel(u.repo, archive)
		res.Shim = filepath.ToSlash(r)
	} else {
		r, _ := filepath.Rel(u.repo, bridgeFile)
		res.Shim = filepath.ToSlash(r)
		res.Notes = append(res.Notes, "the subprocess bridge starts "+filepath.ToSlash(worker)+": run `go-anything build` after every port change")
	}
	res.Notes = append(res.Notes, "rebuild with cargo: the build script turns on cfg(go_anything); GO_ANYTHING_MODE=original at build time keeps the original")
	if o.Audit != nil {
		detail := fmt.Sprintf("enabled %s through the %s bridge (%s)", files[0].Path, mode, res.Shim)
		if gateErr != nil {
			detail = fmt.Sprintf("FORCED past the gate (%s): %s", gateErr, detail)
		}
		if err := o.Audit.Append(audit.Event{Cmd: "enable", Unit: u.name, Pass: true, Detail: detail, PortSHA: portSHA, CasesHash: casesHash}); err != nil {
			return nil, err
		}
	}
	return res, nil
}
