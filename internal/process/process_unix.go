//go:build unix

package process

import (
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// configure puts the child in its own process group and makes cancellation
// stop the whole group: SIGTERM now, SIGKILL after waitDelay. The returned
// release must be called once Wait has returned: it cancels the pending SIGKILL
// so a pid the system has reused is never signalled.
func configure(cmd *exec.Cmd, waitDelay time.Duration) (release func()) {
	return configureWith(cmd, waitDelay, syscall.Kill)
}

func configureWith(cmd *exec.Cmd, waitDelay time.Duration, kill func(pid int, sig syscall.Signal) error) (release func()) {
	var (
		mu     sync.Mutex
		timer  *time.Timer
		exited bool
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		pid := cmd.Process.Pid
		mu.Lock()
		if !exited {
			timer = time.AfterFunc(waitDelay, func() {
				mu.Lock()
				defer mu.Unlock()
				if !exited {
					_ = kill(-pid, syscall.SIGKILL)
				}
			})
		}
		mu.Unlock()
		return kill(-pid, syscall.SIGTERM)
	}
	return func() {
		mu.Lock()
		defer mu.Unlock()
		exited = true
		if timer != nil {
			timer.Stop()
		}
	}
}
