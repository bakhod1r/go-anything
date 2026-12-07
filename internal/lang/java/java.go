package java

import (
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/lang/drivers"
	"github.com/bakhod1r/go-anything/internal/lang/script"
)

// JVMFlags are the JVM options of every driver run: a small heap setup and fast start.
var JVMFlags = []string{"-XX:+UseSerialGC", "-XX:TieredStopAtLevel=1", "-Xss16m"}

// New returns the Java plugin. Units are .java files with one public class;
// its public static methods are the exports. Needs a JDK 17 or newer (the
// driver is a single-file source program that uses the JDK compiler).
func New() *script.Script {
	return script.New(script.Config{
		ID:          lang.JAVA,
		Interpreter: "java",
		Flags:       JVMFlags,
		DriverFile:  "Driver.java",
		Driver:      drivers.JVM(),
		Exts:        []string{".java"},
		Programs:    []string{"java", "mvn", "gradle", "gradlew"},
	})
}
