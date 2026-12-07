package script_test

import (
	"os"
	"testing"
)

// TestMain keeps Python from writing __pycache__ next to the fixtures it imports.
func TestMain(m *testing.M) {
	_ = os.Setenv("PYTHONDONTWRITEBYTECODE", "1")
	os.Exit(m.Run())
}
