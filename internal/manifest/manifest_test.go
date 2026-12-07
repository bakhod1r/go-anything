package manifest

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/goldentest"
)

// planExample is the manifest from PLAN.md section 3.1, made complete.
const planExample = `{
  "format": "go-anything/manifest@1",
  "repo": "../..",
  "unit": "src/slug.ts",
  "lang": "js",
  "module_kind": "esm",
  "package": "slug",
  "end_state": "replace",
  "build": {"cmd": "", "classpath": [], "sources": [], "cflags": [], "project": ""},
  "exports": [{"name": "slugify", "go_name": "Slugify", "owner": "", "file": "src/slug.ts", "line": 3,
     "params": [{"name": "s", "hint": "string", "native": "string", "optional": false, "default": null, "out": false}],
     "returns_hint": "string", "throws": [{"type": "TypeError", "line": 9}],
     "mutates": [], "prints": false, "async": false}],
  "kept": [{"name": "onTick", "reason": "takes a callback"}],
  "messages": false, "float_tolerance": null, "ignore_key_order": false, "pin_clock": false,
  "tool_version": "0.1.0"
}`

func TestParsePlanExample(t *testing.T) {
	t.Parallel()
	m, err := Parse([]byte(planExample))
	if err != nil {
		t.Fatal(err)
	}
	if m.Package != "slug" || len(m.Exports) != 1 || m.Exports[0].Throws[0].Type != "TypeError" || m.FloatTolerance != nil {
		t.Fatalf("parsed: %+v", m)
	}
	if got := m.ExportNames(); len(got) != 1 || got[0] != "slugify" {
		t.Fatalf("ExportNames = %v", got)
	}
	if got := m.ThrowTypes(); len(got) != 1 || got[0] != "TypeError" {
		t.Fatalf("ThrowTypes = %v", got)
	}
	if e, ok := m.Export("slugify"); !ok || e.GoName != "Slugify" {
		t.Fatalf("Export lookup: %+v %v", e, ok)
	}
	if _, ok := m.Export("nope"); ok {
		t.Fatal("Export(nope) should miss")
	}
}

func TestMarshalIsStable(t *testing.T) {
	t.Parallel()
	m, err := Parse([]byte(planExample))
	if err != nil {
		t.Fatal(err)
	}
	a, err := Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := Parse(a)
	if err != nil {
		t.Fatalf("own output does not parse: %v", err)
	}
	b, err := Marshal(m2)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("marshal not stable:\n%s\n%s", a, b)
	}
	if !bytes.HasSuffix(a, []byte("}\n")) {
		t.Fatal("manifest should end with a newline")
	}
}

func TestMarshalFillsDefaults(t *testing.T) {
	t.Parallel()
	m := &Manifest{Repo: "..", Unit: "a.py", Lang: "py", Package: "a", EndState: "replace",
		Exports: []Export{{Name: "f", GoName: "F", Params: []Param{{Name: "x"}}}}}
	b, err := Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"format": "go-anything/manifest@1"`, `"default": null`, `"classpath": []`, `"kept": []`, `"throws": []`, `"mutates": []`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("output lacks %s:\n%s", want, b)
		}
	}
	if m.Format != "" {
		t.Error("Marshal must not modify its argument")
	}
}

func TestParseRejects(t *testing.T) {
	t.Parallel()
	sub := func(from, to string) string { return strings.Replace(planExample, from, to, 1) }
	tests := []struct {
		name, in string
		want     error
	}{
		{"future format", sub("manifest@1", "manifest@2"), ErrUnsupportedVersion},
		{"no format", sub(`"format": "go-anything/manifest@1",`, ""), ErrUnsupportedVersion},
		{"not json", `{`, nil},
		{"unknown field", sub(`"repo"`, `"surprise": 1, "repo"`), ErrInvalid},
		{"unit escapes", sub(`src/slug.ts"`, `../x.ts"`), ErrInvalid},
		{"absolute unit", sub(`"unit": "src/slug.ts"`, `"unit": "/etc/x"`), ErrInvalid},
		{"bad lang", sub(`"lang": "js"`, `"lang": "go"`), ErrInvalid},
		{"bad package", sub(`"slug"`, `"1slug"`), ErrInvalid},
		{"bad end state", sub(`"replace"`, `"yolo"`), ErrInvalid},
		{"tolerance out of range", sub(`"float_tolerance": null`, `"float_tolerance": 1`), ErrInvalid},
		{"negative tolerance", sub(`"float_tolerance": null`, `"float_tolerance": -0.1`), ErrInvalid},
		{"unexported go_name", sub(`"Slugify"`, `"slugify"`), ErrInvalid},
		{"export file escapes", sub(`"file": "src/slug.ts"`, `"file": "../../x"`), ErrInvalid},
		{"bad default", sub(`"default": null`, `"default": {"$t":"zzz"}`), ErrInvalid},
		{"empty param name", sub(`"name": "s"`, `"name": ""`), ErrInvalid},
		{"throw without type", sub(`"type": "TypeError"`, `"type": ""`), ErrInvalid},
		{"kept without reason", sub(`"takes a callback"`, `""`), ErrInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse([]byte(tc.in))
			if err == nil {
				t.Fatal("want error")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestDuplicateExports(t *testing.T) {
	t.Parallel()
	base := Manifest{Format: Format, Repo: "..", Unit: "a.py", Lang: "py", Package: "a", EndState: "replace"}
	dupName := base
	dupName.Exports = []Export{{Name: "f", GoName: "F"}, {Name: "f", GoName: "G"}}
	dupGo := base
	dupGo.Exports = []Export{{Name: "f", GoName: "F"}, {Name: "g", GoName: "F"}}
	sameNameOtherOwner := base
	sameNameOtherOwner.Exports = []Export{{Name: "f", Owner: "A", GoName: "AF"}, {Name: "f", Owner: "B", GoName: "BF"}}
	for name, m := range map[string]Manifest{"same name": dupName, "same go_name": dupGo} {
		if err := m.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if err := sameNameOtherOwner.Validate(); err != nil {
		t.Errorf("same method name on two owners is fine: %v", err)
	}
	if got := sameNameOtherOwner.ExportNames(); got[0] != "A.f" || got[1] != "B.f" {
		t.Errorf("ExportNames = %v", got)
	}
}

func TestMarshalRejectsInvalid(t *testing.T) {
	t.Parallel()
	if _, err := Marshal(&Manifest{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(planExample)
	f.Add(`{"format":"go-anything/manifest@1"}`)
	f.Fuzz(func(t *testing.T, in string) {
		m, err := Parse([]byte(in))
		if err != nil {
			return
		}
		b, err := Marshal(m)
		if err != nil {
			t.Fatalf("parsed manifest does not marshal: %v", err)
		}
		if _, err := Parse(b); err != nil {
			t.Fatalf("own output does not parse: %v\n%s", err, b)
		}
	})
}

func TestGoldenManifest(t *testing.T) {
	t.Parallel()
	m, err := Parse([]byte(planExample))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	goldentest.Check(t, "manifest.json", b)
}
