package python

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/drivers"
	"github.com/bakhod1r/go-anything/internal/lang/script"
	"github.com/bakhod1r/go-anything/internal/manifest"
)

// prependPath puts dir in front of PYTHONPATH.
func prependPath(environ []string, dir string) string {
	if cur := script.Getenv(environ, "PYTHONPATH"); cur != "" {
		return dir + string(os.PathListSeparator) + cur
	}
	return dir
}

// capture runs cmd with a sitecustomize that records the calls made to the unit's exports.
func capture(ctx context.Context, x script.Exec, repo string, m *manifest.Manifest, cmd []string, out string) error {
	tmp, err := os.MkdirTemp("", "go-anything-capture-*")
	if err != nil {
		return fmt.Errorf("capture: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	site := filepath.Join(tmp, "site")
	if err := os.MkdirAll(site, 0o755); err != nil {
		return fmt.Errorf("capture: %w", err)
	}
	driver := filepath.Join(tmp, "driver.py")
	if err := fsutil.WriteFileAtomic(driver, x.Driver, 0o644); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(site, "sitecustomize.py"), drivers.PythonCapture(), 0o644); err != nil {
		return err
	}
	unit := filepath.Join(repo, filepath.FromSlash(m.Unit))
	env := script.SetEnv(x.Environ,
		"PYTHONPATH="+prependPath(x.Environ, site),
		"GO_ANYTHING_DRIVER="+driver,
		"GO_ANYTHING_CAPTURE_UNIT="+unit,
		"GO_ANYTHING_CAPTURE_EXPORTS="+strings.Join(script.ExportNames(m), ","),
		"GO_ANYTHING_CAPTURE_OUT="+out,
	)
	if err := fsutil.WriteFileAtomic(out, nil, 0o644); err != nil {
		return err
	}
	return script.RunHook(ctx, repo, env, cmd)
}

// profile runs cmd under cProfile through a sitecustomize hook.
func profile(ctx context.Context, x script.Exec, repo string, cmd []string) ([]lang.ProfileEntry, error) {
	tmp, err := os.MkdirTemp("", "go-anything-profile-*")
	if err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	site := filepath.Join(tmp, "site")
	if err := os.MkdirAll(site, 0o755); err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(site, "sitecustomize.py"), drivers.PythonProfile(), 0o644); err != nil {
		return nil, err
	}
	outBase := filepath.Join(tmp, "stats")
	env := script.SetEnv(x.Environ, "PYTHONPATH="+prependPath(x.Environ, site), "GO_ANYTHING_PROFILE_OUT="+outBase)
	if err := script.RunHook(ctx, repo, env, cmd); err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	roots := []string{repo}
	if resolved, lerr := filepath.EvalSymlinks(repo); lerr == nil && resolved != repo {
		roots = append(roots, resolved)
	}
	type key struct{ file, name string }
	acc := map[key]*lang.ProfileEntry{}
	parts, _ := fs.Glob(os.DirFS(tmp), "stats.*")
	for _, f := range parts {
		data, err := os.ReadFile(filepath.Join(tmp, f))
		if err != nil {
			return nil, fmt.Errorf("profile: %w", err)
		}
		var rows [][]json.RawMessage
		if err := json.Unmarshal(data, &rows); err != nil {
			return nil, fmt.Errorf("profile: read %s: %w", f, err)
		}
		for _, r := range rows {
			if len(r) != 6 {
				continue
			}
			var (
				file, name string
				line       int
				calls      int64
				self, tot  float64
			)
			if json.Unmarshal(r[0], &file) != nil || json.Unmarshal(r[1], &line) != nil || json.Unmarshal(r[2], &name) != nil ||
				json.Unmarshal(r[3], &calls) != nil || json.Unmarshal(r[4], &self) != nil || json.Unmarshal(r[5], &tot) != nil {
				continue
			}
			rel, ok := relToAny(roots, file)
			if !ok || strings.HasPrefix(name, "<") {
				continue
			}
			rel = filepath.ToSlash(rel)
			if strings.Contains("/"+rel, "/site-packages/") || strings.Contains("/"+rel, "/.venv/") || strings.Contains("/"+rel, "/venv/") {
				continue
			}
			k := key{rel, name}
			e := acc[k]
			if e == nil {
				e = &lang.ProfileEntry{File: rel, Func: name, Line: line}
				acc[k] = e
			}
			e.Calls += calls
			e.SelfNS += int64(self * 1e9)
			e.TotalNS += int64(tot * 1e9)
		}
	}
	out := make([]lang.ProfileEntry, 0, len(acc))
	for _, e := range acc {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Func < out[j].Func
	})
	return out, nil
}

// relToAny returns file relative to the first root that contains it.
func relToAny(roots []string, file string) (string, bool) {
	for _, root := range roots {
		if rel, err := filepath.Rel(root, file); err == nil && filepath.IsLocal(rel) {
			return rel, true
		}
	}
	return "", false
}
