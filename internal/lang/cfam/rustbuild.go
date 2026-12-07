package cfam

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/process"
)

//go:embed rsrc/ga_runtime.rs
var rustRuntime []byte

// RustRuntime returns the source of the harness runtime, which the subprocess bridge also includes.
func RustRuntime() []byte { return rustRuntime }

// crateInfo says where the unit's crate is and how the harness reaches the unit.
type crateInfo struct {
	dir     string // the directory of Cargo.toml
	name    string // the package name as written in Cargo.toml
	ident   string // the name as Rust code writes it
	modPath string // the module path of the unit inside the crate, "" for the crate root
	lib     bool   // the crate has a library target the harness can depend on
}

var (
	pkgNameRE = regexp.MustCompile(`(?ms)^\[package\][^\[]*?^\s*name\s*=\s*"([^"]+)"`)
)

// findCrate looks for the Cargo.toml above the unit, up to the repo root.
func findCrate(repo, unitAbs string) (crateInfo, bool) {
	for dir := filepath.Dir(unitAbs); ; dir = filepath.Dir(dir) {
		data, err := os.ReadFile(filepath.Join(dir, "Cargo.toml"))
		if err == nil {
			ci := crateInfo{dir: dir}
			if m := pkgNameRE.FindSubmatch(data); m != nil {
				ci.name = string(m[1])
				ci.ident = strings.ReplaceAll(ci.name, "-", "_")
			}
			_, lerr := os.Stat(filepath.Join(dir, "src", "lib.rs"))
			ci.lib = ci.name != "" && lerr == nil
			rel, rerr := filepath.Rel(filepath.Join(dir, "src"), unitAbs)
			if rerr == nil && filepath.IsLocal(rel) {
				rel = strings.TrimSuffix(filepath.ToSlash(rel), ".rs")
				rel = strings.TrimSuffix(rel, "/mod")
				if rel == "lib" {
					rel = ""
				}
				ci.modPath = strings.ReplaceAll(rel, "/", "::")
			} else {
				ci.lib = false // the unit is not under src/
			}
			return ci, true
		}
		if dir == repo || len(dir) <= len(repo) {
			return crateInfo{}, false
		}
	}
}

// harnessUses is the `use` line that brings the unit's functions in as module `unit`.
func (ci crateInfo) harnessUses(unitAbs string) string {
	if !ci.lib {
		return fmt.Sprintf("#[path = %q]\nmod unit_src;\nuse unit_src as unit;", filepath.ToSlash(unitAbs))
	}
	if ci.modPath == "" {
		return fmt.Sprintf("use %s as unit;", ci.ident)
	}
	return fmt.Sprintf("use %s::%s as unit;", ci.ident, ci.modPath)
}

// typesUse is the `use` line for the bridge in the harness: the unit's types (the error enum).
func (ci crateInfo) typesUse() string {
	if !ci.lib {
		return "use super::unit_src::*;"
	}
	if ci.modPath == "" {
		return fmt.Sprintf("use %s::*;", ci.ident)
	}
	return fmt.Sprintf("use %s::%s::*;", ci.ident, ci.modPath)
}

// buildRust compiles the harness crate. With archive set it is the variant
// whose `unit` is the Go bridge, linked with the c-archive, for bench.
func (p *Plugin) buildRust(ctx context.Context, repo, dir string, m *manifest.Manifest, archive string) (string, error) {
	cargo, err := p.Runtime()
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
	unitAbs, err := fsutil.Resolve(repo, m.Unit)
	if err != nil {
		return "", err
	}
	ci, ok := findCrate(repo, unitAbs)
	if archive != "" {
		dir += "_go"
	}
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		return "", err
	}
	manifestText := "[package]\nname = \"ga_harness\"\nversion = \"0.0.0\"\nedition = \"2021\"\n\n[workspace]\n\n[profile.release]\nopt-level = 1\noverflow-checks = false\ndebug-assertions = false\npanic = \"unwind\"\n"
	if ok && ci.lib {
		manifestText = strings.Replace(manifestText, "\n[workspace]", fmt.Sprintf("\n[dependencies]\n%s = { package = %q, path = %q }\n\n[workspace]", ci.ident, ci.name, filepath.ToSlash(ci.dir)), 1)
	}
	uses := ci.harnessUses(unitAbs)
	files := map[string][]byte{"Cargo.toml": []byte(manifestText), "src/ga_runtime.rs": rustRuntime}
	if archive != "" {
		if !ci.lib {
			return "", fmt.Errorf("bench through the Go bridge needs the unit to be in a library crate: %w", lang.ErrUnsupported)
		}
		bridge, berr := rsBridge(funcs, ci.typesUse(), "cgo", filepath.Base(filepath.Dir(dir)), "")
		if berr != nil {
			return "", berr
		}
		files["src/ga_bridge.rs"] = []byte(bridge)
		files["build.rs"] = []byte(archiveBuildRS(archive))
		uses = "#[allow(unused_imports, unused_mut, unused_unsafe, dead_code)]\nmod ga_bridge;\nuse ga_bridge as unit;"
	}
	files["src/main.rs"] = []byte(rustMain(funcs, uses))
	for name, data := range files {
		if werr := fsutil.WriteFileAtomic(filepath.Join(dir, name), data, 0o644); werr != nil {
			return "", werr
		}
	}
	res, rerr := process.Run(ctx, process.Spec{
		Name: cargo, Args: []string{"build", "--release", "--quiet", "--manifest-path", filepath.Join(dir, "Cargo.toml")},
		Dir: repo, Env: append(p.runEnv(repo), "CARGO_TARGET_DIR="+filepath.Join(dir, "target"), "CARGO_TERM_COLOR=never"), Timeout: 20 * time.Minute,
	})
	if rerr != nil {
		var ee *process.ExitError
		if errors.As(rerr, &ee) {
			lines := strings.Split(strings.TrimSpace(ee.Stderr), "\n")
			if len(lines) > 30 {
				lines = lines[:30]
			}
			return "", fmt.Errorf("the harness did not compile: %w: %s", lang.ErrDriver, strings.Join(lines, "\n"))
		}
		return "", rerr
	}
	_ = res
	return filepath.Join(dir, "target", "release", "ga_harness"), nil
}

// archiveBuildRS is the build script that links the c-archive into a crate.
func archiveBuildRS(archive string) string {
	lib := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(archive), "lib"), ".a")
	extra := "pthread"
	if runtime.GOOS == "linux" {
		extra = "pthread\");\n    println!(\"cargo:rustc-link-lib=dl\");\n    println!(\"cargo:rustc-link-lib=m"
	}
	return fmt.Sprintf("fn main() {\n    println!(\"cargo:rustc-link-search=native=%s\");\n    println!(\"cargo:rustc-link-lib=static=%s\");\n    println!(\"cargo:rustc-link-lib=%s\");\n    println!(\"cargo:rerun-if-changed=%s\");\n}\n",
		filepath.ToSlash(filepath.Dir(archive)), lib, extra, filepath.ToSlash(archive))
}
