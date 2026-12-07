package node

import (
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/drivers"
	"github.com/bakhod1r/go-anything/internal/lang/script"
)

// New returns the Node.js plugin. Type stripping for .ts units needs Node 22.18 or newer.
func New() *script.Script {
	return script.New(script.Config{
		ID:          lang.JS,
		Interpreter: "node",
		DriverFile:  "driver.mjs",
		Driver:      drivers.Node(),
		Exts:        []string{".js", ".mjs", ".cjs", ".ts", ".mts", ".cts"},
		Programs:    []string{"node", "nodejs"},
		ProfileFn:   profile,
		CaptureFn:   capture,
	})
}
