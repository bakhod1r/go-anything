package node

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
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

// nodeOptions appends flags to NODE_OPTIONS.
func nodeOptions(environ []string, flags ...string) string {
	cur := strings.TrimSpace(script.Getenv(environ, "NODE_OPTIONS"))
	return strings.TrimSpace(cur + " " + strings.Join(flags, " "))
}

func quote(p string) string {
	if strings.ContainsAny(p, " \t\"") {
		return `"` + strings.ReplaceAll(p, `"`, `\"`) + `"`
	}
	return p
}

// capture runs cmd with a preload that records the calls made to the unit's exports.
func capture(ctx context.Context, x script.Exec, repo string, m *manifest.Manifest, cmd []string, out string) error {
	tmp, err := os.MkdirTemp("", "go-anything-capture-*")
	if err != nil {
		return fmt.Errorf("capture: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	files := map[string][]byte{"driver.mjs": x.Driver, "capture.mjs": drivers.NodeCapture(), "capture_hooks.mjs": drivers.NodeCaptureHooks()}
	for name, data := range files {
		if err := fsutil.WriteFileAtomic(filepath.Join(tmp, name), data, 0o644); err != nil {
			return err
		}
	}
	unit := filepath.Join(repo, filepath.FromSlash(m.Unit))
	if resolved, err := filepath.EvalSymlinks(unit); err == nil {
		unit = resolved
	}
	preload := (&url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(tmp, "capture.mjs"))}).String()
	env := script.SetEnv(x.Environ,
		"NODE_OPTIONS="+nodeOptions(x.Environ, "--import="+quote(preload)),
		"GO_ANYTHING_CAPTURE_CHILD=1",
		"GO_ANYTHING_CAPTURE_UNIT="+unit,
		"GO_ANYTHING_CAPTURE_EXPORTS="+strings.Join(script.ExportNames(m), ","),
		"GO_ANYTHING_CAPTURE_OUT="+out,
	)
	if err := fsutil.WriteFileAtomic(out, nil, 0o644); err != nil {
		return err
	}
	return script.RunHook(ctx, repo, env, cmd)
}

type cpuProfile struct {
	Nodes []struct {
		ID        int   `json:"id"`
		Children  []int `json:"children"`
		CallFrame struct {
			FunctionName string `json:"functionName"`
			URL          string `json:"url"`
			LineNumber   int    `json:"lineNumber"`
		} `json:"callFrame"`
	} `json:"nodes"`
	Samples    []int `json:"samples"`
	TimeDeltas []int `json:"timeDeltas"`
}

type coverage struct {
	Result []struct {
		URL       string `json:"url"`
		Functions []struct {
			FunctionName string `json:"functionName"`
			Ranges       []struct {
				Count int64 `json:"count"`
			} `json:"ranges"`
		} `json:"functions"`
	} `json:"result"`
}

type fnKey struct{ file, name string }

// profile runs cmd under the V8 sampling profiler and precise call counts.
func profile(ctx context.Context, x script.Exec, repo string, cmd []string) ([]lang.ProfileEntry, error) {
	tmp, err := os.MkdirTemp("", "go-anything-profile-*")
	if err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	profDir, covDir := filepath.Join(tmp, "prof"), filepath.Join(tmp, "cov")
	for _, d := range []string{profDir, covDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, fmt.Errorf("profile: %w", err)
		}
	}
	env := script.SetEnv(x.Environ,
		"NODE_OPTIONS="+nodeOptions(x.Environ, "--cpu-prof", "--cpu-prof-interval=100", "--cpu-prof-dir="+quote(profDir)),
		"NODE_V8_COVERAGE="+covDir,
	)
	if err := script.RunHook(ctx, repo, env, cmd); err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	acc := map[fnKey]*lang.ProfileEntry{}
	get := func(file, name string, line int) *lang.ProfileEntry {
		k := fnKey{file, name}
		e := acc[k]
		if e == nil {
			e = &lang.ProfileEntry{File: file, Func: name, Line: line}
			acc[k] = e
		}
		return e
	}
	rel := func(rawURL string) (string, bool) { return repoFile(repo, rawURL) }

	profs, _ := fs.Glob(os.DirFS(profDir), "*.cpuprofile")
	for _, f := range profs {
		data, err := os.ReadFile(filepath.Join(profDir, f))
		if err != nil {
			return nil, fmt.Errorf("profile: %w", err)
		}
		var cp cpuProfile
		if err := json.Unmarshal(data, &cp); err != nil {
			return nil, fmt.Errorf("profile: read %s: %w", f, err)
		}
		addCPU(&cp, rel, get)
	}
	covs, _ := fs.Glob(os.DirFS(covDir), "coverage-*.json")
	for _, f := range covs {
		data, err := os.ReadFile(filepath.Join(covDir, f))
		if err != nil {
			return nil, fmt.Errorf("profile: %w", err)
		}
		var cv coverage
		if err := json.Unmarshal(data, &cv); err != nil {
			return nil, fmt.Errorf("profile: read %s: %w", f, err)
		}
		for _, r := range cv.Result {
			file, ok := rel(r.URL)
			if !ok {
				continue
			}
			for _, fn := range r.Functions {
				if fn.FunctionName == "" || len(fn.Ranges) == 0 || fn.Ranges[0].Count == 0 {
					continue
				}
				get(file, fn.FunctionName, 0).Calls += fn.Ranges[0].Count
			}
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

// repoFile maps a script URL to a repo-relative path. Files outside repo and
// files under node_modules are not ours to port.
func repoFile(repo, rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "file" {
		return "", false
	}
	root := repo
	if resolved, lerr := filepath.EvalSymlinks(repo); lerr == nil {
		root = resolved
	}
	rel, err := filepath.Rel(root, filepath.FromSlash(u.Path))
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if strings.Contains("/"+rel, "/node_modules/") {
		return "", false
	}
	return rel, true
}

// addCPU folds one .cpuprofile into the totals: self time to the function on
// top of each sample, total time to every distinct function on its stack.
func addCPU(cp *cpuProfile, rel func(string) (string, bool), get func(file, name string, line int) *lang.ProfileEntry) {
	index := make(map[int]int, len(cp.Nodes))
	parent := make([]int, len(cp.Nodes))
	for i := range cp.Nodes {
		index[cp.Nodes[i].ID] = i
		parent[i] = -1
	}
	for i := range cp.Nodes {
		for _, c := range cp.Nodes[i].Children {
			if ci, ok := index[c]; ok {
				parent[ci] = i
			}
		}
	}
	for s, id := range cp.Samples {
		i, ok := index[id]
		if !ok || s >= len(cp.TimeDeltas) {
			continue
		}
		ns := int64(cp.TimeDeltas[s]) * 1000
		if ns < 0 {
			continue
		}
		seen := map[fnKey]bool{}
		for at, top := i, true; at >= 0; at, top = parent[at], false {
			cf := cp.Nodes[at].CallFrame
			if cf.FunctionName == "" {
				continue
			}
			file, ok := rel(cf.URL)
			if !ok {
				continue
			}
			k := fnKey{file, cf.FunctionName}
			if top {
				get(file, cf.FunctionName, cf.LineNumber+1).SelfNS += ns
			}
			if !seen[k] {
				seen[k] = true
				e := get(file, cf.FunctionName, cf.LineNumber+1)
				e.TotalNS += ns
				if e.Line == 0 {
					e.Line = cf.LineNumber + 1
				}
			}
		}
	}
}
