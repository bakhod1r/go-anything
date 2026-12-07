package langtest

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/value"
)

// Result is what a fake original does for one call.
type Result struct {
	Observed compare.Observed
	Drop     string // when set, the call cannot be recorded
}

// Fake is a language whose original is a Go function.
type Fake struct {
	LangID     lang.ID
	Extensions []string
	Disc       lang.Discovery
	Scans      map[string]lang.UnitScan // by unit path
	RuntimeErr error                    // returned by Runtime and Runner
	// Call is the original. n counts calls per Fake, starting at 1, so a test
	// can make a call nondeterministic.
	Call func(fn string, args []value.V, n int64) Result

	calls atomic.Int64
}

// ID implements lang.Language.
func (f *Fake) ID() lang.ID { return f.LangID }

// Exts implements lang.Language.
func (f *Fake) Exts() []string { return f.Extensions }

// Runtime implements lang.Language.
func (f *Fake) Runtime() (string, error) {
	if f.RuntimeErr != nil {
		return "", f.RuntimeErr
	}
	return "/fake/runtime", nil
}

// Discover implements lang.Language.
func (f *Fake) Discover(context.Context, string, string) (lang.Discovery, error) {
	d := f.Disc
	d.Exports = append([]manifest.Export(nil), d.Exports...)
	lang.AssignGoNames(d.Exports)
	return d, nil
}

// Scan implements lang.Language.
func (f *Fake) Scan(_ context.Context, _ string, units []string) ([]lang.UnitScan, error) {
	out := make([]lang.UnitScan, len(units))
	for i, u := range units {
		s, ok := f.Scans[u]
		if !ok {
			s = lang.UnitScan{Unit: u, Lines: 1}
		}
		s.Unit = u
		if s.Exports == nil {
			s.Discovery = f.Disc
		}
		d := append([]manifest.Export(nil), s.Exports...)
		lang.AssignGoNames(d)
		s.Exports = d
		out[i] = s
	}
	return out, nil
}

// Runner implements lang.Language.
func (f *Fake) Runner(context.Context, string, string, *manifest.Manifest, lang.RunOptions) (lang.Runner, error) {
	if f.RuntimeErr != nil {
		return nil, f.RuntimeErr
	}
	return fakeRunner{f}, nil
}

type fakeRunner struct{ f *Fake }

func (r fakeRunner) Record(_ context.Context, inputs []cases.Input) ([]lang.Outcome, error) {
	out := make([]lang.Outcome, len(inputs))
	for i, in := range inputs {
		res := r.f.Call(in.Fn, in.Args, r.f.calls.Add(1))
		if res.Drop != "" {
			out[i] = lang.Outcome{Drop: res.Drop}
			continue
		}
		obs := res.Observed
		if obs.ArgsAfter == nil {
			obs.ArgsAfter = in.Args
		}
		out[i] = lang.Outcome{Observed: obs}
	}
	return out, nil
}

func (r fakeRunner) Serve(context.Context) (lang.Session, error) {
	return nil, fmt.Errorf("fake language does not serve")
}

// OK returns a Result that returns v.
func OK(v value.V) Result {
	return Result{Observed: compare.Observed{Result: cases.Result{OK: v}}}
}

// Err returns a Result that throws an error of the given type.
func Err(typ, msg string) Result {
	return Result{Observed: compare.Observed{Result: cases.Result{Err: &cases.Error{Type: typ, Message: msg}}}}
}

// Drop returns a Result for a call that cannot be recorded.
func Drop(reason string) Result { return Result{Drop: reason} }
