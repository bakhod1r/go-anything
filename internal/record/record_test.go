package record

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
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/langtest"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/secrets"
	"github.com/bakhod1r/go-anything/internal/value"
)

func export(name string, hint string) manifest.Export {
	return manifest.Export{Name: name, File: "src/a.fake", Line: 1, ReturnsHint: "any", Params: []manifest.Param{{Name: "x", Hint: hint, Native: hint}}}
}

// original is the fake language's behavior.
func original(fn string, args []value.V, n int64) langtest.Result {
	switch fn {
	case "double":
		if v, ok := args[0].(value.Int); ok {
			return langtest.OK(value.Int(v * 2))
		}
		return langtest.Err("TypeError", "not an int")
	case "random":
		return langtest.OK(value.Int(n))
	case "unsafe":
		return langtest.Drop("returns a function")
	case "echo":
		return langtest.OK(args[0])
	}
	return langtest.Err("Error", "unknown")
}

type env struct {
	repo, unitDir string
	fake          *langtest.Fake
	reg           *lang.Registry
}

func setup(t *testing.T, exports ...manifest.Export) env {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "a.fake"), []byte("original v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"}, Disc: lang.Discovery{ModuleKind: "py", Exports: exports}, Call: original}
	reg := lang.NewRegistry(f)
	res, err := bridge.Bridge(context.Background(), reg, bridge.Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	return env{repo: repo, unitDir: res.UnitDir, fake: f, reg: reg}
}

func readCases(t *testing.T, unitDir string) []cases.Case {
	t.Helper()
	f, err := os.Open(filepath.Join(unitDir, cases.CasesFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []cases.Case
	for c, err := range cases.Read(f) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func TestRunWritesVerifiableRecording(t *testing.T) {
	t.Parallel()
	e := setup(t, export("double", "any"), export("echo", "string"))
	log := &audit.Log{Path: layout.AuditFile(e.repo), Now: func() time.Time { return time.Unix(0, 0) }, Version: "test"}
	st, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, Audit: log, Messages: true})
	if err != nil {
		t.Fatal(err)
	}
	got := readCases(t, e.unitDir)
	if st.Cases != len(got) || st.Cases == 0 || st.Generated != st.Cases || st.Given != 0 || st.Files != 1 {
		t.Fatalf("stats = %+v, %d cases on disk", st, len(got))
	}
	if got[0].ID != "double-0000" || got[0].Source != cases.SourceGenerated {
		t.Errorf("first case = %+v", got[0])
	}
	var errCases int
	for _, c := range got {
		if c.Result.IsErr() {
			errCases++
		}
	}
	if errCases == 0 {
		t.Error("no error cases recorded")
	}
	fp, _, err := Fingerprint(context.Background(), e.fake, e.repo, "src/a.fake")
	if err != nil {
		t.Fatal(err)
	}
	if _, xerr := cases.Verify(os.DirFS(e.unitDir), fp); xerr != nil {
		t.Fatalf("Verify: %v", xerr)
	}
	m, err := bridge.LoadManifest(e.unitDir)
	if err != nil || !m.Messages {
		t.Errorf("manifest messages flag = %v, %v", m != nil && m.Messages, err)
	}
	var events []audit.Event
	for ev, err := range audit.Read(layout.AuditFile(e.repo)) {
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, ev)
	}
	if len(events) != 1 || events[0].Cmd != "record" || events[0].CasesHash != st.CasesHash || !events[0].Pass {
		t.Errorf("audit = %+v", events)
	}
	// A second run is byte identical.
	before, _ := os.ReadFile(filepath.Join(e.unitDir, cases.CasesFile))
	if _, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir}); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(e.unitDir, cases.CasesFile))
	if !bytes.Equal(before, after) {
		t.Error("two recordings differ")
	}
}

func TestRunDropsNondeterministicCases(t *testing.T) {
	t.Parallel()
	e := setup(t, export("random", "int"), export("double", "int"))
	st, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir})
	if err != nil {
		t.Fatal(err)
	}
	if st.Nondeterministic == 0 {
		t.Errorf("stats = %+v", st)
	}
	for _, c := range readCases(t, e.unitDir) {
		if c.Fn == "random" {
			t.Fatalf("nondeterministic case recorded: %+v", c)
		}
	}
}

