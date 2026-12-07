package enable

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/manifest"
)

func TestLoadRejectsRepoEscape(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, repo string
		wantErr    bool
	}{
		{"canonical", "../..", false},
		{"escape", "../../../etc", true},
		{"sibling", "..", true},
		{"self", ".", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := setup(t, []byte("def double(x): return x\n"))
			mp := filepath.Join(fx.unitDir, manifest.File)
			data, err := os.ReadFile(mp)
			if err != nil {
				t.Fatal(err)
			}
			data = []byte(strings.Replace(string(data), `"repo": "../.."`, `"repo": "`+tc.repo+`"`, 1))
			if werr := os.WriteFile(mp, data, 0o644); werr != nil {
				t.Fatal(werr)
			}
			_, err = load(fx.unitDir)
			if (err != nil) != tc.wantErr {
				t.Fatalf("load err = %v, want error %v", err, tc.wantErr)
			}
			if tc.wantErr && !errors.Is(err, ErrBadRepo) {
				t.Errorf("err = %v, want ErrBadRepo", err)
			}
		})
	}
}

func TestWriteShimQuotesPaths(t *testing.T) {
	t.Parallel()
	tests := []struct {
		lang, file string
		want       string
	}{
		{"py", "shim.py", `"a\"b\\c"`},
		{"js", "shim.mjs", `"a\"b\\c"`},
		{"rb", "go_anything.rb", `'a"b\\c'`},
		{"php", "GoAnything.php", `'a"b\\c'`},
		{"cs", "GoAnything.cs", `"a\"b\\c"`},
		{"java", "goanything/GoAnything.java", `"a\"b\\c"`},
	}
	for _, tc := range tests {
		t.Run(tc.lang, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), `a"b\c`)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			u := &unit{dir: dir, name: `a"b\c`, m: &manifest.Manifest{Lang: tc.lang}}
			path, err := u.writeShim(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			s := string(got)
			if strings.Contains(s, "__GA_UNIT") {
				t.Error("placeholder left in shim")
			}
			if !strings.Contains(s, tc.want) {
				t.Errorf("shim lacks literal %s", tc.want)
			}
			if tc.lang == "cs" || tc.lang == "java" {
				if !strings.Contains(s, `"`+strings.ReplaceAll(strings.ReplaceAll(filepath.ToSlash(dir), `\`, `\\`), `"`, `\"`)+`"`) {
					t.Error("unit dir not encoded")
				}
			}
		})
	}
}
