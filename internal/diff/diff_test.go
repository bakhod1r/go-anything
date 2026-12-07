package diff

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/langtest"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/record"
	"github.com/bakhod1r/go-anything/internal/value"
)

func exp(name, hint string) manifest.Export {
	return manifest.Export{Name: name, File: "src/a.fake", Line: 1, ReturnsHint: "any", Params: []manifest.Param{{Name: "x", Hint: hint, Native: hint}}}
}

func original(fn string, args []value.V, _ int64) langtest.Result {
	switch fn {
	case "double":
		if v, ok := args[0].(value.Int); ok {
			return langtest.OK(value.Int(v * 2))
		}
		return langtest.Err("TypeError", "not an int")
	case "scale":
		return langtest.OK(args[0])
	}
	return langtest.Err("Error", "unknown")
}

const goodPort = `package a

import "goanything.local/repo/internal/garuntime"

func Double(x garuntime.Value) (garuntime.Value, error) {
	if i, ok := x.(garuntime.Int); ok {
		return i * 2, nil
	}
	return nil, garuntime.Errorf("TypeError", "not an int")
}

func Scale(x float64) (float64, error) { return x * FACTOR, nil }
`

func portWith(factor string) string { return strings.Replace(goodPort, "FACTOR", factor, 1) }

type fixture struct {
	repo, unitDir string
	fake          *langtest.Fake
	reg           *lang.Registry
}