func TestRunDropsUnrecordableInputs(t *testing.T) {
	t.Parallel()
	e := setup(t, export("unsafe", "int"), export("double", "int"))
	_, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir})
	if !errors.Is(err, ErrDropped) || !strings.Contains(err.Error(), "returns a function") {
		t.Fatalf("got %v, want ErrDropped", err)
	}
	if _, statErr := os.Stat(filepath.Join(e.unitDir, cases.CasesFile)); statErr == nil {
		t.Error("cases.jsonl written after a refusal")
	}
	st, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, AllowDropped: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if st.Dropped == 0 || len(st.DropReasons) != 1 {
		t.Errorf("stats = %+v", st)
	}
}

func TestRunNothingRecorded(t *testing.T) {
	t.Parallel()
	e := setup(t, export("unsafe", "bool"))
	if _, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, AllowDropped: 100}); !errors.Is(err, ErrNoCases) {
		t.Fatalf("got %v, want ErrNoCases", err)
	}
}

func TestRunGivenInputs(t *testing.T) {
	t.Parallel()
	e := setup(t, export("double", "int"))
	in := filepath.Join(t.TempDir(), "in.jsonl")
	if err := os.WriteFile(in, []byte("{\"fn\":\"double\",\"args\":[21]}\n\n{\"fn\":\"double\",\"args\":[\"s\"]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, InputsFile: in})
	if err != nil {
		t.Fatal(err)
	}
	if st.Given != 2 {
		t.Fatalf("stats = %+v", st)
	}
	var found bool
	for _, c := range readCases(t, e.unitDir) {
		if c.Source == cases.SourceGiven && value.Canonical(c.Args[0]) == "21" && c.Result.OK == value.V(value.Int(42)) {
			found = true
		}
	}
	if !found {
		t.Error("the given case was not recorded as source given")
	}
	for name, body := range map[string]string{
		"unknown fn": `{"fn":"nope","args":[]}`, "bad json": `{`, "missing args": `{"fn":"double"}`,
	} {
		bad := filepath.Join(t.TempDir(), "bad.jsonl")
		if err := os.WriteFile(bad, []byte(body+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, InputsFile: bad}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, InputsFile: filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Error("a missing inputs file was accepted")
	}
}

func TestRunRefusesSecrets(t *testing.T) {
	t.Parallel()
	e := setup(t, export("echo", "string"))
	in := filepath.Join(t.TempDir(), "in.jsonl")
	if err := os.WriteFile(in, []byte(`{"fn":"echo","args":["hunter2hunter2"]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, InputsFile: in, Environ: []string{"API_TOKEN=hunter2hunter2"}})
	if !errors.Is(err, secrets.ErrSecretFound) {
		t.Fatalf("got %v, want ErrSecretFound", err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("the error leaks the secret: %v", err)
	}
	if !strings.Contains(err.Error(), "API_TOKEN") {
		t.Errorf("the error does not name the variable: %v", err)
	}
	for _, f := range []string{cases.CasesFile, cases.RecordedFromFile} {
		if _, err := os.Stat(filepath.Join(e.unitDir, f)); err == nil {
			t.Errorf("%s written after a refusal", f)
		}
	}
}

func TestRunDetectsAChangedOriginal(t *testing.T) {
	t.Parallel()
	e := setup(t, export("double", "int"))
	e.fake.Disc.Exports = []manifest.Export{export("double", "string")}
	if _, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir}); !errors.Is(err, ErrManifestStale) || !strings.Contains(err.Error(), "refresh") {
		t.Fatalf("param changed: %v", err)
	}
	e.fake.Disc.Exports = []manifest.Export{export("other", "int")}
	if _, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir}); !errors.Is(err, ErrManifestStale) {
		t.Fatalf("export gone: %v", err)
	}
	e.fake.Disc.Exports = []manifest.Export{export("double", "int"), export("new", "int")}
	if _, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir}); !errors.Is(err, ErrManifestStale) {
		t.Fatalf("export added: %v", err)
	}
	two := export("double", "int")
	two.Params = append(two.Params, manifest.Param{Name: "y", Hint: "int"})
	e.fake.Disc.Exports = []manifest.Export{two}
	if _, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir}); !errors.Is(err, ErrManifestStale) {
		t.Fatalf("param added: %v", err)
	}
}

func TestRunValidatesOptions(t *testing.T) {
	t.Parallel()
	e := setup(t, export("double", "int"))
	big := 0.01
	if _, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, FloatTolerance: &big}); err == nil {
		t.Error("a large tolerance was accepted without the flag")
	}
	if _, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, FloatTolerance: &big, AllowLarge: true}); err != nil {
		t.Errorf("allowed tolerance refused: %v", err)
	}
	m, _ := bridge.LoadManifest(e.unitDir)
	if m.FloatTolerance == nil || *m.FloatTolerance != 0.01 {
		t.Errorf("tolerance not stored in the manifest: %v", m.FloatTolerance)
	}
	if _, err := Run(context.Background(), e.reg, Options{UnitDir: filepath.Join(t.TempDir(), "none")}); !errors.Is(err, bridge.ErrNotBridged) {
		t.Errorf("not bridged: %v", err)
	}
}

func TestRunCapsCases(t *testing.T) {
	t.Parallel()
	e := setup(t, export("double", "string"))
	st, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, MaxCases: 3})
	if err != nil || st.Cases != 3 {
		t.Fatalf("stats = %+v, %v", st, err)
	}
}

func TestFingerprint(t *testing.T) {
	t.Parallel()
	e := setup(t, export("double", "int"))
	e.fake.Scans = map[string]lang.UnitScan{
		"src/a.fake": {Imports: lang.Imports{Local: []string{"src/b.fake"}}},
		"src/b.fake": {Imports: lang.Imports{Local: []string{"src/c.fake", "src/a.fake"}}},
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(e.repo, "src", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("b.fake", "b\n")
	write("c.fake", "c\n")
	ctx := context.Background()
	fp := func() (string, int) {
		t.Helper()
		s, n, err := Fingerprint(ctx, e.fake, e.repo, "src/a.fake")
		if err != nil {
			t.Fatal(err)
		}
		return s, n
	}
	base, n := fp()
	if n != 3 || len(base) != 16 {
		t.Fatalf("fingerprint %q over %d files", base, n)
	}
	if again, _ := fp(); again != base {
		t.Error("fingerprint is not stable")
	}
	write("c.fake", "c changed\n")
	if changed, _ := fp(); changed == base {
		t.Error("a change in a transitive import did not change the fingerprint")
	}
	write("c.fake", "c\n")
	if same, _ := fp(); same != base {
		t.Error("restoring the file did not restore the fingerprint")
	}
	write("a.fake", "original v1\n// >>> go-anything:u on\ninjected\n// <<< go-anything:u\n")
	write("a.fake", "original v1\n")
	if blockless, _ := fp(); blockless != base {
		t.Error("fingerprint differs after rewriting identical bytes")
	}
	write("a.fake", "original v1\n// >>> go-anything:u on\nshim call\n// <<< go-anything:u\n")
	if withBlock, _ := fp(); withBlock != base {
		t.Error("the enable block counts toward the fingerprint")
	}
	if _, _, err := Fingerprint(ctx, e.fake, e.repo, "src/missing.fake"); err == nil {
		t.Error("a missing unit was fingerprinted")
	}
}

func TestStripBlock(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, in, want string }{
		{"none", "a\nb\n", "a\nb\n"},
		{"one", "a\n// >>> go-anything:u on -- remove\nshim\n// <<< go-anything:u\nb\n", "a\nb\n"},
		{"two", "// >>> go-anything:u on\nx\n// <<< go-anything:u\nm\n# >>> go-anything:v on\ny\n# <<< go-anything:v\n", "m\n"},
		{"unterminated", "a\n// >>> go-anything:u on\nrest\n", "a\n"},
		{"no trailing newline", "a\n// >>> go-anything:u on\nz\n// <<< go-anything:u", "a\n"},
	}
	for _, tc := range tests {
		if got := string(StripBlock([]byte(tc.in))); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRunExcludeSkipsAnExportAndSaysSo(t *testing.T) {
	t.Parallel()
	e := setup(t, export("unsafe", "int"), export("double", "int"))
	if _, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, Exclude: []string{"nope"}}); !errors.Is(err, ErrUnknownExport) {
		t.Fatalf("an unknown name: %v", err)
	}
	st, err := Run(context.Background(), e.reg, Options{UnitDir: e.unitDir, Exclude: []string{"unsafe"}})
	if err != nil {
		t.Fatalf("a recording that excludes the failing export: %v", err)
	}
	if st.Dropped != 0 || st.Cases == 0 {
		t.Errorf("stats = %+v", st)
	}
	for _, c := range readCases(t, e.unitDir) {
		if c.Fn == "unsafe" {
			t.Errorf("an excluded export was recorded: %+v", c)
		}
	}
	data, err := os.ReadFile(filepath.Join(e.unitDir, cases.RecordedFromFile))
	if err != nil || !strings.Contains(string(data), `"excluded"`) || !strings.Contains(string(data), "unsafe") {
		t.Errorf("recorded-from does not name the excluded export:\n%s %v", data, err)
	}
}
