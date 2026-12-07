package ruby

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

// rubyOpt appends -r<file> to RUBYOPT.
func rubyOpt(environ []string, file string) string {
	cur := strings.TrimSpace(script.Getenv(environ, "RUBYOPT"))
	return strings.TrimSpace(cur + " -r" + file)
}

// capture runs cmd with a -r preload that records the calls made to the unit's exports.
func capture(ctx context.Context, x script.Exec, repo string, m *manifest.Manifest, cmd []string, out string) error {
	tmp, err := os.MkdirTemp("", "go-anything-capture-*")
	if err != nil {
		return fmt.Errorf("capture: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	for name, data := range map[string][]byte{"driver.rb": x.Driver, "capture.rb": drivers.RubyCapture()} {
		if err := fsutil.WriteFileAtomic(filepath.Join(tmp, name), data, 0o644); err != nil {
			return err
		}
	}
	env := script.SetEnv(x.Environ,
		"RUBYOPT="+rubyOpt(x.Environ, filepath.Join(tmp, "capture.rb")),
		"GO_ANYTHING_CAPTURE_CHILD=1",
		"GO_ANYTHING_CAPTURE_UNIT="+filepath.Join(repo, filepath.FromSlash(m.Unit)),
		"GO_ANYTHING_CAPTURE_EXPORTS="+strings.Join(script.ExportNames(m), ","),
		"GO_ANYTHING_CAPTURE_OUT="+out,
	)
	if err := fsutil.WriteFileAtomic(out, nil, 0o644); err != nil {
		return err
	}
	return script.RunHook(ctx, repo, env, cmd)
}

// profile runs cmd with a TracePoint profiler loaded through RUBYOPT.
func profile(ctx context.Context, x script.Exec, repo string, cmd []string) ([]lang.ProfileEntry, error) {
	tmp, err := os.MkdirTemp("", "go-anything-profile-*")
	if err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	hook := filepath.Join(tmp, "profile.rb")
	if err := fsutil.WriteFileAtomic(hook, drivers.RubyProfile(), 0o644); err != nil {
		return nil, err
	}
	env := script.SetEnv(x.Environ,
		"RUBYOPT="+rubyOpt(x.Environ, hook),
		"GO_ANYTHING_PROFILE_ROOT="+repo,
		"GO_ANYTHING_PROFILE_OUT="+filepath.Join(tmp, "stats"),
	)
	if err := script.RunHook(ctx, repo, env, cmd); err != nil {
		return nil, fmt.Errorf("profile: %w", err)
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
			var (
				file, name string
				line       int
				calls      int64
				self, tot  int64
			)
			if len(r) != 6 || json.Unmarshal(r[0], &file) != nil || json.Unmarshal(r[1], &line) != nil || json.Unmarshal(r[2], &name) != nil ||
				json.Unmarshal(r[3], &calls) != nil || json.Unmarshal(r[4], &self) != nil || json.Unmarshal(r[5], &tot) != nil {
				continue
			}
			k := key{filepath.ToSlash(file), name}
			e := acc[k]
			if e == nil {
				e = &lang.ProfileEntry{File: k.file, Func: name, Line: line}
				acc[k] = e
			}
			e.Calls += calls
			e.SelfNS += self
			e.TotalNS += tot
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
