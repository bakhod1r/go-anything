package ruby

import (
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/drivers"
	"github.com/bakhod1r/go-anything/internal/lang/script"
)

// New returns the Ruby plugin. Units are files whose top-level methods are the
// exports; classes and modules are kept in the original.
func New() *script.Script {
	return script.New(script.Config{
		ID:          lang.RB,
		Interpreter: "ruby",
		Flags:       []string{"-W0"},
		DriverFile:  "driver.rb",
		Driver:      drivers.Ruby(),
		Exts:        []string{".rb"},
		Programs:    []string{"ruby", "bundle", "rake", "rspec"},
		ProfileFn:   profile,
		CaptureFn:   capture,
	})
}
