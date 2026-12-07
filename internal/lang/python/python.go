package python

import (
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/drivers"
	"github.com/bakhod1r/go-anything/internal/lang/script"
)

// New returns the Python plugin.
func New() *script.Script {
	return script.New(script.Config{
		ID:          lang.PY,
		Interpreter: "python3",
		Flags:       []string{"-B", "-X", "utf8"},
		DriverFile:  "driver.py",
		Driver:      drivers.Python(),
		Exts:        []string{".py"},
		Programs:    []string{"python", "python3", "python3.*"},
		ProfileFn:   profile,
		CaptureFn:   capture,
	})
}
