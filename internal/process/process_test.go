//go:build unix

package process

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunCapturesStreamsSeparately(t *testing.T) {
	t.Parallel()
	res, err := Run(context.Background(), Spec{Name: "sh", Args: []string{"-c", "echo out; echo err >&2"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Stdout) != "out\n" || string(res.Stderr) != "err\n" {
		t.Fatalf("stdout %q stderr %q", res.Stdout, res.Stderr)
	}
}

func TestRunStdinClosedByDefault(t *testing.T) {
	t.Parallel()
	start := time.Now()
	res, err := Run(context.Background(), Spec{Name: "cat", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Stdout) != 0 || time.Since(start) > 2*time.Second {
		t.Fatalf("cat should see EOF at once; got %q after %v", res.Stdout, time.Since(start))
	}
}

func TestRunStdinGiven(t *testing.T) {
	t.Parallel()
	res, err := Run(context.Background(), Spec{Name: "cat", Stdin: strings.NewReader("hi")})
	if err != nil || string(res.Stdout) != "hi" {
		t.Fatalf("got %q, %v", res.Stdout, err)
	}
}

func TestRunExitError(t *testing.T) {
	t.Parallel()
	res, err := Run(context.Background(), Spec{Name: "sh", Args: []string{"-c", "echo boom >&2; exit 7"}})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("want *ExitError, got %v", err)
	}
	if ee.Code != 7 || ee.Stderr != "boom" || res.ExitCode != 7 {
		t.Fatalf("got %+v, result code %d", ee, res.ExitCode)
	}
	if !strings.Contains(ee.Error(), "boom") {
		t.Fatalf("message lacks stderr: %q", ee.Error())
	}
}

func TestRunMissingProgram(t *testing.T) {
	t.Parallel()
	_, err := Run(context.Background(), Spec{Name: "go-anything-no-such-program"})
	if err == nil {
		t.Fatal("want error")
	}
	var ee *ExitError
	if errors.As(err, &ee) {
		t.Fatal("a missing program is not an ExitError")
	}
}

// killsGroup runs a shell that starts a background sleep and waits for it,
// then checks that cancelling kills both quickly.
func killsGroup(t *testing.T, ctx context.Context, spec Spec, wantErr error) {
	t.Helper()
	start := time.Now()
	_, err := Run(ctx, spec)
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v, want < 2s", d)
	}
}

func TestRunTimeoutKillsProcessGroup(t *testing.T) {
	t.Parallel()
	pidFile := t.TempDir() + "/pid"
	killsGroup(t, context.Background(), Spec{
		Name:    "sh",
		Args:    []string{"-c", "sleep 5 & echo $! > " + pidFile + "; wait"},
		Timeout: 300 * time.Millisecond,
	}, context.DeadlineExceeded)
	assertChildGone(t, pidFile)
}

func TestRunCancelKillsProcessGroup(t *testing.T) {
	t.Parallel()
	pidFile := t.TempDir() + "/pid"
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	killsGroup(t, ctx, Spec{
		Name: "sh",
		Args: []string{"-c", "sleep 5 & echo $! > " + pidFile + "; wait"},
	}, context.Canceled)
	assertChildGone(t, pidFile)
}

func TestRunKillsTermIgnoringChild(t *testing.T) {
	t.Parallel()
	start := time.Now()
	_, err := Run(context.Background(), Spec{
		Name:      "sh",
		Args:      []string{"-c", "trap '' TERM; sleep 5"},
		Timeout:   200 * time.Millisecond,
		WaitDelay: 200 * time.Millisecond,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}

func assertChildGone(t *testing.T, pidFile string) {
	t.Helper()
	res, err := Run(context.Background(), Spec{Name: "cat", Args: []string{pidFile}})
	if err != nil {
		t.Fatalf("child pid file: %v", err)
	}
	pid := 0
	for _, c := range bytes.TrimSpace(res.Stdout) {
		pid = pid*10 + int(c-'0')
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("grandchild %d still alive", pid)
}
