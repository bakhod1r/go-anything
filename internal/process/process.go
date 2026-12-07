package process

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"
)

// DefaultTimeout applies when Spec.Timeout is zero.
const DefaultTimeout = 2 * time.Minute

// DefaultWaitDelay is how long a child gets between SIGTERM and SIGKILL.
const DefaultWaitDelay = 500 * time.Millisecond

// Spec describes one command.
type Spec struct {
	Name      string        // program, looked up on PATH when not a path
	Args      []string      // arguments after the program name
	Dir       string        // working directory; empty means the current one
	Env       []string      // KEY=VALUE entries; nil inherits the parent environment
	Stdin     io.Reader     // nil means stdin is closed (/dev/null)
	Timeout   time.Duration // zero means DefaultTimeout
	WaitDelay time.Duration // zero means DefaultWaitDelay

	// Original marks a command that runs the user's original code. Only such
	// commands (and every Start) pass through the context's Wrapper.
	Original bool
	// MaxOutput caps each of stdout and stderr in bytes for Run; zero means
	// no cap. A command that passes it fails with ErrOutputLimit.
	MaxOutput int64
}

// Result holds what a finished command wrote.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// ExitError reports a command that ran and exited non-zero.
type ExitError struct {
	Name   string
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("%s: exit status %d", e.Name, e.Code)
	}
	return fmt.Sprintf("%s: exit status %d: %s", e.Name, e.Code, e.Stderr)
}

// Run executes spec and waits for it. A cancelled context or an expired
// timeout stops the whole process group (SIGTERM, then SIGKILL after the wait
// delay) and returns an error wrapping ctx.Err() or context.DeadlineExceeded.
// A non-zero exit returns the captured Result and an *ExitError.
func Run(ctx context.Context, spec Spec) (Result, error) {
	spec, werr := wrapSpec(ctx, spec, false)
	if werr != nil {
		return Result{}, fmt.Errorf("%s: %w", spec.Name, werr)
	}
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	waitDelay := spec.WaitDelay
	if waitDelay <= 0 {
		waitDelay = DefaultWaitDelay
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, spec.Name, spec.Args...) //nolint:gosec // callers pass vetted commands
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	cmd.Stdin = spec.Stdin
	var stdout, stderr bytes.Buffer
	var capOut, capErr *capWriter
	if spec.MaxOutput > 0 {
		capOut, capErr = &capWriter{limit: spec.MaxOutput}, &capWriter{limit: spec.MaxOutput}
		cmd.Stdout, cmd.Stderr = capOut, capErr
	} else {
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
	}
	cmd.WaitDelay = waitDelay
	release := configure(cmd, waitDelay)

	err := cmd.Run()
	release()
	if capOut != nil {
		stdout.Write(capOut.buf)
		stderr.Write(capErr.buf)
	}
	res := Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), ExitCode: cmd.ProcessState.ExitCode()}
	if ctxErr := runCtx.Err(); ctxErr != nil {
		cause := ctxErr
		if ctx.Err() == nil { // our own timeout, not the caller's cancel
			cause = context.DeadlineExceeded
		}
		return res, fmt.Errorf("%s: %w", spec.Name, cause)
	}
	if err == nil {
		return res, nil
	}
	if errors.Is(err, ErrOutputLimit) || (capOut != nil && (capOut.hit || capErr.hit)) {
		return res, fmt.Errorf("%s: %w", spec.Name, ErrOutputLimit)
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return res, &ExitError{Name: spec.Name, Code: ee.ExitCode(), Stderr: string(bytes.TrimSpace(res.Stderr))}
	}
	return res, fmt.Errorf("%s: %w", spec.Name, err)
}