func setup(t *testing.T, port string) fixture {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "a.fake"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"}, Disc: lang.Discovery{ModuleKind: "py", Exports: []manifest.Export{exp("double", "any"), exp("scale", "float")}}, Call: original}
	reg := lang.NewRegistry(f)
	res, err := bridge.Bridge(context.Background(), reg, bridge.Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	fx := fixture{repo: repo, unitDir: res.UnitDir, fake: f, reg: reg}
	fx.writePort(t, port)
	return fx
}

func (fx fixture) writePort(t *testing.T, src string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(fx.unitDir, "port.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (fx fixture) record(t *testing.T, o record.Options) {
	t.Helper()
	o.UnitDir = fx.unitDir
	if _, err := record.Run(context.Background(), fx.reg, o); err != nil {
		t.Fatal(err)
	}
}

func (fx fixture) diff(t *testing.T, o Options) *Result {
	t.Helper()
	o.UnitDir = fx.unitDir
	res, err := Run(context.Background(), fx.reg, o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestRunGoodPortPasses(t *testing.T) {
	t.Parallel()
	fx := setup(t, portWith("1"))
	fx.record(t, record.Options{})
	log := &audit.Log{Path: layout.AuditFile(fx.repo), Now: func() time.Time { return time.Unix(0, 0) }, Version: "test"}
	res := fx.diff(t, Options{Audit: log, Jobs: 3})
	if !res.Pass || res.Passed != res.Total || res.Total == 0 || len(res.Groups) != 0 || res.Header != "comparison: exact" || res.Stalled {
		t.Fatalf("result = %+v", res)
	}
	if res.MessagesNote == "" {
		t.Error("no note about messages not being compared")
	}
	var events []audit.Event
	for e, err := range audit.Read(layout.AuditFile(fx.repo)) {
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	if len(events) != 1 || events[0].Cmd != "diff" || !events[0].Pass || events[0].PortSHA != res.PortSHA {
		t.Errorf("audit = %+v", events)
	}
	var out bytes.Buffer
	if err := res.WriteText(&out); err != nil || !strings.Contains(out.String(), "passed") || strings.Contains(out.String(), "group") {
		t.Errorf("text = %q, %v", out.String(), err)
	}
	if _, err := json.Marshal(res); err != nil {
		t.Error(err)
	}
}

func TestRunBadPortGroupsMismatches(t *testing.T) {
	t.Parallel()
	fx := setup(t, strings.Replace(portWith("1"), "i * 2", "i * 3", 1))
	fx.record(t, record.Options{})
	res := fx.diff(t, Options{})
	if res.Pass || res.Failed == 0 || len(res.Groups) != 1 {
		t.Fatalf("result = %+v", res)
	}
	g := res.Groups[0]
	if g.Fn != "double" || g.Channel != compare.ChanReturn || len(g.ID) != 6 || g.Count != res.Failed {
		t.Errorf("group = %+v", g)
	}
	var out bytes.Buffer
	if err := res.WriteText(&out); err != nil || !strings.Contains(out.String(), "group "+g.ID) || !strings.Contains(out.String(), "double return") {
		t.Errorf("text = %q, %v", out.String(), err)
	}
	red := fx.diff(t, Options{Redact: true})
	if got := red.Groups[0].First.Context.Expected; !strings.HasPrefix(got, "<") || !strings.Contains(got, "sha256=") {
		t.Errorf("redacted context = %q", got)
	}
}

func TestRunWrongErrorType(t *testing.T) {
	t.Parallel()
	fx := setup(t, strings.Replace(portWith("1"), `"TypeError"`, `"Error"`, 1))
	fx.record(t, record.Options{})
	res := fx.diff(t, Options{})
	if res.Pass || len(res.Groups) != 1 || res.Groups[0].Channel != compare.ChanThrow {
		t.Fatalf("result = %+v", res)
	}
}

func TestRunPanicAndTimeout(t *testing.T) {
	t.Parallel()
	port := strings.Replace(portWith("1"), "return nil, garuntime.Errorf(\"TypeError\", \"not an int\")", "if s, ok := x.(string); ok && s == \"a\" {\n\t\tpanic(\"boom\")\n\t}\n\tif s, ok := x.(string); ok && s == \"Hello World\" {\n\t\tselect {}\n\t}\n\treturn nil, garuntime.Errorf(\"TypeError\", \"not an int\")", 1)
	fx := setup(t, port)
	fx.record(t, record.Options{})
	res := fx.diff(t, Options{Timeout: 3 * time.Second, Jobs: 1})
	channels := map[string]int{}
	for _, g := range res.Groups {
		channels[g.Channel] += g.Count
	}
	if res.Pass || channels[compare.ChanPanic] != 2 || res.Passed != res.Total-2 {
		t.Fatalf("channels = %v, result = %+v", channels, res)
	}
}

func TestRunFloatTolerance(t *testing.T) {
	t.Parallel()
	fx := setup(t, portWith("(1 + 1e-12)"))
	fx.record(t, record.Options{})
	if res := fx.diff(t, Options{}); res.Pass {
		t.Fatalf("exact comparison accepted a 1e-12 difference: %+v", res)
	}
	tol := 1e-9
	fx.record(t, record.Options{FloatTolerance: &tol})
	res := fx.diff(t, Options{})
	if !res.Pass || !strings.HasPrefix(res.Header, "comparison loosened: float tolerance 1e-9") {
		t.Fatalf("result = %+v", res)
	}
	tight := 1e-15
	fx.record(t, record.Options{FloatTolerance: &tight})
	if res := fx.diff(t, Options{}); res.Pass {
		t.Error("a tolerance of 1e-15 accepted a 1e-12 difference")
	}
}

func TestRunRefusesBadRecordings(t *testing.T) {
	t.Parallel()
	fx := setup(t, portWith("1"))
	ctx := context.Background()
	if _, err := Run(ctx, fx.reg, Options{UnitDir: fx.unitDir}); !errors.Is(err, cases.ErrMissing) {
		t.Errorf("not recorded: %v", err)
	}
	fx.record(t, record.Options{})
	if err := os.WriteFile(filepath.Join(fx.repo, "src", "a.fake"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, fx.reg, Options{UnitDir: fx.unitDir}); !errors.Is(err, cases.ErrStale) || !strings.Contains(err.Error(), "record") {
		t.Errorf("stale: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fx.repo, "src", "a.fake"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(fx.unitDir, cases.CasesFile)
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, bytes.Replace(data, []byte(`"ok":`), []byte(`"ok":0,"x":`), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, fx.reg, Options{UnitDir: fx.unitDir}); err == nil {
		t.Error("a tampered recording was accepted")
	}
	if _, err := Run(ctx, fx.reg, Options{UnitDir: filepath.Join(t.TempDir(), "none")}); !errors.Is(err, bridge.ErrNotBridged) {
		t.Errorf("not bridged: %v", err)
	}
}

func TestRunKnownDifferences(t *testing.T) {
	t.Parallel()
	// The port doubles 5 as 11 on purpose; the entry says so.
	port := strings.Replace(portWith("1"), "return i * 2, nil", "if i == 5 {\n\t\t\treturn garuntime.Int(11), nil\n\t\t}\n\t\treturn i * 2, nil", 1)
	fx := setup(t, port)
	in := filepath.Join(t.TempDir(), "in.jsonl")
	if err := os.WriteFile(in, []byte(`{"fn":"double","args":[5]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.record(t, record.Options{InputsFile: in})
	if res := fx.diff(t, Options{}); res.Pass {
		t.Fatal("the planted difference was not found")
	}
	known := filepath.Join(fx.unitDir, KnownDiffsFile)
	if err := os.WriteFile(known, []byte(`{"fn":"double","args":[5],"actual":{"ok":11},"reason":"original is wrong"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := fx.diff(t, Options{})
	if !res.Pass || res.Known != 1 || !strings.Contains(res.Header, "1 known difference") {
		t.Fatalf("result = %+v", res)
	}
	// Once the port matches the original again the entry is stale.
	fx.writePort(t, portWith("1"))
	res = fx.diff(t, Options{})
	if res.Pass || res.Stale != 1 {
		t.Fatalf("stale entry not reported: %+v", res)
	}
	var out bytes.Buffer
	if err := res.WriteText(&out); err != nil || !strings.Contains(out.String(), "stale known differences: 1") {
		t.Errorf("text = %q", out.String())
	}
	if err := os.WriteFile(known, []byte("not json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), fx.reg, Options{UnitDir: fx.unitDir}); err == nil {
		t.Error("a broken known-diffs file was accepted")
	}
}

func TestRunTrendStalls(t *testing.T) {
	t.Parallel()
	fx := setup(t, portWith("1"))
	fx.record(t, record.Options{})
	var last *Result
	// Every edit keeps the same 'wrong' behavior, so nothing improves.
	for i, factor := range []string{"2", "3", "4", "5"} {
		fx.writePort(t, strings.Replace(portWith("1"), "return i * 2, nil", "return i * "+factor+", nil", 1))
		last = fx.diff(t, Options{})
		if i < 3 && last.Stalled {
			t.Fatalf("stalled after %d edits", i+1)
		}
	}
	if !last.Stalled || last.StalledHint != StalledMessage {
		t.Fatalf("result = %+v", last)
	}
	trend, err := ReadTrend(fx.unitDir)
	if err != nil || len(trend) != 4 {
		t.Fatalf("trend = %v, %v", trend, err)
	}
	again := fx.diff(t, Options{}) // same port again: no new entry
	if tr, _ := ReadTrend(fx.unitDir); len(tr) != 4 || !again.Stalled {
		t.Errorf("trend grew to %d, stalled = %v", len(tr), again.Stalled)
	}
	var out bytes.Buffer
	_ = last.WriteText(&out)
	if !strings.Contains(out.String(), StalledMessage) {
		t.Errorf("text lacks the stall message: %q", out.String())
	}
}

func TestStalledTable(t *testing.T) {
	t.Parallel()
	e := func(p ...int) []TrendEntry {
		out := make([]TrendEntry, len(p))
		for i, n := range p {
			out[i] = TrendEntry{PortSHA: string(rune('a' + i)), Passed: n, Total: 10}
		}
		return out
	}
	tests := []struct {
		name string
		in   []TrendEntry
		want bool
	}{
		{"empty", nil, false},
		{"three entries", e(1, 1, 1), false},
		{"flat", e(5, 5, 5, 5), true},
		{"worse", e(5, 4, 3, 2), true},
		{"gain on the last", e(5, 5, 5, 6), false},
		{"gain early", e(5, 6, 5, 5), false},
		{"old gain forgotten", e(1, 5, 5, 5, 5), true},
		{"a passing run is never stalled", e(10, 10, 10, 10), false},
		{"a pass after a plateau", e(5, 5, 5, 10), false},
	}
	for _, tc := range tests {
		if got := Stalled(tc.in); got != tc.want {
			t.Errorf("%s: Stalled = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestPortSHAIgnoresGeneratedAndTestFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("port.go", "a")
	base, err := PortSHA(dir)
	if err != nil || len(base) != 12 {
		t.Fatalf("PortSHA = %q, %v", base, err)
	}
	write("dispatch_gen.go", "x")
	write("port_test.go", "y")
	write("notes.txt", "z")
	if got, _ := PortSHA(dir); got != base {
		t.Error("generated, test or non-go files changed the sha")
	}
	write("extra_port.go", "b")
	if got, _ := PortSHA(dir); got == base {
		t.Error("an extra port file did not change the sha")
	}
	if _, err := PortSHA(filepath.Join(dir, "none")); err == nil {
		t.Error("a missing dir was hashed")
	}
}

func TestNoBuildNeedsAWorker(t *testing.T) {
	t.Parallel()
	fx := setup(t, portWith("1"))
	fx.record(t, record.Options{})
	if _, err := Run(context.Background(), fx.reg, Options{UnitDir: fx.unitDir, NoBuild: true}); err == nil {
		t.Fatal("a missing worker binary was accepted")
	}
	if _, err := bridge.Build(context.Background(), fx.unitDir); err != nil {
		t.Fatal(err)
	}
	if res := fx.diff(t, Options{NoBuild: true}); !res.Pass {
		t.Errorf("result = %+v", res)
	}
}

func TestBuildFailureSurfaces(t *testing.T) {
	t.Parallel()
	fx := setup(t, "package a\n\nfunc broken( {\n")
	fx.record(t, record.Options{})
	if _, err := Run(context.Background(), fx.reg, Options{UnitDir: fx.unitDir}); !errors.Is(err, bridge.ErrBuild) {
		t.Fatalf("got %v, want ErrBuild", err)
	}
}

func TestRecordTrendSamePortNewResultReplacesLast(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if _, err := recordTrend(dir, TrendEntry{PortSHA: "p1", Passed: 505, Total: 505}); err != nil {
		t.Fatal(err)
	}
	// Same port, bigger recording: the last entry must reflect the new diff.
	got, err := recordTrend(dir, TrendEntry{PortSHA: "p1", Passed: 509, Total: 509})
	if err != nil || len(got) != 1 || got[0].Passed != 509 || got[0].Total != 509 {
		t.Fatalf("returned = %v, %v", got, err)
	}
	disk, err := ReadTrend(dir)
	if err != nil || len(disk) != 1 || disk[0].Total != 509 {
		t.Fatalf("on disk = %v, %v", disk, err)
	}
}
