package selftest

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/gate"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/langtest"
)

// TestAssetsMatchTestdata keeps the embedded copies equal to the repo's testdata.
func TestAssetsMatchTestdata(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"fixtures", "ports"} {
		root := filepath.Join("..", "..", "testdata", dir)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), "__") || strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(filepath.Join("..", "..", "testdata"), path)
			want, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			got, err := fs.ReadFile(assetsFS, "testdata/"+filepath.ToSlash(rel))
			if err != nil {
				t.Errorf("%s is not embedded: run `make assets`", rel)
				return nil
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s differs from testdata: run `make assets`", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestDefaultTargetsHavePortsAndTests(t *testing.T) {
	t.Parallel()
	for _, tg := range DefaultTargets() {
		for _, f := range append([]string{"good.go", "good_test.go"}, portFiles(tg)...) {
			if _, err := fs.ReadFile(assetsFS, "testdata/ports/"+tg.Fixture+"/"+f); err != nil {
				t.Errorf("%s: %v", tg.Fixture, err)
			}
		}
		if _, err := fs.ReadFile(assetsFS, "testdata/fixtures/"+tg.Fixture+"/"+tg.Unit); err != nil {
			t.Errorf("%s: %v", tg.Fixture, err)
		}
	}
}

func portFiles(t Target) []string {
	var out []string
	for _, p := range t.Ports {
		out = append(out, p.File)
	}
	return out
}

func TestPlantsCoverEveryCheck(t *testing.T) {
	t.Parallel()
	covered := map[string]bool{}
	for _, p := range Plants() {
		for _, c := range p.Expect {
			covered[c] = true
		}
	}
	for _, p := range DefaultTargets()[0].Ports {
		for _, c := range p.Expect {
			covered[c] = true
		}
	}
	for _, name := range gate.CheckNames() {
		if name == gate.CheckOverflow {
			continue // needs a language with fixed-width integers; gate tests plant it with a fake C unit
		}
		if !covered[name] {
			t.Errorf("no plant makes the %q check fail", name)
		}
	}
}

func TestRunSkipsMissingRuntimes(t *testing.T) {
	t.Parallel()
	missing := &langtest.Fake{LangID: lang.JS, RuntimeErr: errors.Join(lang.ErrRuntimeMissing, errors.New("js units need node on PATH"))}
	reg := lang.NewRegistry(missing)
	rep, err := Run(context.Background(), reg, Options{Targets: DefaultTargets()[:1], LookPath: func(string) (string, error) { return "/usr/bin/go", nil }})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK || len(rep.Rows) != 0 || len(rep.Skipped) != 1 || rep.Skipped[0].Lang != "js" || !strings.Contains(rep.Skipped[0].Reason, "node") {
		t.Fatalf("report = %+v", rep)
	}
	var out bytes.Buffer
	if err := rep.WriteText(&out); err != nil || !strings.Contains(out.String(), "skipped js: ") || !strings.Contains(out.String(), "selftest: ok") {
		t.Errorf("text = %q, %v", out.String(), err)
	}

	if _, err := Run(context.Background(), reg, Options{LookPath: func(string) (string, error) { return "", os.ErrNotExist }}); !errors.Is(err, lang.ErrRuntimeMissing) {
		t.Errorf("a missing go tool = %v", err)
	}
	if _, err := Run(context.Background(), reg, Options{Lang: "zz", LookPath: func(string) (string, error) { return "/usr/bin/go", nil }}); err == nil {
		t.Error("a language without a fixture was accepted")
	}
}

func TestWriteTextMarksWrongRows(t *testing.T) {
	t.Parallel()
	rep := &Report{Rows: []Row{
		{Lang: "js", Plant: "good port", OK: true},
		{Lang: "js", Plant: "stub left", Got: []string{"stubs"}, OK: true},
		{Lang: "js", Plant: "vet", Got: []string{"tests", "vet"}, Detail: "expected exactly these checks to fail"},
	}}
	var out bytes.Buffer
	if err := rep.WriteText(&out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"passes", "refused", "WRONG", "selftest: FAILED"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("text lacks %q:\n%s", want, out.String())
		}
	}
}
