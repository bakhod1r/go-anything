package gate_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/gate"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/langtest"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/record"
	"github.com/bakhod1r/go-anything/internal/selftest"
	"github.com/bakhod1r/go-anything/internal/value"
)

const goodPort = `package a

import "goanything.local/repo/internal/garuntime"

// Double ports double.
func Double(x garuntime.Value) (garuntime.Value, error) {
	if i, ok := x.(garuntime.Int); ok {
		return i * 2, nil
	}
	return nil, garuntime.Errorf("TypeError", "not an int")
}

// Echo ports echo.
func Echo(x string) (string, error) { return x, nil }
`

const goodTests = `package a

import (
	"testing"

	"goanything.local/repo/internal/garuntime"
)

func TestDouble(t *testing.T) {
	got, err := Double(garuntime.Int(4))
	if err != nil || got != garuntime.Int(8) {
		t.Errorf("Double = %v, %v", got, err)
	}
	if _, err := Double("x"); err == nil {
		t.Error("a string was doubled")
	}
}

func TestEcho(t *testing.T) {
	got, err := Echo("once more")
	if err != nil || got != "once more" {
		t.Errorf("Echo = %q, %v", got, err)
	}
}

func TestEchoEmpty(t *testing.T) {
	if got, _ := Echo(""); got != "" {
		t.Errorf("Echo = %q", got)
	}
}
`

func original(fn string, args []value.V, _ int64) langtest.Result {
	switch fn {
	case "double":
		if v, ok := args[0].(value.Int); ok {
			return langtest.OK(value.Int(v * 2))
		}
		return langtest.Err("TypeError", "not an int")
	case "echo":
		return langtest.OK(args[0])
	}
	return langtest.Err("Error", "unknown")
}

type fixture struct {
	unit *selftest.Unit
	reg  *lang.Registry
	log  *audit.Log
}

