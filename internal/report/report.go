package report

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/audit"
	"github.com/bakhod1r/go-anything/internal/bench"
	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/diff"
	"github.com/bakhod1r/go-anything/internal/enable"
	"github.com/bakhod1r/go-anything/internal/fsutil"
	"github.com/bakhod1r/go-anything/internal/gate"
	"github.com/bakhod1r/go-anything/internal/layout"
)

// Dir is the report directory inside a unit directory.
const Dir = "report"

// Options configure Run.
type Options struct {
	UnitDir string
	Audit   *audit.Log // nil skips the audit event
}

// Result lists the files Run wrote.
type Result struct {
	Markdown string `json:"markdown"`
	Card     string `json:"card"`
}

// facts is everything the report says.
type facts struct {
	Unit, Path, Lang, Package string
	Cases, Dropped            int
	Exports                   []exportRow
	Kept                      []string
	Gate                      string // "pass", "fail" or "not run"
	GateDetail                string
	Diff                      string
	KnownDiffs                int
	Enabled                   bool
	Speed                     string
	Loosening                 string
}

type exportRow struct {
	Name, GoName string
	Cases, Errs  int
}

// Run writes the report of the unit in o.UnitDir.
func Run(ctx context.Context, o Options) (*Result, error) {
	unitDir, err := filepath.Abs(o.UnitDir)
	if err != nil {
		return nil, fmt.Errorf("report: %w", err)
	}
	f, err := collect(ctx, unitDir)
	if err != nil {
		return nil, fmt.Errorf("report %s: %w", filepath.Base(unitDir), err)
	}
	dir := filepath.Join(unitDir, Dir)
	if merr := os.MkdirAll(dir, 0o755); merr != nil {
		return nil, fmt.Errorf("report: %w", merr)
	}
	md, err := f.markdown()
	if err != nil {
		return nil, err
	}
	card, err := f.card()
	if err != nil {
		return nil, err
	}
	res := &Result{Markdown: filepath.Join(dir, "REPORT.md"), Card: filepath.Join(dir, "card.svg")}
	if err := fsutil.WriteFileAtomic(res.Markdown, md, 0o644); err != nil {
		return nil, err
	}
	if err := fsutil.WriteFileAtomic(res.Card, card, 0o644); err != nil {
		return nil, err
	}
	if o.Audit != nil {
		if err := o.Audit.Append(audit.Event{Cmd: "report", Unit: f.Unit, Pass: true, Detail: "wrote " + filepath.ToSlash(filepath.Join(Dir, "REPORT.md"))}); err != nil {
			return nil, err
		}
	}
	return res, nil
}

