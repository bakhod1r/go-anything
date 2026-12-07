//go:build !unix

package process

import (
	"os/exec"
	"time"
)

// configure keeps the default kill behaviour where process groups are not
// available. Children of the child may outlive it on these platforms.
func configure(cmd *exec.Cmd, _ time.Duration) (release func()) {
	cmd.Cancel = func() error { return cmd.Process.Kill() }
	return func() {}
}
