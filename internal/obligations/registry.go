package obligations

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/layout"
)

// Format is the format tag of obligations.json.
const Format = "go-anything/obligations@1"

// The statuses of an obligation.
const (
	StatusOpen     = "open"     // nothing shows the port keeps it
	StatusCovered  = "covered"  // a recorded app case exercises it
	StatusAttested = "attested" // a person says it is covered some other way
	StatusWaived   = "waived"   // a person says the port may drop it
)

// Errors, matchable with errors.Is.
var (
	// ErrNoReason reports an attest or waive without a reason.
	ErrNoReason = errors.New("a reason is required")
	// ErrUnknownID reports an id the registry does not hold.
	ErrUnknownID = errors.New("no such obligation")
	// ErrBadStatus reports a status other than attested or waived.
	ErrBadStatus = errors.New("status must be attested or waived")
)

// Obligation is one entry of go/obligations.json.
type Obligation struct {
	ID     string   `json:"id"`
	Family string   `json:"family"`
	File   string   `json:"file"`
	Line   int      `json:"line"`
	Status string   `json:"status"`
	Cases  []string `json:"cases"`
	ADR    string   `json:"adr,omitempty"`
}

// Registry is the content of go/obligations.json.
type Registry struct {
	Format string       `json:"format"`
	Items  []Obligation `json:"obligations"`
}

// Path returns <repo>/go/obligations.json.
func Path(repo string) string { return filepath.Join(layout.GoDir(repo), "obligations.json") }

// Read loads the registry. A missing file is an empty registry.
func Read(repo string) (*Registry, error) {
	data, err := os.ReadFile(Path(repo))
	if errors.Is(err, fs.ErrNotExist) {
		return &Registry{Format: Format}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read obligations: %w", err)
	}
	var r Registry
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("parse obligations.json: %w", err)
	}
	if r.Format != Format {
		return nil, fmt.Errorf("obligations.json has format %q, want %q", r.Format, Format)
	}
	return &r, nil
}

func write(repo string, r *Registry) error {
	r.Format = Format
	sort.Slice(r.Items, func(i, j int) bool { return r.Items[i].ID < r.Items[j].ID })
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("encode obligations: %w", err)
	}
	if err := os.MkdirAll(layout.GoDir(repo), 0o755); err != nil {
		return fmt.Errorf("obligations: %w", err)
	}
	return fsutil.WriteFileAtomic(Path(repo), append(data, '\n'), 0o644)
}

// Refresh scans the repo, merges the result with the saved registry (attested
// and waived entries keep their status while they are still found) and, with
// evidence, links each entry to the recorded app cases that exercise it.
func Refresh(repo string, evidence bool) (*Registry, error) {
	found, err := Scan(repo)
	if err != nil {
		return nil, err
	}
	old, err := Read(repo)
	if err != nil {
		return nil, err
	}
	prev := map[string]Obligation{}
	for _, o := range old.Items {
		prev[o.ID] = o
	}
	var ev *evidenceSet
	if evidence {
		if ev, err = loadEvidence(repo); err != nil {
			return nil, err
		}
	}
	reg := &Registry{Format: Format}
	for _, f := range found {
		o := Obligation{ID: f.ID, Family: f.Family, File: f.File, Line: f.Line, Status: StatusOpen, Cases: []string{}}
		p := prev[f.ID]
		o.ADR = p.ADR
		o.Cases = append(o.Cases, p.Cases...)
		if ev != nil {
			o.Cases = ev.casesFor(f)
		}
		switch {
		case p.Status == StatusAttested || p.Status == StatusWaived:
			o.Status = p.Status
		case len(o.Cases) > 0:
			o.Status = StatusCovered
		}
		reg.Items = append(reg.Items, o)
	}
	return reg, write(repo, reg)
}

// Blocking returns the entries that still stop a lift: those that are open.
func (r *Registry) Blocking() []Obligation {
	var out []Obligation
	for _, o := range r.Items {
		if o.Status == StatusOpen {
			out = append(out, o)
		}
	}
	return out
}

// Resolve marks one obligation attested or waived, writes the ADR that says
// why, and appends an audit event. The reason is required.
func Resolve(repo, id, status, reason string, lg *audit.Log) (adr string, err error) {
	reason = strings.Join(strings.Fields(reason), " ")
	if reason == "" {
		return "", ErrNoReason
	}
	if status != StatusAttested && status != StatusWaived {
		return "", ErrBadStatus
	}
	reg, err := Read(repo)
	if err != nil {
		return "", err
	}
	idx := -1
	for i, o := range reg.Items {
		if o.ID == id {
			idx = i
		}
	}
	if idx < 0 {
		return "", fmt.Errorf("%q: %w (run `go-anything obligations %s` first)", id, ErrUnknownID, repo)
	}
	adr, err = writeADR(repo, reg.Items[idx], status, reason, lg.Now())
	if err != nil {
		return "", err
	}
	reg.Items[idx].Status = status
	reg.Items[idx].ADR = filepath.ToSlash(adr)
	if err := write(repo, reg); err != nil {
		return "", err
	}
	if lg != nil {
		if err := lg.Append(audit.Event{Cmd: "obligations " + status, Unit: id, Pass: true, Detail: reason}); err != nil {
			return "", err
		}
	}
	return adr, nil
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func writeADR(repo string, o Obligation, status, reason string, now time.Time) (string, error) {
	dir := filepath.Join(layout.GoDir(repo), "decisions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("decisions: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("decisions: %w", err)
	}
	next := 1
	for _, e := range entries {
		var n int
		if _, scanErr := fmt.Sscanf(e.Name(), "%04d-", &n); scanErr == nil && n >= next {
			next = n + 1
		}
	}
	slug := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(status+"-"+o.ID), "-"), "-")
	if len(slug) > 60 {
		slug = strings.Trim(slug[:60], "-")
	}
	name := fmt.Sprintf("%04d-%s.md", next, slug)
	body := fmt.Sprintf("# %04d: %s %s\n\nStatus: %s\n\nDate: %s\n\nObligation: `%s` (%s, %s:%d)\n\n## Reason\n\n%s\n",
		next, status, o.ID, status, now.UTC().Format("2006-01-02"), o.ID, o.Family, o.File, o.Line, reason)
	path := filepath.Join(dir, name)
	if err := fsutil.WriteFileAtomic(path, []byte(body), 0o644); err != nil {
		return "", err
	}
	rel, _ := filepath.Rel(layout.GoDir(repo), path)
	return rel, nil
}