func collect(_ context.Context, unitDir string) (*facts, error) {
	m, err := bridge.LoadManifest(unitDir)
	if err != nil {
		return nil, err
	}
	repo := filepath.Clean(filepath.Join(unitDir, filepath.FromSlash(m.Repo)))
	f := &facts{Unit: filepath.Base(unitDir), Path: m.Unit, Lang: m.Lang, Package: m.Package, Gate: "not run", Diff: "not run", Speed: "not measured"}
	for _, k := range m.Kept {
		f.Kept = append(f.Kept, fmt.Sprintf("%s: %s", k.Name, k.Reason))
	}
	rows := map[string]*exportRow{}
	for _, e := range m.Exports {
		rows[e.FullName()] = &exportRow{Name: e.FullName(), GoName: e.GoName}
	}
	if file, err := os.Open(filepath.Join(unitDir, cases.CasesFile)); err == nil {
		defer func() { _ = file.Close() }()
		for c, rerr := range cases.Read(file) {
			if rerr != nil {
				return nil, rerr
			}
			f.Cases++
			if r, ok := rows[c.Fn]; ok {
				r.Cases++
				if c.Result.IsErr() {
					r.Errs++
				}
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(unitDir, cases.RecordedFromFile)); err == nil {
		if rf, perr := cases.ParseRecordedFrom(data); perr == nil {
			f.Dropped = rf.Dropped + rf.Nondeterministic
		}
	}
	for _, e := range m.Exports {
		f.Exports = append(f.Exports, *rows[e.FullName()])
	}
	sort.Slice(f.Exports, func(i, j int) bool { return f.Exports[i].Name < f.Exports[j].Name })

	if data, err := os.ReadFile(filepath.Join(unitDir, diff.KnownDiffsFile)); err == nil {
		if kd, kerr := compare.ReadKnownDiffs(bytes.NewReader(data)); kerr == nil {
			f.KnownDiffs = len(kd)
		}
	}
	var lastGate, lastDiff *audit.Event
	for e, err := range audit.Read(layout.AuditFile(repo)) {
		if err != nil {
			return nil, err
		}
		if e.Unit != f.Unit {
			continue
		}
		ev := e
		switch e.Cmd {
		case "gate":
			lastGate = &ev
		case "diff":
			lastDiff = &ev
		}
	}
	if lastGate != nil {
		f.Gate, f.GateDetail = "fail", lastGate.Detail
		if lastGate.Pass {
			f.Gate = "pass"
		}
		if i := strings.Index(lastGate.Detail, "gate loosened"); i >= 0 {
			f.Loosening = lastGate.Detail[i:]
		}
	}
	if lastDiff != nil {
		f.Diff = lastDiff.Detail
	}
	if st, ok, _ := gate.ReadState(unitDir); ok {
		f.GateDetail = strings.TrimSpace(f.GateDetail + fmt.Sprintf(" (%d tests, %d assertions)", st.Tests, st.Asserts))
	}
	if r, ok, err := bench.Read(unitDir); err == nil && ok {
		f.Speed = r.SummaryString
	}
	f.Enabled, _ = enable.Enabled(unitDir)
	return f, nil
}

func (f *facts) markdown() ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# Report: %s\n\n", f.Unit)
	fmt.Fprintf(&b, "Original `%s` (%s), ported to the Go package `%s`.\n\n", f.Path, f.Lang, f.Package)
	b.WriteString("## Status\n\n")
	fmt.Fprintf(&b, "- Recording: %d cases", f.Cases)
	if f.Dropped > 0 {
		fmt.Fprintf(&b, " (%d inputs dropped or nondeterministic)", f.Dropped)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "- Last diff: %s\n", f.Diff)
	fmt.Fprintf(&b, "- Last gate: %s", f.Gate)
	if f.GateDetail != "" {
		fmt.Fprintf(&b, " (%s)", f.GateDetail)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "- Known differences: %d\n", f.KnownDiffs)
	fmt.Fprintf(&b, "- Speed: %s\n", f.Speed)
	enabled := "no"
	if f.Enabled {
		enabled = "yes, the original calls the Go port"
	}
	fmt.Fprintf(&b, "- Enabled: %s\n\n", enabled)
	if f.Loosening != "" {
		fmt.Fprintf(&b, "The gate was loosened: %s\n\n", f.Loosening)
	}
	b.WriteString("## Exports\n\n| Export | Go function | Cases | Error cases |\n|---|---|---|---|\n")
	for _, e := range f.Exports {
		fmt.Fprintf(&b, "| `%s` | `%s` | %d | %d |\n", e.Name, e.GoName, e.Cases, e.Errs)
	}
	if len(f.Kept) > 0 {
		b.WriteString("\n## Kept in the original\n\n")
		for _, k := range f.Kept {
			fmt.Fprintf(&b, "- %s\n", k)
		}
	}
	return b.Bytes(), nil
}

func esc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-3]) + "..."
}

// card draws a small summary image.
func (f *facts) card() ([]byte, error) {
	gateColor := "#9a6700"
	switch f.Gate {
	case "pass":
		gateColor = "#1a7f37"
	case "fail":
		gateColor = "#cf222e"
	}
	enabled := "off"
	if f.Enabled {
		enabled = "on"
	}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="600" height="220" viewBox="0 0 600 220" role="img" aria-label="` + esc("go-anything report for "+f.Unit) + `">` + "\n")
	b.WriteString(`  <rect width="600" height="220" rx="10" fill="#ffffff" stroke="#d0d7de"/>` + "\n")
	b.WriteString(`  <rect width="600" height="8" rx="4" fill="` + gateColor + `"/>` + "\n")
	fmt.Fprintf(&b, `  <text x="24" y="56" font-family="monospace" font-size="22" font-weight="bold" fill="#1f2328">%s</text>`+"\n", esc(clip(f.Unit, 40)))
	fmt.Fprintf(&b, `  <text x="24" y="82" font-family="sans-serif" font-size="14" fill="#59636e">%s</text>`+"\n", esc(fmt.Sprintf("%s to Go, package %s", f.Lang, f.Package)))
	fmt.Fprintf(&b, `  <text x="24" y="122" font-family="sans-serif" font-size="16" fill="#1f2328">%s</text>`+"\n", esc(fmt.Sprintf("%d recorded cases, %d exports", f.Cases, len(f.Exports))))
	fmt.Fprintf(&b, `  <text x="24" y="150" font-family="sans-serif" font-size="16" fill="%s">%s</text>`+"\n", gateColor, esc("gate: "+f.Gate))
	fmt.Fprintf(&b, `  <text x="24" y="178" font-family="sans-serif" font-size="14" fill="#59636e">%s</text>`+"\n", esc(clip("speed: "+f.Speed, 78)))
	fmt.Fprintf(&b, `  <text x="24" y="202" font-family="sans-serif" font-size="14" fill="#59636e">%s</text>`+"\n", esc("enabled: "+enabled))
	b.WriteString("</svg>\n")
	return b.Bytes(), nil
}
