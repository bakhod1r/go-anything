package bench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/enable"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/record"
	"github.com/bakhod1r/go-anything/internal/worker"
)

// File is the name, inside <unit>/.go-anything, of the last result.
const File = "bench.json"

// Format is the format tag of bench.json.
const Format = "go-anything/bench@1"

// DefaultPasses is how many timed passes over the cases bench makes.
const DefaultPasses = 3

// ErrUnsupported reports a language whose plugin cannot bench.
var ErrUnsupported = errors.New("bench does not support this language yet")

// The verdicts.
const (
	Faster = "faster"
	Same   = "same"
	Slower = "slower"
)

// Options configure Run.
type Options struct {
	UnitDir string
	Passes  int        // timed passes; zero means DefaultPasses
	Audit   *audit.Log // nil skips the audit event
}

// Result is the outcome of one bench run.
type Result struct {
	Format        string  `json:"format"`
	Unit          string  `json:"unit"`
	Lang          string  `json:"lang"`
	Calls         int     `json:"calls"`
	Passes        int     `json:"passes"`
	OriginalNS    float64 `json:"original_ns_per_call"`
	ShimNS        float64 `json:"go_via_shim_ns_per_call"`
	WorkerNS      float64 `json:"go_worker_ns_per_call"`
	Ratio         float64 `json:"speedup"` // original time over Go time; above 1 means Go is faster
	Verdict       string  `json:"verdict"`
	Advice        string  `json:"advice,omitempty"`
	SummaryString string  `json:"summary"`
}

// Judge turns two per-call times into a verdict and advice. The Go side must
// be at least 10% faster to count as faster and at most 10% slower to count as the same.
func Judge(originalNS, goNS float64) (verdict string, ratio float64, advice string) {
	if goNS <= 0 || originalNS <= 0 {
		return Same, 0, "the calls were too fast to time; bench with more cases"
	}
	ratio = originalNS / goNS
	switch {
	case ratio >= 1.1:
		return Faster, ratio, ""
	case ratio >= 0.9:
		return Same, ratio, "the port is about as fast as the original; enable it for the other reasons you have"
	}
	return Slower, ratio, "every call pays a process round trip to the worker; port a coarser unit, one whose calls do more work each, or keep the original for this unit"
}

// Run benches the unit in o.UnitDir.
func Run(ctx context.Context, reg *lang.Registry, o Options) (*Result, error) {
	unitDir, err := filepath.Abs(o.UnitDir)
	if err != nil {
		return nil, fmt.Errorf("bench: %w", err)
	}
	name := filepath.Base(unitDir)
	res, err := run(ctx, reg, unitDir, name, o)
	if err != nil {
		return nil, fmt.Errorf("bench %s: %w", name, err)
	}
	return res, nil
}

