//go:build unix

package process

import (
	"context"
	"os/exec"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestDelayedKillIsCancelledOnExit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		release     bool
		wantSigKill bool
	}{
		{"child exits before the delay", true, false},
		{"child still alive at the delay", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var sigs []syscall.Signal
			kill := func(_ int, sig syscall.Signal) error {
				mu.Lock()
				defer mu.Unlock()
				sigs = append(sigs, sig)
				return nil
			}
			cmd := exec.CommandContext(context.Background(), "sleep", "5")
			release := configureWith(cmd, 50*time.Millisecond, kill)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
			if err := cmd.Cancel(); err != nil {
				t.Fatal(err)
			}
			if tc.release {
				release()
			}
			time.Sleep(200 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			gotKill := false
			for _, s := range sigs {
				if s == syscall.SIGKILL {
					gotKill = true
				}
			}
			if gotKill != tc.wantSigKill {
				t.Errorf("signals = %v, SIGKILL = %v, want %v", sigs, gotKill, tc.wantSigKill)
			}
		})
	}
}
