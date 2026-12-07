package diff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/record"
	"github.com/bakhod1r/go-anything/internal/worker"
)

// KnownDiffsFile is the name of the accepted-differences file in a unit directory.
const KnownDiffsFile = "known-diffs.jsonl"

// Options configure Run.
type Options struct {
	UnitDir string
	Jobs    int           // concurrent workers; zero means GOMAXPROCS
	Timeout time.Duration // per call; zero means the worker default
	Redact  bool          // show only the type, length and hash of differing text
	NoBuild bool          // use the worker binary as it is
	Audit   *audit.Log    // nil skips the audit event
}

// Result is the verdict of one diff run.
type Result struct {
	Unit         string          `json:"unit"`
	Pass         bool            `json:"pass"`
	Header       string          `json:"comparison"`
	MessagesNote string          `json:"messages_note,omitempty"`
	Total        int             `json:"total"`
	Passed       int             `json:"passed"`
	Failed       int             `json:"failed"`
	Known        int             `json:"known"`
	Stale        int             `json:"stale_known_diffs"`
	Groups       []compare.Group `json:"groups"`
	Stalled      bool            `json:"stalled"`
	StalledHint  string          `json:"stalled_hint,omitempty"`
	PortSHA      string          `json:"port_sha"`
	CasesHash    string          `json:"cases_hash"`
}

// Run replays the unit's recording against its port.
func Run(ctx context.Context, reg *lang.Registry, o Options) (*Result, error) {
	unitDir, err := filepath.Abs(o.UnitDir)
	if err != nil {
		return nil, fmt.Errorf("diff: %w", err)
	}
	name := filepath.Base(unitDir)
	res, err := run(ctx, reg, unitDir, name, o)
	if err != nil {
		return nil, fmt.Errorf("diff %s: %w", name, err)
	}
	return res, nil
}

func run(ctx context.Context, reg *lang.Registry, unitDir, name string, o Options) (*Result, error) {
	m, err := bridge.LoadManifest(unitDir)
	if err != nil {
		return nil, err
	}
	repo := filepath.Clean(filepath.Join(unitDir, filepath.FromSlash(m.Repo)))
	l, err := reg.ByID(lang.ID(m.Lang))
	if err != nil {
		return nil, err
	}
	fp, _, err := record.Fingerprint(ctx, l, repo, m.Unit)
	if err != nil {
		return nil, err
	}
	ver, err := cases.Verify(os.DirFS(unitDir), fp)
	if err != nil {
		return nil, fmt.Errorf("%w (run `go-anything record %s` again)", err, filepath.ToSlash(unitDir))
	}
	kd, err := loadKnownDiffs(unitDir)
	if err != nil {
		return nil, err
	}
	bin := bridge.WorkerPath(unitDir)
	if !o.NoBuild {
		if bin, err = bridge.Build(ctx, unitDir); err != nil {
			return nil, err
		}
	}
	opts := compare.Options{Messages: m.Messages, IgnoreKeyOrder: m.IgnoreKeyOrder}
	if m.FloatTolerance != nil {
		opts.FloatTolerance = *m.FloatTolerance
	}
	judged, err := replay(ctx, unitDir, bin, m, kd, opts, ver.Total, o)
	if err != nil {
		return nil, err
	}

	res := &Result{Unit: name, Total: ver.Total, CasesHash: ver.RecordedFrom.CasesHash}
	var mismatches []compare.Mismatch
	errCases := 0
	for _, j := range judged {
		if j.errCase {
			errCases++
		}
		switch j.status {
		case compare.StatusMatch:
			res.Passed++
		case compare.StatusKnown:
			res.Passed++
			res.Known++
		case compare.StatusStale:
			res.Stale++
			res.Failed++
		case compare.StatusMismatch:
			res.Failed++
			mismatches = append(mismatches, compare.Mismatch{Fn: j.fn, CaseID: j.id, At: j.at})
		}
	}
	res.Groups = compare.Groups(mismatches)
	if res.Groups == nil {
		res.Groups = []compare.Group{}
	}
	res.Pass = res.Failed == 0 && res.Stale == 0
	loosening := compare.Loosening{Options: opts, KnownDiffs: kd.Len(), DroppedInputs: ver.RecordedFrom.Dropped + ver.RecordedFrom.Nondeterministic}
	res.Header = loosening.Header()
	res.MessagesNote = compare.MessagesNote(opts, errCases)
	if o.Redact {
		for i := range res.Groups {
			redactAt(res.Groups[i].First)
		}
	}
	if res.PortSHA, err = PortSHA(unitDir); err != nil {
		return nil, err
	}
	trend, err := recordTrend(unitDir, TrendEntry{PortSHA: res.PortSHA, Passed: res.Passed, Total: res.Total})
	if err != nil {
		return nil, err
	}
	if res.Stalled = Stalled(trend); res.Stalled {
		res.StalledHint = StalledMessage
	}
	if o.Audit != nil {
		detail := fmt.Sprintf("%d/%d passed, %d groups", res.Passed, res.Total, len(res.Groups))
		if err := o.Audit.Append(audit.Event{Cmd: "diff", Unit: name, Pass: res.Pass, Detail: detail, PortSHA: res.PortSHA, CasesHash: res.CasesHash}); err != nil {
			return nil, err
		}
	}
	return res, nil
}

