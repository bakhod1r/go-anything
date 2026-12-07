package brand

import "testing"

func TestIdentity(t *testing.T) {
	t.Parallel()
	if Command != "go-anything" || Module != "github.com/bakhod1r/go-anything" || Version == "" || Name == "" {
		t.Fatalf("unexpected identity: %q %q %q %q", Name, Command, Module, Version)
	}
}
