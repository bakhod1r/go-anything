package enable

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/lang/cfam"
	"github.com/bakhod1r/go-anything/internal/manifest"
)

// cgoLangs are the languages that enable by linking a Go c-archive into the
// original's own build, instead of starting a worker process.
var cgoLangs = map[string]bool{"c": true, "cpp": true}

func (u *unit) cgoPlugin() *cfam.Plugin {
	switch u.m.Lang {
	case "cpp":
		return cfam.NewCPP()
	case "rs":
		return cfam.NewRust()
	}
	return cfam.NewC()
}

// writeCgo generates <unit>/cabi and builds the c-archive. It returns the archive path.
func (u *unit) writeCgo(ctx context.Context) (string, error) {
	if _, err := u.cgoPlugin().WriteCABI(u.repo, u.dir, u.m); err != nil {
		return "", err
	}
	return cfam.BuildArchive(ctx, u.dir)
}

// cgoUnitBlock is the block at the top of the original: while GO_ANYTHING_ON is
// defined the original functions get another name, and the Go exports take theirs.
func cgoUnitBlock(unit string, m *manifest.Manifest) []byte {
	body := []string{"#ifdef GO_ANYTHING_ON"}
	for _, e := range m.Exports {
		body = append(body, fmt.Sprintf("#define %s __ga_orig_%s", e.Name, e.Name))
	}
	body = append(body, "#endif")
	return renderBlock(unit, "//", body)
}

var (
	makefileNames = []string{"GNUmakefile", "Makefile", "makefile"}
	cmakeTarget   = regexp.MustCompile(`(?is)\badd_(?:executable|library)\s*\(\s*([A-Za-z0-9_.+-]+)([^)]*)\)`)
)

// findBuildFile looks for a Makefile or CMakeLists.txt in the unit's directory,
// then in each parent up to the repo root.
func findBuildFile(repo, unitFile string) (file, kind string) {
	for dir := filepath.Dir(unitFile); ; dir = filepath.Dir(dir) {
		for _, n := range makefileNames {
			if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
				return filepath.Join(dir, n), "make"
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "CMakeLists.txt")); err == nil {
			return filepath.Join(dir, "CMakeLists.txt"), "cmake"
		}
		if dir == repo || len(dir) <= len(repo) {
			return "", ""
		}
	}
}

func linkLibs() string {
	if runtime.GOOS == "linux" {
		return "-lpthread -ldl -lm"
	}
	return "-lpthread"
}

// buildBlock renders the block for the build file: it defines GO_ANYTHING_ON and links the archive.
func buildBlock(kind, file, unitFile, archive, unit string) ([]byte, error) {
	rel, err := filepath.Rel(filepath.Dir(file), archive)
	if err != nil {
		return nil, err
	}
	rel = filepath.ToSlash(rel)
	switch kind {
	case "make":
		return renderBlock(unit, "#", []string{
			"CFLAGS += -DGO_ANYTHING_ON",
			"CXXFLAGS += -DGO_ANYTHING_ON",
			"LDLIBS += " + rel + " " + linkLibs(),
		}), nil
	case "cmake":
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		base := strings.TrimSuffix(filepath.Base(unitFile), filepath.Ext(unitFile))
		var all, mine []string
		for _, m := range cmakeTarget.FindAllStringSubmatch(string(data), -1) {
			if strings.HasPrefix(strings.ToLower(m[0]), "add_library") {
				continue
			}
			all = append(all, m[1])
			if strings.Contains(m[2], base+".") {
				mine = append(mine, m[1])
			}
		}
		targets := mine
		if len(targets) == 0 {
			targets = all
		}
		if len(targets) == 0 {
			return nil, fmt.Errorf("%s has no add_executable to link the archive into: %w", filepath.Base(file), ErrCannotRebind)
		}
		var body []string
		for _, t := range targets {
			body = append(body,
				fmt.Sprintf("target_compile_definitions(%s PRIVATE GO_ANYTHING_ON)", t),
				fmt.Sprintf("target_link_libraries(%s PRIVATE \"${CMAKE_CURRENT_LIST_DIR}/%s\" pthread)", t, rel))
		}
		return renderBlock(unit, "#", body), nil
	}
	return nil, nil
}

func fileMode(p string) fs.FileMode {
	if st, err := os.Stat(p); err == nil {
		return st.Mode().Perm()
	}
	return 0o644
}

// enableCgo is enable for C and C++: build the archive, rename the originals
// under a macro at the top of the unit, and link the archive from the build file.
func enableCgo(ctx context.Context, u *unit, o Options, portSHA, casesHash string, gateErr error, orig []byte) (*Result, error) {
	archive, err := u.writeCgo(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range u.m.Exports {
		if strings.HasPrefix(e.Name, "__ga_") {
			return nil, fmt.Errorf("%s: %w", e.Name, ErrCannotRebind)
		}
	}
	sum := sha256.Sum256(orig)
	unitState := fileState{Path: filepath.ToSlash(u.m.Unit), SHA256Before: hex.EncodeToString(sum[:])}
	files := []fileState{unitState}
	edits := map[string][]byte{u.origPath(): append(cgoUnitBlock(u.name, u.m), orig...)}
	res := &Result{Unit: u.name, Files: []string{unitState.Path}, Forced: gateErr != nil}
	relArchive, rerr := filepath.Rel(u.repo, archive)
	if rerr != nil {
		relArchive = archive
	}
	res.Shim = filepath.ToSlash(relArchive)

	buildFile, kind := findBuildFile(u.repo, u.origPath())
	if buildFile == "" {
		res.Notes = append(res.Notes, fmt.Sprintf("no Makefile or CMakeLists.txt found: compile the unit with -DGO_ANYTHING_ON and link %s %s", res.Shim, linkLibs()))
	} else {
		block, berr := buildBlock(kind, buildFile, u.origPath(), archive, u.name)
		if berr != nil {
			return nil, berr
		}
		data, rerr := os.ReadFile(buildFile)
		if rerr != nil {
			return nil, rerr
		}
		bsum := sha256.Sum256(data)
		relBuild, _ := filepath.Rel(u.repo, buildFile)
		bs := fileState{Path: filepath.ToSlash(relBuild), SHA256Before: hex.EncodeToString(bsum[:])}
		next := append([]byte(nil), data...)
		if len(next) > 0 && next[len(next)-1] != '\n' {
			next = append(next, '\n')
			bs.AddedNewline = true
		}
		edits[buildFile] = append(next, block...)
		files = append(files, bs)
		res.Files = append(res.Files, bs.Path)
		res.Notes = append(res.Notes, "rebuild the original with its own build ("+path.Base(buildFile)+"); GO_ANYTHING_TRACE=1 logs each call that reaches Go")
	}
	// The state goes first: if an edit fails, disable still knows what to restore.
	if err := writeState(u, state{Format: stateFormat, Unit: u.name, Files: files}); err != nil {
		return nil, err
	}
	for file, data := range edits {
		if err := fsutil.WriteFileAtomic(file, data, fileMode(file)); err != nil {
			return nil, err
		}
	}
	if o.Audit != nil {
		detail := fmt.Sprintf("enabled %s through the c-archive %s", strings.Join(res.Files, ", "), res.Shim)
		if gateErr != nil {
			detail = fmt.Sprintf("FORCED past the gate (%s): %s", gateErr, detail)
		}
		if err := o.Audit.Append(audit.Event{Cmd: "enable", Unit: u.name, Pass: true, Detail: detail, PortSHA: portSHA, CasesHash: casesHash}); err != nil {
			return nil, err
		}
	}
	return res, nil
}
