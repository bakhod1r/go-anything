package report

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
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

func setup(t *testing.T) (string, *audit.Log) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "a.fake"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	exp := manifest.Export{Name: "double", File: "src/a.fake", Line: 1, ReturnsHint: "any", Params: []manifest.Param{{Name: "x", Hint: "any", Native: "any"}}}
	f := &langtest.Fake{LangID: lang.PY, Extensions: []string{".fake"},
		Disc: lang.Discovery{ModuleKind: "py", Exports: []manifest.Export{exp}, Kept: []manifest.Kept{{Name: "onTick", Reason: "takes a callback <cb> & more"}}},
		Call: func(_ string, args []value.V, _ int64) langtest.Result {
			if v, ok := args[0].(value.Int); ok {
				return langtest.OK(value.Int(v * 2))
			}
			return langtest.Err("TypeError", "not an int")
		}}
	reg := lang.NewRegistry(f)
	res, err := bridge.Bridge(context.Background(), reg, bridge.Options{Repo: repo, Unit: "src/a.fake"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := record.Run(context.Background(), reg, record.Options{UnitDir: res.UnitDir}); err != nil {
		t.Fatal(err)
	}
	return res.UnitDir, &audit.Log{Path: layout.AuditFile(repo), Now: func() time.Time { return time.Unix(0, 0) }, Version: "test"}
}

func TestRunWritesValidFiles(t *testing.T) {
	t.Parallel()
	unitDir, log := setup(t)
	if err := log.Append(audit.Event{Cmd: "gate", Unit: "src_a", Pass: false, Detail: "15/16 checks passed; failed: tests"}); err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), Options{UnitDir: unitDir, Audit: log})
	if err != nil {
		t.Fatal(err)
	}
	md, err := os.ReadFile(res.Markdown)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Report: src_a", "Original `src/a.fake` (py)", "- Last gate: fail (15/16 checks passed; failed: tests)", "| `double` | `Double` |", "- Enabled: no", "onTick: takes a callback"} {
		if !strings.Contains(string(md), want) {
			t.Errorf("REPORT.md lacks %q:\n%s", want, md)
		}
	}
	card, err := os.ReadFile(res.Card)
	if err != nil {
		t.Fatal(err)
	}
	dec := xml.NewDecoder(strings.NewReader(string(card)))
	for {
		if _, terr := dec.Token(); terr != nil {
			if !errors.Is(terr, io.EOF) {
				t.Fatalf("card.svg is not valid XML: %v\n%s", terr, card)
			}
			break
		}
	}
	if !strings.Contains(string(card), "<svg") || !strings.Contains(string(card), "gate: fail") || !strings.Contains(string(card), "#cf222e") {
		t.Errorf("card = %s", card)
	}
	again, err := Run(context.Background(), Options{UnitDir: unitDir})
	if err != nil {
		t.Fatal(err)
	}
	if md2, _ := os.ReadFile(again.Markdown); string(md2) != string(md) {
		t.Error("two reports of the same unit differ")
	}
}

func TestEscapingAndClipping(t *testing.T) {
	t.Parallel()
	if got := esc(`a<b>&"c"`); strings.ContainsAny(got, "<>") || !strings.Contains(got, "&amp;") {
		t.Errorf("esc = %q", got)
	}
	if got := clip(strings.Repeat("é", 50), 10); len([]rune(got)) != 10 || !strings.HasSuffix(got, "...") {
		t.Errorf("clip = %q", got)
	}
	if got := clip("short", 10); got != "short" {
		t.Errorf("clip = %q", got)
	}
}

func TestRunNeedsABridgedUnit(t *testing.T) {
	t.Parallel()
	if _, err := Run(context.Background(), Options{UnitDir: t.TempDir()}); !errors.Is(err, bridge.ErrNotBridged) {
		t.Errorf("err = %v", err)
	}
}
