package setup

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bakhod1r/go-anything/internal/process"
)

// ExecClaude drives the real claude program. Its HOME is Home, so a run with a
// temporary home never reaches the user's own config.
type ExecClaude struct {
	Path    string // the claude program
	Home    string
	Environ []string // the environment to start from
	Command string   // the program the server runs, normally go-anything
}

func (c ExecClaude) run(ctx context.Context, args ...string) (process.Result, error) {
	env := make([]string, 0, len(c.Environ)+1)
	for _, kv := range c.Environ {
		if len(kv) < 5 || kv[:5] != "HOME=" {
			env = append(env, kv)
		}
	}
	env = append(env, "HOME="+c.Home)
	return process.Run(ctx, process.Spec{Name: c.Path, Args: args, Env: env, Timeout: 30 * time.Second})
}

// Has implements ClaudeCLI. A nonzero exit from `claude mcp get` means the
// server is not registered.
func (c ExecClaude) Has(ctx context.Context) (bool, error) {
	_, err := c.run(ctx, "mcp", "get", ServerName)
	var ee *process.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &ee):
		return false, nil
	}
	return false, fmt.Errorf("claude mcp get: %w", err)
}

// Add implements ClaudeCLI.
func (c ExecClaude) Add(ctx context.Context) error {
	cmd := c.Command
	if cmd == "" {
		cmd = "go-anything"
	}
	if _, err := c.run(ctx, "mcp", "add", "--scope", "user", ServerName, "--", cmd, "mcp"); err != nil {
		return fmt.Errorf("claude mcp add: %w", err)
	}
	return nil
}

// Remove implements ClaudeCLI.
func (c ExecClaude) Remove(ctx context.Context) error {
	if _, err := c.run(ctx, "mcp", "remove", "--scope", "user", ServerName); err != nil {
		return fmt.Errorf("claude mcp remove: %w", err)
	}
	return nil
}