type judged struct {
	id      string
	fn      string
	status  compare.Status
	at      *compare.At
	errCase bool
}

type job struct {
	idx int
	c   cases.Case
}

// replay runs every case through a pool of workers and returns the judgements
// in case order.
func replay(ctx context.Context, unitDir, bin string, m *manifest.Manifest, kd *compare.KnownDiffs, opts compare.Options, total int, o Options) ([]judged, error) {
	f, err := os.Open(filepath.Join(unitDir, cases.CasesFile))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	jobs := o.Jobs
	if jobs <= 0 {
		jobs = runtime.GOMAXPROCS(0)
	}
	jobs = max(1, min(jobs, total))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	out := make([]judged, total)
	feed := make(chan job)
	var wg sync.WaitGroup
	var errOnce sync.Once
	var firstErr error
	fail := func(err error) {
		errOnce.Do(func() { firstErr = err; cancel() })
	}
	var env []string // nil inherits; a pinned recording needs the same pin in the worker
	if m.PinClock {
		env = append(os.Environ(), "GO_ANYTHING_PIN_CLOCK=2026-01-01T00:00:00Z;seed=1")
	}
	start := func() (*worker.Client, error) {
		return worker.Start(ctx, bin, worker.Options{Dir: unitDir, Env: env, Timeout: o.Timeout})
	}
	for w := 0; w < jobs; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			client, err := start()
			if err != nil {
				fail(err)
				return
			}
			defer func() { _ = client.Close() }()
			for j := range feed {
				resp, err := client.Call(ctx, j.c.Fn, j.c.Args)
				got := resp.Observed()
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					got = compare.Observed{Panic: err.Error()}
					_ = client.Close()
					if client, err = start(); err != nil {
						fail(err)
						return
					}
				}
				judgement := compare.Judge(j.c, got, kd, opts)
				out[j.idx] = judged{id: j.c.ID, fn: j.c.Fn, status: judgement.Status, at: judgement.At, errCase: j.c.Result.IsErr()}
			}
		}()
	}
	var readErr error
	idx := 0
produce:
	for c, err := range cases.Read(f) {
		if err != nil {
			readErr = err
			break
		}
		select {
		case feed <- job{idx: idx, c: c}:
			idx++
		case <-ctx.Done():
			break produce
		}
	}
	close(feed)
	wg.Wait()
	switch {
	case firstErr != nil:
		return nil, firstErr
	case readErr != nil:
		return nil, readErr
	case ctx.Err() != nil && !errors.Is(ctx.Err(), context.Canceled):
		return nil, ctx.Err()
	}
	return out, nil
}

func loadKnownDiffs(unitDir string) (*compare.KnownDiffs, error) {
	data, err := os.ReadFile(filepath.Join(unitDir, KnownDiffsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return compare.NewKnownDiffs(nil)
	}
	if err != nil {
		return nil, err
	}
	entries, err := compare.ReadKnownDiffs(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return compare.NewKnownDiffs(entries)
}

func redactAt(a *compare.At) {
	if a == nil {
		return
	}
	redact := func(typ, s string) string {
		if typ == "" {
			typ = "text"
		}
		sum := sha256.Sum256([]byte(s))
		return fmt.Sprintf("<%s len=%d sha256=%s>", typ, len([]rune(s)), hex.EncodeToString(sum[:4]))
	}
	a.Context.Expected = redact(a.ExpectedType, a.Context.Expected)
	a.Context.Actual = redact(a.ActualType, a.Context.Actual)
}

// WriteText prints the verdict for a terminal.
func (r *Result) WriteText(w io.Writer) error {
	var b strings.Builder
	b.WriteString(r.Header + "\n")
	if r.MessagesNote != "" {
		b.WriteString(r.MessagesNote + "\n")
	}
	fmt.Fprintf(&b, "diff %s: %d/%d passed", r.Unit, r.Passed, r.Total)
	if r.Known > 0 {
		fmt.Fprintf(&b, " (%d known differences)", r.Known)
	}
	b.WriteString("\n")
	if r.Stale > 0 {
		fmt.Fprintf(&b, "stale known differences: %d (the port now matches the original: remove them from %s)\n", r.Stale, KnownDiffsFile)
	}
	for _, g := range r.Groups {
		fmt.Fprintf(&b, "\ngroup %s: %d x %s %s %s (%s)\n", g.ID, g.Count, g.Fn, g.Channel, g.Path, g.Kind)
		fmt.Fprintf(&b, "  first: %s %s\n", firstID(g.CaseIDs), g.First.String())
	}
	if r.Stalled {
		b.WriteString("\nstalled: " + r.StalledHint + "\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func firstID(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}
