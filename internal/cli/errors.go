package cli

import (
	"errors"
	"fmt"

	"github.com/bakhod1r/go-anything/internal/lang"
)

// Exit codes. See docs/reference.md.
const (
	ExitOK      = 0
	ExitVerdict = 1 // a verdict failed
	ExitUsage   = 2 // bad usage, or the command is not built yet
	ExitEnv     = 3 // a required tool is missing
)

var (
	// ErrUsage marks a usage error such as an unknown flag or a missing argument.
	ErrUsage = errors.New("usage error")
	// ErrNotBuilt marks a command planned for a later phase.
	ErrNotBuilt = errors.New("command not built yet")
	// ErrEnvMissing marks a missing runtime or tool.
	ErrEnvMissing = errors.New("environment missing")
	// ErrVerdict marks a command that ran fine but whose verdict is a failure.
	ErrVerdict = errors.New("verdict failed")
)

// NotBuiltError names a command and the phase that builds it.
type NotBuiltError struct {
	Cmd   string
	Phase int
}

func (e *NotBuiltError) Error() string {
	return fmt.Sprintf("%s is not built yet (phase %d)", e.Cmd, e.Phase)
}

// Is makes errors.Is(err, ErrNotBuilt) true.
func (e *NotBuiltError) Is(target error) bool { return target == ErrNotBuilt }

func usagef(format string, args ...any) error {
	return fmt.Errorf("%s: %w", fmt.Sprintf(format, args...), ErrUsage)
}

// exitCode is the single place that maps an error to an exit code.
func exitCode(err error) int {
	switch {
	case err == nil:
		return ExitOK
	case errors.Is(err, ErrUsage), errors.Is(err, ErrNotBuilt):
		return ExitUsage
	case errors.Is(err, ErrEnvMissing), errors.Is(err, lang.ErrRuntimeMissing):
		return ExitEnv
	default: // ErrVerdict and every runtime failure
		return ExitVerdict
	}
}
