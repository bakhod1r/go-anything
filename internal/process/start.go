package process

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

// Proc is a long-lived child with open pipes, such as a worker that answers
// JSON lines. Its lifetime is bound to the context given to Start.
type Proc struct {
	// Stdin is the child's standard input. Close it to ask the child to exit.
	Stdin io.WriteCloser
	// Stdout is the child's standard output.
	Stdout io.ReadCloser

	cmd    *exec.Cmd
	cancel context.CancelFunc
	stderr *lockedBuffer
	done   chan struct{}
}

// lockedBuffer is a bytes.Buffer that is safe to read while the child writes.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Start launches spec with stdin and stdout piped and stderr captured. The
// child runs in its own process group. Cancelling ctx stops the group: SIGTERM,
// then SIGKILL after the wait delay. Spec.Stdin and Spec.Timeout are ignored.
func Start(ctx context.Context, spec Spec) (*Proc, error) {
	spec, werr := wrapSpec(ctx, spec, true)
	if werr != nil {
		return nil, fmt.Errorf("%s: %w", spec.Name, werr)
	}
	waitDelay := spec.WaitDelay
	if waitDelay <= 0 {
		waitDelay = DefaultWaitDelay
	}
	runCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(runCtx, spec.Name, spec.Args...) //nolint:gosec // callers pass vetted commands
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	cmd.WaitDelay = waitDelay
	release := configure(cmd, waitDelay)
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("%s: %w", spec.Name, err)
	}
	// Own the stdout pipe: cmd.StdoutPipe closes its read end when Wait
	// returns, which can drop output the reader has not consumed yet.
	out, outW, err := os.Pipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("%s: %w", spec.Name, err)
	}
	cmd.Stdout = outW
	if err := cmd.Start(); err != nil {
		cancel()
		_ = out.Close()
		_ = outW.Close()
		return nil, fmt.Errorf("%s: %w", spec.Name, err)
	}
	_ = outW.Close() // the child holds its own copy
	p := &Proc{Stdin: in, Stdout: out, cmd: cmd, cancel: cancel, stderr: stderr, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		release()
		close(p.done)
	}()
	return p, nil
}

// Stderr returns what the child has written to standard error so far.
func (p *Proc) Stderr() string { return string(bytes.TrimSpace([]byte(p.stderr.String()))) }

// Close closes stdin and waits for the child to exit. A child still running
// after grace is stopped with its process group. It returns nil for a clean
// exit and for a child that had to be stopped.
func (p *Proc) Close(grace time.Duration) error {
	_ = p.Stdin.Close()
	select {
	case <-p.done:
	case <-time.After(grace):
		p.cancel()
		<-p.done
	}
	p.cancel()
	_ = p.Stdout.Close()
	return nil
}

// Done is closed when the child has exited.
func (p *Proc) Done() <-chan struct{} { return p.done }
