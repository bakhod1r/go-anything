package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestParseCaseLine(t *testing.T) {
	t.Parallel()
	c, err := parseCaseLine(`count "a b.txt" --x`)
	if err != nil || len(c.Args) != 3 || c.Args[1] != "a b.txt" {
		t.Errorf("plain line: %+v, %v", c, err)
	}
	c, err = parseCaseLine(`{"args":["hello"],"stdin":"in","env":{"A":"1"}}`)
	if err != nil || c.Args[0] != "hello" || c.Stdin != "in" || c.Env["A"] != "1" {
		t.Errorf("json line: %+v, %v", c, err)
	}
	if _, err := parseCaseLine(`{bad`); err == nil {
		t.Error("bad JSON was accepted")
	}
}

func TestDifferences(t *testing.T) {
	t.Parallel()
	cli := Case{Kind: KindCLI, Stdout: "a\n", Files: map[string]FileState{"f": {Text: "x"}}}
	tests := []struct {
		name      string
		want, got Case
		diffs     int
	}{
		{"same", cli, cli, 0},
		{"exit", cli, Case{Kind: KindCLI, Stdout: "a\n", Exit: 1, Files: cli.Files}, 1},
		{"stdout", cli, Case{Kind: KindCLI, Stdout: "b\n", Files: cli.Files}, 1},
		{"missing file", cli, Case{Kind: KindCLI, Stdout: "a\n"}, 1},
		{"json body as values", Case{Kind: KindHTTP, Status: 200, Body: map[string]any{"a": 1.0, "b": 2.0}},
			Case{Kind: KindHTTP, Status: 200, Body: map[string]any{"b": 2.0, "a": 1.0}}, 0},
		{"status and effects", Case{Kind: KindHTTP, Status: 200, Effects: []Effect{{Kind: "http"}}}, Case{Kind: KindHTTP, Status: 500}, 2},
	}
	for _, tc := range tests {
		if got := Differences(tc.want, tc.got); len(got) != tc.diffs {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

func TestSplitTemplate(t *testing.T) {
	t.Parallel()
	tokens, types, err := splitTemplate([]string{"slug", "{}", "{int}"})
	if err != nil || strings.Join(tokens, " ") != "slug {} {}" || strings.Join(types, " ") != "string int" {
		t.Errorf("tokens %v types %v err %v", tokens, types, err)
	}
	if _, _, err := splitTemplate([]string{"{nope}"}); err == nil {
		t.Error("a bad placeholder was accepted")
	}
}

func TestEffectEnvMap(t *testing.T) {
	t.Parallel()
	m, err := effectEnvMap([]string{"A=http-url", "B=smtp-host"})
	if err != nil || m["A"] != "http-url" || m["B"] != "smtp-host" {
		t.Errorf("%v %v", m, err)
	}
	if _, err := effectEnvMap([]string{"A=ftp"}); err == nil {
		t.Error("a bad kind was accepted")
	}
}

func TestReadWireMissingIsEmpty(t *testing.T) {
	t.Parallel()
	w, err := ReadWire(t.TempDir())
	if err != nil || len(w.CLI) != 0 || len(w.HTTP) != 0 {
		t.Errorf("%+v, %v", w, err)
	}
}

func TestWriteCasesReplacesAndShrinks(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	three := []Case{{Format: CaseFormat, Kind: KindCLI, Stdout: "a"}, {Format: CaseFormat, Kind: KindCLI, Stdout: "b"}, {Format: CaseFormat, Kind: KindCLI, Stdout: "c"}}
	if err := writeCases(repo, three); err != nil {
		t.Fatal(err)
	}
	if err := writeCases(repo, three[:1]); err != nil {
		t.Fatal(err)
	}
	ids, cs, err := ReadCases(repo)
	if err != nil || len(ids) != 1 || cs[0].Stdout != "a" {
		t.Errorf("ids %v cases %+v err %v, want exactly the new recording", ids, cs, err)
	}
}

func TestABuildThatFailsLeavesNoWireTable(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	if err := writeJSONFile(ConfigPath(repo), &Config{Format: ConfigFormat, Kind: KindCLI, Cmd: []string{"true"}}); err != nil {
		t.Fatal(err)
	}
	wf := &WireFile{Format: WireFormat, CLI: []CLIRoute{{ID: "x", Unit: "ghost", Fn: "f", Argv: []string{"x"}, Stdout: "{result}"}}, HTTP: []HTTPRoute{}}
	if _, err := buildWith(context.Background(), repo, wf, false); !errors.Is(err, ErrBuild) {
		t.Fatalf("build of a table that names a missing unit: %v", err)
	}
	if _, err := os.Stat(WirePath(repo)); err == nil {
		t.Error("a wire table exists after a failed build")
	}
}
