package cli

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/process"
	"github.com/bakhod1r/go-anything/internal/sandbox"
)

const sandboxUsage = "run the original under a sandbox: auto (default; warns when none is available), strict (refuse without one) or off"

func bindSandbox(fs *flag.FlagSet, dst *string) {
	fs.StringVar(dst, "sandbox", "auto", sandboxUsage)
}

// sandboxPolicy is the default policy plus the unit directory's own scratch dir:
// the drivers write their run files to <unit>/.go-anything, which lives in the
// repo and so is usually outside the temporary directory.
func sandboxPolicy(unitDir string) sandbox.Policy {
	p := sandbox.DefaultPolicy()
	scratch := filepath.Join(unitDir, ".go-anything")
	if abs, err := filepath.Abs(scratch); err == nil {
		scratch = abs
	}
	if resolved, err := filepath.EvalSymlinks(scratch); err == nil {
		scratch = resolved
	} else if resolved, err := filepath.EvalSymlinks(filepath.Dir(scratch)); err == nil {
		scratch = filepath.Join(resolved, ".go-anything")
	}
	p.Writable = append(p.Writable, scratch)
	return p
}

// withSandbox resolves --sandbox, tells the user and the audit log what was
// decided, and returns a context whose original-code processes obey it. With
// off it returns ctx unchanged after saying so.
func (c *call) withSandbox(ctx context.Context, cmd, mode string, lg *audit.Log, unit string) (context.Context, error) {
	m, err := sandbox.ParseMode(mode)
	if err != nil {
		return ctx, usagef("%v", err)
	}
	w, st, err := sandbox.Resolve(m, sandboxPolicy(unit))
	if err != nil {
		return ctx, err
	}
	_, _ = fmt.Fprintln(c.stderr, "go-anything: "+st.Notice)
	if lg != nil {
		_ = lg.Append(audit.Event{Cmd: cmd + ":sandbox", Unit: unit, Pass: st.Sandboxed, Detail: st.Notice})
	}
	if w == nil {
		return ctx, nil
	}
	return process.WithWrapper(ctx, w), nil
}
