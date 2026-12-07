package kotlin

import (
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/drivers"
	"github.com/bakhod1r/go-anything/internal/lang/java"
	"github.com/bakhod1r/go-anything/internal/lang/script"
)

// New returns the Kotlin plugin. The unit must be compiled first (record
// --build "<command>", or build it yourself): the driver loads the <File>Kt
// class from target/classes, build/classes/kotlin/main, out or
// GO_ANYTHING_CLASSPATH.
func New() *script.Script {
	return script.New(script.Config{
		ID:          lang.KT,
		Interpreter: "java",
		Flags:       java.JVMFlags,
		DriverFile:  "Driver.java",
		Driver:      drivers.JVM(),
		Exts:        []string{".kt"},
		Programs:    []string{"kotlinc", "kotlin"},
	})
}