func setup(t *testing.T) fixture {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := filepath.Join(repo, "src", "a.fake")
	if err := os.WriteFile(orig, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	double := manifest.Export{Name: "double", File: "src/a.fake", Line: 1, ReturnsHint: "any",
		Params: []manifest.Param{{Name: "x", Hint: "any", Native: "any"}}, Throws: []manifest.Throw{{Type: "TypeError", Line: 2}}}
	echo := manifest.Export{Name: "echo", File: "src/a.fake", Line: 5, ReturnsHint: "string",
		Params: []manifest.Param{{Name: "x", Hint: "string", Native: "string"}}}
	f := &langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"}, Disc: lang.Discovery{ModuleKind: "py", Exports: []manifest.Export{double, echo}}, Call: original}
	reg := lang.NewRegistry(f)
	res, err := bridge.Bridge(context.Background(), reg, bridge.Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	if _, rerr := record.Run(context.Background(), reg, record.Options{UnitDir: res.UnitDir}); rerr != nil {
		t.Fatal(rerr)
	}
	m, err := bridge.LoadManifest(res.UnitDir)
	if err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{"port.go": goodPort, "port_test.go": goodTests} {
		if err := os.WriteFile(filepath.Join(res.UnitDir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return fixture{
		unit: &selftest.Unit{Dir: res.UnitDir, Repo: repo, Orig: orig, Manifest: m}, reg: reg,
		log: &audit.Log{Path: layout.AuditFile(repo), Now: func() time.Time { return time.Unix(0, 0) }, Version: "test"},
	}
}

func (fx fixture) gate(t *testing.T, o gate.Options) *gate.Outcome {
	t.Helper()
	o.UnitDir = fx.unit.Dir
	o.Audit = fx.log
	o.LookPath = func(string) (string, error) { return "", os.ErrNotExist } // no staticcheck: keep runs identical everywhere
	out, err := gate.Run(context.Background(), fx.reg, o)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGoodPortPasses(t *testing.T) {
	t.Parallel()
	fx := setup(t)
	out := fx.gate(t, gate.Options{})
	if !out.Pass || len(out.Checks) != len(gate.CheckNames()) || len(out.Failed()) != 0 {
		var b bytes.Buffer
		_ = out.WriteText(&b)
		t.Fatalf("good port did not pass:\n%s", b.String())
	}
	for i, name := range gate.CheckNames() {
		if out.Checks[i].Name != name {
			t.Errorf("check %d is %q, want %q", i, out.Checks[i].Name, name)
		}
	}
	st, ok, err := gate.ReadState(fx.unit.Dir)
	if err != nil || !ok || st.Tests != 3 || st.Asserts != 4 || st.PortSHA != out.PortSHA || st.CasesHash != out.CasesHash {
		t.Errorf("state = %+v, %v, %v; outcome = %+v", st, ok, err, out)
	}
	var events []audit.Event
	for e, err := range audit.Read(layout.AuditFile(fx.unit.Repo)) {
		if err != nil {
			t.Fatal(err)
		}
		if e.Cmd == "gate" {
			events = append(events, e)
		}
	}
	if len(events) != 1 || !events[0].Pass || events[0].PortSHA != out.PortSHA || events[0].CasesHash != out.CasesHash {
		t.Errorf("audit = %+v", events)
	}
	var text bytes.Buffer
	if err := out.WriteText(&text); err != nil || !strings.Contains(text.String(), "gate src_a: PASS") {
		t.Errorf("text = %q, %v", text.String(), err)
	}
	if _, err := json.Marshal(out); err != nil {
		t.Error(err)
	}
}

func TestPlants(t *testing.T) {
	t.Parallel()
	for _, p := range selftest.Plants() {
		t.Run(p.Name, func(t *testing.T) {
			t.Parallel()
			fx := setup(t)
			if out := fx.gate(t, gate.Options{}); !out.Pass {
				t.Fatalf("baseline failed: %v", out.Failed())
			}
			if err := p.Apply(fx.unit); err != nil {
				t.Fatal(err)
			}
			o := gate.Options{}
			if p.Opts != nil {
				p.Opts(&o)
			}
			out := fx.gate(t, o)
			got := out.Failed()
			want := slices.Clone(p.Expect)
			slices.Sort(got)
			slices.Sort(want)
			if out.Pass || !slices.Equal(got, want) {
				var b bytes.Buffer
				_ = out.WriteText(&b)
				t.Fatalf("failed checks = %v, want %v\n%s", got, want, b.String())
			}
			if st, ok, _ := gate.ReadState(fx.unit.Dir); !ok || st.PortSHA == "" {
				t.Errorf("a failing gate must leave the last passing state alone: %+v %v", st, ok)
			}
		})
	}
}

func TestLooseningFlags(t *testing.T) {
	t.Parallel()
	fx := setup(t)
	if out := fx.gate(t, gate.Options{}); !out.Pass {
		t.Fatalf("baseline failed: %v", out.Failed())
	}
	if err := os.WriteFile(filepath.Join(fx.unit.Dir, "port_test.go"), []byte("package a\n\nimport \"testing\"\n\nfunc TestOnly(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := fx.gate(t, gate.Options{}); out.Pass || !slices.Equal(out.Failed(), []string{gate.CheckTests}) {
		t.Fatalf("a smaller suite passed: %v", out.Failed())
	}
	out := fx.gate(t, gate.Options{AcceptSmallerTests: true, AcceptDropped: 3, AcceptKnownDiffs: true})
	if !out.Pass || out.Loosening != "gate loosened: --accept-known-diffs, --accept-dropped 3, --accept-smaller-tests" {
		t.Errorf("loosened = %q, pass %v, failed %v", out.Loosening, out.Pass, out.Failed())
	}
}

func TestKnownDiffsNeedAcceptance(t *testing.T) {
	t.Parallel()
	fx := setup(t)
	if out := fx.gate(t, gate.Options{}); !out.Pass {
		t.Fatalf("baseline failed: %v", out.Failed())
	}
	// The port deliberately differs for one recorded input.
	data, err := os.ReadFile(filepath.Join(fx.unit.Dir, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var arg string
	for _, line := range strings.Split(string(data), "\n") {
		c, uerr := cases.Unmarshal([]byte(line))
		if uerr != nil || c.Fn != "echo" {
			continue
		}
		if s, ok := c.Args[0].(value.String); ok && s != "" && s != "once more" {
			arg = string(s)
			break
		}
	}
	if arg == "" {
		t.Fatal("no usable echo case")
	}
	port := strings.Replace(goodPort, "func Echo(x string) (string, error) { return x, nil }",
		"func Echo(x string) (string, error) {\n\tif x == "+strconv.Quote(arg)+" {\n\t\treturn \"changed\", nil\n\t}\n\treturn x, nil\n}", 1)
	if werr := os.WriteFile(filepath.Join(fx.unit.Dir, "port.go"), []byte(port), 0o644); werr != nil {
		t.Fatal(werr)
	}
	if out := fx.gate(t, gate.Options{}); out.Pass || !slices.Equal(out.Failed(), []string{gate.CheckBehavior}) {
		t.Fatalf("a changed port passed: %v", out.Failed())
	}
	argJSON, err := json.Marshal(arg)
	if err != nil {
		t.Fatal(err)
	}
	known := `{"fn":"echo","args":[` + string(argJSON) + `],"actual":{"ok":"changed"},"reason":"the port renames this text"}` + "\n"
	if err := os.WriteFile(filepath.Join(fx.unit.Dir, "known-diffs.jsonl"), []byte(known), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := fx.gate(t, gate.Options{}); out.Pass || !slices.Equal(out.Failed(), []string{gate.CheckKnown}) {
		t.Fatalf("known differences passed without acceptance: %v", out.Failed())
	}
	if out := fx.gate(t, gate.Options{AcceptKnownDiffs: true}); !out.Pass {
		t.Fatalf("accepted known differences failed: %v", out.Failed())
	}
}

func TestOverflowChecksWidths(t *testing.T) {
	t.Parallel()
	fx := setup(t)
	m, err := bridge.LoadManifest(fx.unit.Dir)
	if err != nil {
		t.Fatal(err)
	}
	// A fake C unit: the original's int32_t parameter must stay int32 in the port.
	m.Lang = "c"
	m.Exports[1].Params[0] = manifest.Param{Name: "x", Hint: "int", Native: "int32_t"}
	data, err := manifest.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if werr := os.WriteFile(filepath.Join(fx.unit.Dir, manifest.File), data, 0o644); werr != nil {
		t.Fatal(werr)
	}
	f := &langtest.Fake{LangID: "c", Extensions: []string{".fake"}, Disc: lang.Discovery{Exports: m.Exports}, Call: original}
	out, err := gate.Run(context.Background(), lang.NewRegistry(f), gate.Options{UnitDir: fx.unit.Dir, LookPath: func(string) (string, error) { return "", os.ErrNotExist }})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := out.Check(gate.CheckOverflow)
	if c.OK || !strings.Contains(c.Detail, "needs int32") {
		t.Errorf("overflow check = %+v", c)
	}
}

func TestRunErrors(t *testing.T) {
	t.Parallel()
	if _, err := gate.Run(context.Background(), lang.NewRegistry(), gate.Options{UnitDir: t.TempDir()}); err == nil {
		t.Error("an unbridged directory passed")
	}
}

func TestDroppedFixHintIsAccurate(t *testing.T) {
	t.Parallel()
	h := gate.DroppedFix(4)
	for _, want := range []string{"--pin-clock pins the clock only", "Math.random", "--accept-dropped 4", "owner"} {
		if !strings.Contains(h, want) {
			t.Errorf("hint %q lacks %q", h, want)
		}
	}
	if strings.Contains(h, "record with --pin-clock,") {
		t.Errorf("hint still promises --pin-clock fixes it: %q", h)
	}
}
