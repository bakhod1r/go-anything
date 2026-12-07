package bench

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/langtest"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/record"
	"github.com/bakhod1r/go-anything/internal/value"
)

func TestJudge(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		orig, goNS   float64
		want         string
		wantRatio    float64
		wantAdviceIs bool
	}{
		{"much faster", 1000, 100, Faster, 10, false},
		{"just faster", 1100, 1000, Faster, 1.1, false},
		{"same", 1000, 1000, Same, 1, true},
		{"slightly slower is the same", 1000, 1100, Same, 0.909, true},
		{"slower", 1000, 5000, Slower, 0.2, true},
		{"nothing measured", 0, 0, Same, 0, true},
	}
	for _, tc := range tests {
		got, ratio, advice := Judge(tc.orig, tc.goNS)
		if got != tc.want || (advice != "") != tc.wantAdviceIs || ratio < tc.wantRatio-0.01 || ratio > tc.wantRatio+0.01 {
			t.Errorf("%s: Judge = %q, %.3f, %q", tc.name, got, ratio, advice)
		}
	}
}

type benchLang struct {
	*langtest.Fake
	stats lang.BenchStats
}

func (b benchLang) Bench(_ context.Context, _, _ string, _ *manifest.Manifest, casesFile, shim string, passes int) (lang.BenchStats, error) {
	if _, err := os.Stat(casesFile); err != nil {
		return lang.BenchStats{}, err
	}
	if _, err := os.Stat(shim); err != nil {
		return lang.BenchStats{}, err
	}
	s := b.stats
	s.Passes = passes
	return s, nil
}

const port = `package a

import "goanything.local/repo/internal/garuntime"

// Double ports double.
func Double(x garuntime.Value) (garuntime.Value, error) {
	if i, ok := x.(garuntime.Int); ok {
		return i * 2, nil
	}
	return nil, garuntime.Errorf("TypeError", "not an int")
}
`

func setup(t *testing.T, stats lang.BenchStats) (string, *lang.Registry, *audit.Log) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "a.fake"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	exp := manifest.Export{Name: "double", File: "src/a.fake", Line: 1, ReturnsHint: "any", Params: []manifest.Param{{Name: "x", Hint: "any", Native: "any"}}}
	f := &langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"}, Disc: lang.Discovery{ModuleKind: "py", Exports: []manifest.Export{exp}},
		Call: func(_ string, args []value.V, _ int64) langtest.Result {
			if v, ok := args[0].(value.Int); ok {
				return langtest.OK(value.Int(v * 2))
			}
			return langtest.Err("TypeError", "not an int")
		}}
	reg := lang.NewRegistry(benchLang{Fake: f, stats: stats})
	res, err := bridge.Bridge(context.Background(), reg, bridge.Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(res.UnitDir, "port.go"), []byte(port), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := record.Run(context.Background(), reg, record.Options{UnitDir: res.UnitDir}); err != nil {
		t.Fatal(err)
	}
	return res.UnitDir, reg, &audit.Log{Path: layout.AuditFile(repo), Now: func() time.Time { return time.Unix(0, 0) }, Version: "test"}
}

func TestRun(t *testing.T) {
	t.Parallel()
	unitDir, reg, log := setup(t, lang.BenchStats{Calls: 40, OriginalNS: 40 * 3 * 1000, ShimNS: 40 * 3 * 20000})
	res, err := Run(context.Background(), reg, Options{UnitDir: unitDir, Audit: log})
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdict != Slower || res.Passes != DefaultPasses || res.WorkerNS <= 0 || res.Advice == "" || !strings.Contains(res.SummaryString, "20µs/call") || !strings.Contains(res.SummaryString, "slower") {
		t.Errorf("result = %+v", res)
	}
	got, ok, err := Read(unitDir)
	if err != nil || !ok || got.Verdict != Slower || got.Unit != "src_a" {
		t.Errorf("Read = %+v, %v, %v", got, ok, err)
	}
	var out bytes.Buffer
	if err := res.WriteText(&out); err != nil || !strings.Contains(out.String(), "verdict: slower (20.0x)") || !strings.Contains(out.String(), "advice:") {
		t.Errorf("text = %q, %v", out.String(), err)
	}
	var events int
	for e, err := range audit.Read(layout.AuditFile(filepath.Dir(filepath.Dir(unitDir)))) {
		if err != nil {
			t.Fatal(err)
		}
		if e.Cmd == "bench" && e.Pass {
			events++
		}
	}
	if events != 1 {
		t.Errorf("%d bench events", events)
	}
}

func TestRunFaster(t *testing.T) {
	t.Parallel()
	unitDir, reg, _ := setup(t, lang.BenchStats{Calls: 10, OriginalNS: 10 * 3 * 9000, ShimNS: 10 * 3 * 3000})
	res, err := Run(context.Background(), reg, Options{UnitDir: unitDir, Passes: 3})
	if err != nil || res.Verdict != Faster {
		t.Fatalf("result = %+v, %v", res, err)
	}
	var out bytes.Buffer
	if err := res.WriteText(&out); err != nil || !strings.Contains(out.String(), "verdict: faster (3.0x)") || strings.Contains(out.String(), "advice") {
		t.Errorf("text = %q, %v", out.String(), err)
	}
}

func TestRunErrors(t *testing.T) {
	t.Parallel()
	unitDir, _, _ := setup(t, lang.BenchStats{Calls: 1, OriginalNS: 1, ShimNS: 1})
	// The fake itself cannot bench.
	plain := lang.NewRegistry(&langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"}})
	if _, err := Run(context.Background(), plain, Options{UnitDir: unitDir}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("plain language = %v", err)
	}
	// A stale recording is refused before anything is timed.
	repo := filepath.Dir(filepath.Dir(unitDir))
	if err := os.WriteFile(filepath.Join(repo, "src", "a.fake"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := lang.NewRegistry(benchLang{Fake: &langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"}}})
	if _, err := Run(context.Background(), reg, Options{UnitDir: unitDir}); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Errorf("stale recording = %v", err)
	}
	if _, ok, err := Read(t.TempDir()); ok || err != nil {
		t.Errorf("Read of an empty dir = %v, %v", ok, err)
	}
}
