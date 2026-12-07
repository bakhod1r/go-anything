package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONConfigPermAndNumbers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		existing string // "" = no file
		mode     os.FileMode
		wantMode os.FileMode
	}{
		{"new is private", "", 0, 0o600},
		{"existing 0600 kept", `{"big":12345678901234567890,"f":1.50}`, 0o600, 0o600},
		{"existing 0644 kept", `{"big":12345678901234567890,"f":1.50}`, 0o644, 0o644},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			p := filepath.Join(home, ".cursor", "mcp.json")
			if tc.existing != "" {
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(tc.existing), tc.mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(p, tc.mode); err != nil {
					t.Fatal(err)
				}
			}
			run(t, Options{Home: home, Agents: []Agent{Cursor}, Skill: skill()})
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != tc.wantMode {
				t.Errorf("mode = %o, want %o", info.Mode().Perm(), tc.wantMode)
			}
			if tc.existing != "" {
				b, _ := os.ReadFile(p)
				if !strings.Contains(string(b), "12345678901234567890") || !strings.Contains(string(b), "1.50") {
					t.Errorf("numbers changed: %s", b)
				}
			}
		})
	}
}
