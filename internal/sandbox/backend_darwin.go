//go:build darwin

package sandbox

import "os/exec"

// memoryLimitWorks is false on macOS: ulimit -v is refused there.
const memoryLimitWorks = false

func detect() backend {
	if path, err := exec.LookPath("sandbox-exec"); err == nil {
		return backend{name: "sandbox-exec", isolates: true, build: func(p Policy, argv []string, _ string) ([]string, error) {
			q := p
			q.Writable = realPaths(p.Writable)
			return append([]string{path, "-p", Profile(q), "--"}, argv...), nil
		}}
	}
	return backend{name: "rlimit"}
}