func run(ctx context.Context, reg *lang.Registry, unitDir, name string, o Options) (*Result, error) {
	m, err := bridge.LoadManifest(unitDir)
	if err != nil {
		return nil, err
	}
	l, err := reg.ByID(lang.ID(m.Lang))
	if err != nil {
		return nil, err
	}
	b, ok := l.(lang.Benchmarker)
	if !ok {
		return nil, fmt.Errorf("language %s: %w", m.Lang, ErrUnsupported)
	}
	repo := filepath.Clean(filepath.Join(unitDir, filepath.FromSlash(m.Repo)))
	fp, _, err := record.Fingerprint(ctx, l, repo, m.Unit)
	if err != nil {
		return nil, err
	}
	if _, verr := cases.Verify(os.DirFS(unitDir), fp); verr != nil {
		return nil, fmt.Errorf("%w (run `go-anything record %s` again)", verr, filepath.ToSlash(unitDir))
	}
	passes := o.Passes
	if passes <= 0 {
		passes = DefaultPasses
	}
	bin, err := bridge.Build(ctx, unitDir)
	if err != nil {
		return nil, err
	}
	shim, err := enable.WriteShim(ctx, unitDir)
	if err != nil {
		return nil, err
	}
	st, err := b.Bench(ctx, repo, unitDir, m, filepath.Join(unitDir, cases.CasesFile), shim, passes)
	if err != nil {
		return nil, err
	}
	if st.Calls == 0 {
		return nil, fmt.Errorf("no recorded call could be timed: %w", cases.ErrEmpty)
	}
	workerNS, err := timeWorker(ctx, unitDir, bin, passes)
	if err != nil {
		return nil, err
	}
	n := float64(st.Calls * st.Passes)
	res := &Result{
		Format: Format, Unit: name, Lang: m.Lang, Calls: st.Calls, Passes: st.Passes,
		OriginalNS: float64(st.OriginalNS) / n, ShimNS: float64(st.ShimNS) / n, WorkerNS: workerNS,
	}
	res.Verdict, res.Ratio, res.Advice = Judge(res.OriginalNS, res.ShimNS)
	res.SummaryString = res.line()
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(unitDir, ".go-anything"), 0o755); err != nil {
		return nil, err
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(unitDir, ".go-anything", File), append(data, '\n'), 0o644); err != nil {
		return nil, err
	}
	if o.Audit != nil {
		if err := o.Audit.Append(audit.Event{Cmd: "bench", Unit: name, Pass: true, Detail: res.SummaryString}); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// timeWorker sends every recorded call to the worker over the protocol and
// returns the mean time per call: the Go side without any shim.
func timeWorker(ctx context.Context, unitDir, bin string, passes int) (float64, error) {
	f, err := os.Open(filepath.Join(unitDir, cases.CasesFile))
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	var all []cases.Case
	for c, err := range cases.Read(f) {
		if err != nil {
			return 0, err
		}
		all = append(all, c)
	}
	c, err := worker.Start(ctx, bin, worker.Options{Dir: unitDir})
	if err != nil {
		return 0, err
	}
	defer func() { _ = c.Close() }()
	one := func() (time.Duration, error) {
		start := time.Now()
		for _, cs := range all {
			if _, err := c.Call(ctx, cs.Fn, cs.Args); err != nil {
				return 0, err
			}
		}
		return time.Since(start), nil
	}
	if _, err := one(); err != nil { // warm up
		return 0, err
	}
	var total time.Duration
	for i := 0; i < passes; i++ {
		d, err := one()
		if err != nil {
			return 0, err
		}
		total += d
	}
	return float64(total.Nanoseconds()) / float64(len(all)*passes), nil
}

// line is the one-line summary.
func (r *Result) line() string {
	switch r.Verdict {
	case Faster:
		return fmt.Sprintf("%s: original %s/call, Go through the shim %s/call: %.1fx faster", r.Unit, perCall(r.OriginalNS), perCall(r.ShimNS), r.Ratio)
	case Slower:
		return fmt.Sprintf("%s: original %s/call, Go through the shim %s/call: %.1fx slower", r.Unit, perCall(r.OriginalNS), perCall(r.ShimNS), 1/r.Ratio)
	}
	return fmt.Sprintf("%s: original %s/call, Go through the shim %s/call: about the same", r.Unit, perCall(r.OriginalNS), perCall(r.ShimNS))
}

func perCall(ns float64) string {
	return time.Duration(ns).Round(10 * time.Nanosecond).String()
}

// Read returns the last result of the unit, or false when bench has not run.
func Read(unitDir string) (*Result, bool, error) {
	data, err := os.ReadFile(filepath.Join(unitDir, ".go-anything", File))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var r Result
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, false, fmt.Errorf("parse %s: %w", File, err)
	}
	return &r, true, nil
}

// WriteText prints the result for a terminal.
func (r *Result) WriteText(w io.Writer) error {
	text := fmt.Sprintf("bench %s\n  %d calls x %d passes\n  original, in process:        %s/call\n  Go port, through the shim:   %s/call\n  Go worker alone (protocol):  %s/call\n  verdict: %s",
		r.Unit, r.Calls, r.Passes, perCall(r.OriginalNS), perCall(r.ShimNS), perCall(r.WorkerNS), r.Verdict)
	switch r.Verdict {
	case Faster:
		text += fmt.Sprintf(" (%.1fx)", r.Ratio)
	case Slower:
		text += fmt.Sprintf(" (%.1fx)", 1/r.Ratio)
	}
	text += "\n"
	if r.Advice != "" {
		text += "  advice: " + r.Advice + "\n"
	}
	_, err := w.Write([]byte(text))
	return err
}
