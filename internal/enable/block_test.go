package enable

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStripUnitBlockUnterminated(t *testing.T) {
	t.Parallel()
	good := string(renderBlock("u", "//", []string{"x = 1;"}))
	tests := []struct {
		name    string
		in      string
		want    string
		found   bool
		wantErr bool
	}{
		{"none", "a\nb\n", "a\nb\n", false, false},
		{"closed", "a\n" + good + "b\n", "a\nb\n", true, false},
		{"missing end", "a\n" + "// " + beginLine("u") + "\nx\nrest of file\n", "", true, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, found, err := stripUnitBlock([]byte(tc.in), "u")
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if found != tc.found || string(got) != tc.want {
				t.Errorf("got %q %v, want %q %v", got, found, tc.want, tc.found)
			}
		})
	}
}

func TestDisableRefusesAnUnterminatedBlock(t *testing.T) {
	t.Parallel()
	fx := setup(t, []byte("def double(x):\n    return x * 2\n"))
	if _, err := Enable(context.Background(), Options{UnitDir: fx.unitDir, Force: true}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(fx.orig)
	cut := strings.Replace(string(data), endLine("src_a"), "", 1)
	cut = strings.Replace(cut, "<<< go-anything:"+filepath.Base(fx.unitDir), "", 1)
	if cut == string(data) {
		t.Fatal("end marker not found to remove")
	}
	if err := os.WriteFile(fx.orig, []byte(cut), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Disable(context.Background(), Options{UnitDir: fx.unitDir})
	if err == nil || !strings.Contains(err.Error(), "no end marker") {
		t.Fatalf("Disable err = %v, want a missing end marker error", err)
	}
	if got, _ := os.ReadFile(fx.orig); string(got) != cut {
		t.Errorf("file was rewritten: %q", got)
	}
}
