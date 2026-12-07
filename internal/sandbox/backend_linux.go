//go:build linux

package sandbox

import "os/exec"

// memoryLimitWorks is true on Linux.
const memoryLimitWorks = true

func detect() backend {
	if path, err := exec.LookPath("bwrap"); err == nil {
		return backend{name: "bwrap", isolates: true, build: func(p Policy, argv []string, cwd string) ([]string, error) {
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
