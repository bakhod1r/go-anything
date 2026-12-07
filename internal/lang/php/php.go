package php

import (
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/drivers"
	"github.com/bakhod1r/go-anything/internal/lang/script"
)

// New returns the PHP plugin. Units are files whose global functions are the
// exports; namespaced functions, classes and by-reference parameters are kept
// in the original or refused by enable.
func New() *script.Script {
	return script.New(script.Config{
		ID:          lang.PHP,
		Interpreter: "php",
		Flags:       []string{"-d", "display_errors=stderr", "-d", "error_reporting=E_ALL", "-d", "memory_limit=1G"},
		DriverFile:  "driver.php",
		Driver:      drivers.PHP(),
		Exts:        []string{".php"},
		Programs:    []string{"php", "phpunit", "composer"},
		CaptureFn:   capture,
	})
}
