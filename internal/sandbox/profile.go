package sandbox

import (
	"sort"
	"strings"
)

// Profile renders the macOS sandbox-exec profile for p. It is pure, so it is
// tested on every OS. Later rules win in this language: the allows for the
// writable dirs follow the blanket write deny.
func Profile(p Policy) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	if !p.Network {
		b.WriteString("(deny network*)\n")
	}
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(allow file-write* (literal \"/dev/null\") (literal \"/dev/zero\") (literal \"/dev/dtracehelper\") (regex #\"^/dev/tty\"))\n")
	dirs := append([]string(nil), p.Writable...)
	sort.Strings(dirs)
	for _, d := range dirs {
		b.WriteString("(allow file-write* (subpath \"" + quote(d) + "\"))\n")
	}
	return b.String()
}

// quote escapes a path for a profile string literal.
func quote(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

// BwrapArgs renders the bwrap arguments (without the program) for p, used on
// Linux: the root is read-only, writable dirs are bound read-write, and the
// network namespace is unshared unless the policy allows the network.
func BwrapArgs(p Policy) []string {
	args := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--die-with-parent", "--unshare-pid"}
	if !p.Network {
		args = append(args, "--unshare-net")
	}
	dirs := append([]string(nil), p.Writable...)
	sort.Strings(dirs)
	for _, d := range dirs {
		args = append(args, "--bind", d, d)
	}
	return args
}
