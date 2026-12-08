package kotlin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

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
		EnvFunc:     stdlibEnv,
	})
}

// StdlibEnv is the environment variable that tells the driver where kotlin-stdlib is.
const StdlibEnv = "GO_ANYTHING_KOTLIN_STDLIB"

// ErrNoStdlib reports a Kotlin installation whose runtime jar could not be found.
var ErrNoStdlib = errors.New("kotlin-stdlib was not found")

func stdlibEnv(environ []string, lookPath func(string) (string, error)) []string {
	if p, err := FindStdlib(environ, lookPath); err == nil {
		return []string{StdlibEnv + "=" + p}
	}
	return nil // the driver says what is missing when a Kotlin unit needs it
}

// FindStdlib locates kotlin-stdlib.jar. Compiled Kotlin calls into it (kotlin.jvm.internal.Intrinsics),
// so the driver's class loader needs it. It looks at, in order: GO_ANYTHING_KOTLIN_STDLIB, KOTLIN_HOME/lib,
// then the lib directory of the installation that kotlinc belongs to, following symlinks (a Homebrew or
// SDKMAN kotlinc is a link into the real installation).
func FindStdlib(environ []string, lookPath func(string) (string, error)) (string, error) {
	get := func(k string) string {
		for _, kv := range environ {
			if v, ok := strings.CutPrefix(kv, k+"="); ok {
				return v
			}
		}
		return ""
	}
	if p := get(StdlibEnv); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	var libs []string
	if home := get("KOTLIN_HOME"); home != "" {
		libs = append(libs, filepath.Join(home, "lib"))
	}
	if kc, err := lookPath("kotlinc"); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(kc); rerr == nil {
			kc = resolved
		}
		bin := filepath.Dir(kc)
		libs = append(libs, filepath.Join(bin, "..", "lib"), filepath.Join(bin, "..", "libexec", "lib"))
	}
	for _, lib := range libs {
		if jar := stdlibIn(lib); jar != "" {
			return jar, nil
		}
	}
	return "", fmt.Errorf("%w: set KOTLIN_HOME to the Kotlin installation, or put kotlin-stdlib.jar on GO_ANYTHING_CLASSPATH (looked in %s)", ErrNoStdlib, strings.Join(libs, ", "))
}

// stdlibIn returns kotlin-stdlib.jar (or the newest versioned kotlin-stdlib-<version>.jar) in dir.
func stdlibIn(dir string) string {
	if jar := filepath.Join(dir, "kotlin-stdlib.jar"); fileExists(jar) {
		return jar
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "kotlin-stdlib-*.jar"))
	var jars []string
	for _, m := range matches {
		base := filepath.Base(m)
		if strings.Contains(base, "sources") || strings.Contains(base, "jdk7") || strings.Contains(base, "jdk8") || strings.Contains(base, "common") || strings.Contains(base, "js") {
			continue
		}
		jars = append(jars, m)
	}
	if len(jars) == 0 {
		return ""
	}
	sort.Strings(jars)
	return jars[len(jars)-1]
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
