package record

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/langtest"
	"github.com/bakhod1r/go-anything/internal/manifest"
)

// capturing is a fake language that can also watch a test command.
type capturing struct {
	*langtest.Fake
	lines  string // what the "test command" called
	err    error
	gotCmd []string
}

func (c *capturing) Capture(_ context.Context, _ string, _ *manifest.Manifest, cmd []string, out string) error {
	c.gotCmd = cmd
	if c.err != nil {
		return c.err
	}
	return os.WriteFile(out, []byte(c.lines), 0o644)
}

func TestFromTestsAddsCasesWithSourceTests(t *testing.T) {
	t.Parallel()
	e := setup(t, export("double", "any"), export("echo", "string"))
	c := &capturing{Fake: e.fake, lines: strings.Join([]string{
		`{"fn":"double","args":[21]}`,
		`{"fn":"double","args":[21]}`, // twice: one case
		`{"fn":"echo","args":["from a test"]}`,
		`{"fn":"missing","args":[1]}`,         // not an export
		`{"fn":"double","args":[1,2,3` + "\n", // a torn line is skipped
	}, "\n") + "\n"}
	reg := lang.NewRegistry(c)
	st, err := Run(context.Background(), reg, Options{UnitDir: e.unitDir, FromTests: []string{"node", "--test"}})
	if err != nil {
		t.Fatal(err)
	}
	if st.Tests != 2 || strings.Join(c.gotCmd, " ") != "node --test" {
		t.Fatalf("stats = %+v, command %v", st, c.gotCmd)
	}
	var fromTests []cases.Case
	for _, cs := range readCases(t, e.unitDir) {
		if cs.Source == cases.SourceTests {
			fromTests = append(fromTests, cs)
		}
	}
	if len(fromTests) != 2 {
		t.Fatalf("%d cases with source tests: %+v", len(fromTests), fromTests)
	}
	// Recording again with the same tests is byte-identical.
	before, _ := os.ReadFile(e.unitDir + "/" + cases.CasesFile)
	if _, err := Run(context.Background(), reg, Options{UnitDir: e.unitDir, FromTests: []string{"node", "--test"}}); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(e.unitDir + "/" + cases.CasesFile); string(after) != string(before) {
		t.Error("two recordings with tests differ")
	}
}

func TestFromTestsSkipsInputsTheGeneratorAlreadyHas(t *testing.T) {
	t.Parallel()
	e := setup(t, export("echo", "string"))
	c := &capturing{Fake: e.fake, lines: `{"fn":"echo","args":["Hello World"]}` + "\n"}
	_, err := Run(context.Background(), lang.NewRegistry(c), Options{UnitDir: e.unitDir, FromTests: []string{"t"}})
	if !errors.Is(err, ErrNoTestCalls) {
		t.Errorf("err = %v, want ErrNoTestCalls (the only call is already generated)", err)
	}
}

func TestFromTestsRefusals(t *testing.T) {
	t.Parallel()
	e := setup(t, export("double", "any"))
	ctx := context.Background()

	if _, err := Run(ctx, e.reg, Options{UnitDir: e.unitDir, FromTests: []string{"t"}}); !errors.Is(err, lang.ErrUnsupported) {
		t.Errorf("a language that cannot capture: %v", err)
	}
	none := &capturing{Fake: e.fake}
	if _, err := Run(ctx, lang.NewRegistry(none), Options{UnitDir: e.unitDir, FromTests: []string{"t"}}); !errors.Is(err, ErrNoTestCalls) {
		t.Errorf("no calls: %v", err)
	}
	boom := errors.New("tests failed")
	failing := &capturing{Fake: e.fake, err: boom}
	if _, err := Run(ctx, lang.NewRegistry(failing), Options{UnitDir: e.unitDir, FromTests: []string{"t"}}); !errors.Is(err, boom) {
		t.Errorf("capture error: %v", err)
	}
}

func TestFromTestsCapsPerExport(t *testing.T) {
	t.Parallel()
	e := setup(t, export("double", "any"))
	var b strings.Builder
	for i := 1000; i < 1010; i++ {
		b.WriteString(`{"fn":"double","args":[` + strings.Repeat("1", 1) + string(rune('0'+i%10)) + string(rune('0'+i/10%10)) + `]}` + "\n")
	}
	c := &capturing{Fake: e.fake, lines: b.String()}
	st, err := Run(context.Background(), lang.NewRegistry(c), Options{UnitDir: e.unitDir, FromTests: []string{"t"}, MaxCases: 3})
	if err != nil {
		t.Fatal(err)
	}
	if st.Tests != 3 {
		t.Errorf("Tests = %d, want 3", st.Tests)
	}
}
