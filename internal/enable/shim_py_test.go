package enable

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPythonShimReRaisesTheUnitsOwnClass runs the shim's _make_error against a
// module namespace that defines the class, one that does not, and a builtin.
func TestPythonShimReRaisesTheUnitsOwnClass(t *testing.T) {
	t.Parallel()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	shim, err := filepath.Abs(filepath.Join("shims", "shim.py"))
	if err != nil {
		t.Fatal(err)
	}
	script := `
import importlib.util, sys
spec = importlib.util.spec_from_file_location("go_anything_shim", sys.argv[1])
shim = importlib.util.module_from_spec(spec)
spec.loader.exec_module(shim)

class OutOfRangeError(Exception):
    pass

ns = {"OutOfRangeError": OutOfRangeError}
e = shim._make_error("roman.OutOfRangeError", "m", ns)
assert type(e) is OutOfRangeError, type(e)
e = shim._make_error("OutOfRangeError", "m", ns)
assert type(e) is OutOfRangeError, type(e)
e = shim._make_error("ValueError", "m", ns)
assert type(e) is ValueError, type(e)
e = shim._make_error("Missing", "m", ns)
assert type(e).__name__ == "Missing" and isinstance(e, Exception)
print("ok")
`
	out, err := exec.Command(py, "-B", "-c", script, shim).CombinedOutput() //nolint:gosec // the test's own script
	if err != nil || !strings.Contains(string(out), "ok") {
		t.Fatalf("%v\n%s", err, out)
	}
}
