//go:build linux

package sandbox

import (
	"fmt"
	"os"
	"os/exec"
)

// memoryLimitWorks is true on Linux.
const memoryLimitWorks = true

func detect() backend {
	if path, err := exec.LookPath("bwrap"); err == nil {
		return backend{name: "bwrap", isolates: true, build: func(p Policy, argv []string, cwd string) ([]string, error) {
			// bwrap refuses to bind a path that does not exist yet, and the unit's
			// own .go-anything directory is created by the first run.
			for _, d := range p.Writable {
				if err := os.MkdirAll(d, 0o755); err != nil {
					return nil, fmt.Errorf("sandbox: make writable dir %s: %w", d, err)
				}
			}
			q := p
			q.Writable = realPaths(p.Writable)
			args := append([]string{path}, BwrapArgs(q)...)
			if cwd != "" {
				args = append(args, "--chdir", cwd)
			}
			return append(append(args, "--"), argv...), nil
		}}
	}
	// unshare cuts the network only; the filesystem stays open, so it does not count as isolated.
	if path, err := exec.LookPath("unshare"); err == nil {
		return backend{name: "unshare", build: func(p Policy, argv []string, _ string) ([]string, error) {
			if p.Network {
				return argv, nil
			}
			return append([]string{path, "--net", "--map-root-user", "--"}, argv...), nil
		}}
	}
	return backend{name: "rlimit"}
}
