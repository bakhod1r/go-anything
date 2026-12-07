package profile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/lang"
)

// Format names the JSON shape of a Report.
const Format = "go-anything/profile@1"

// BridgeCostUS is the round trip one call pays to reach a bridged Go port, in
// microseconds. Functions cheaper than this per call are better ported together
// with their callers.
const BridgeCostUS = 50

// ErrNoLanguage reports a workload whose language could not be told.
var ErrNoLanguage = errors.New("cannot tell the workload's language")

// Options configure Run.
type Options struct {
	Repo string
	Cmd  []string // the workload command line
	Lang string   // language id; empty means by the command's first word
}

// Entry is one hot function.
type Entry struct {
	File      string  `json:"file"`
	Func      string  `json:"func"`
	Line      int     `json:"line"`
	Calls     int64   `json:"calls"`
	SelfMS    float64 `json:"self_ms"`
	TotalMS   float64 `json:"total_ms"`
	PerCallUS float64 `json:"per_call_us"`
	Advice    string  `json:"advice"`
}

// Unit sums the entries of one file.
type Unit struct {
	File    string  `json:"file"`
	SelfMS  float64 `json:"self_ms"`
	TotalMS float64 `json:"total_ms"`
	Calls   int64   `json:"calls"`
}

// Report is the result of a profile run.
type Report struct {
	Format  string   `json:"format"`
	Lang    string   `json:"lang"`
	Command []string `json:"command"`
	Entries []Entry  `json:"entries"`
	Units   []Unit   `json:"units"`
	Hottest string   `json:"hottest"` // the unit to port first, or ""
}

// Run profiles the workload in o.Repo.
func Run(ctx context.Context, reg *lang.Registry, o Options) (*Report, error) {
	if len(o.Cmd) == 0 {
		return nil, errors.New("profile: no workload given; pass it after --")
	}
	l, err := pick(reg, o)
	if err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	p, ok := l.(lang.Profiler)
	if !ok {
		return nil, fmt.Errorf("profile %s: %w", l.ID(), lang.ErrUnsupported)
	}
	raw, err := p.Profile(ctx, o.Repo, o.Cmd)
	if errors.Is(err, lang.ErrUnsupported) {
		return nil, fmt.Errorf("profile: %w; %s", err, useInstead(o.Cmd[0]))
	}
	if err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	return Rank(reg, l.ID(), o.Cmd, raw), nil
}

func pick(reg *lang.Registry, o Options) (lang.Language, error) {
	if o.Lang != "" {
		return reg.ByID(lang.ID(o.Lang))
	}
	for _, l := range reg.All() {
		if p, ok := l.(lang.Profiler); ok && p.Handles(o.Cmd[0]) {
			return l, nil
		}
	}
	return nil, fmt.Errorf("%w: %s; pass --lang js|py, or %s: %w", ErrNoLanguage, o.Cmd[0], useInstead(o.Cmd[0]), lang.ErrUnsupported)
}

// useInstead names the profiler to use for a language this phase cannot profile.
func useInstead(program string) string {
	switch strings.TrimSuffix(filepath.Base(program), ".exe") {
	case "ruby", "bundle", "rake":
		return "profile with stackprof"
	case "php":
		return "profile with Xdebug or SPX (go-anything does not read their output yet)"
	case "java", "kotlin", "gradle", "mvn":
		return "profile with JDK Flight Recorder (go-anything does not read its output yet)"
	case "dotnet":
		return "profile with dotnet-trace (go-anything does not read its output yet)"
	case "cargo", "rustc":
		return "profile with perf or cargo flamegraph"
	default:
		return "profile with perf or your language's own profiler"
	}
}

// Rank turns raw plugin entries into a report: functions ordered by self time,
// per-call cost and advice, files ordered the same way, and the hottest unit.
// Files named in the workload command and test files never count as units.
func Rank(reg *lang.Registry, id lang.ID, cmd []string, raw []lang.ProfileEntry) *Report {
	rep := &Report{Format: Format, Lang: string(id), Command: append([]string(nil), cmd...), Entries: []Entry{}, Units: []Unit{}}
	byFile := map[string]*Unit{}
	for _, e := range raw {
		ent := Entry{
			File: e.File, Func: e.Func, Line: e.Line, Calls: e.Calls,
			SelfMS: ms(e.SelfNS), TotalMS: ms(e.TotalNS),
		}
		ent.PerCallUS, ent.Advice = advise(e)
		rep.Entries = append(rep.Entries, ent)
		u := byFile[e.File]
		if u == nil {
			u = &Unit{File: e.File}
			byFile[e.File] = u
		}
		u.SelfMS += ent.SelfMS
		u.TotalMS += ent.TotalMS
		u.Calls += e.Calls
	}
	sort.SliceStable(rep.Entries, func(i, j int) bool {
		a, b := rep.Entries[i], rep.Entries[j]
		switch {
		case a.SelfMS != b.SelfMS:
			return a.SelfMS > b.SelfMS
		case a.Calls != b.Calls:
			return a.Calls > b.Calls
		case a.File != b.File:
			return a.File < b.File
		}
		return a.Func < b.Func
	})
	for _, u := range byFile {
		rep.Units = append(rep.Units, *u)
	}
	sort.Slice(rep.Units, func(i, j int) bool {
		a, b := rep.Units[i], rep.Units[j]
		if a.SelfMS != b.SelfMS {
			return a.SelfMS > b.SelfMS
		}
		if a.Calls != b.Calls {
			return a.Calls > b.Calls
		}
		return a.File < b.File
	})
	for _, u := range rep.Units {
		if portable(reg, u.File, cmd) {
			rep.Hottest = u.File
			break
		}
	}
	return rep
}

func ms(ns int64) float64 { return float64(ns) / 1e6 }

// advise returns the cost per call in microseconds and what to do about it.
func advise(e lang.ProfileEntry) (float64, string) {
	if e.Calls <= 0 {
		return 0, "no call count; run a workload that calls it more than once"
	}
	per := float64(e.TotalNS) / float64(e.Calls) / 1e3
	if per < BridgeCostUS {
		return per, fmt.Sprintf("port with callers: %.1f us per call is below the ~%d us the bridge adds to every call", per, BridgeCostUS)
	}
	return per, fmt.Sprintf("port it alone: %.1f us per call is well above the ~%d us the bridge adds", per, BridgeCostUS)
}

// portable reports whether file can be a unit: a plugin serves its extension,
// it is not a test file, and the workload command does not name it.
func portable(reg *lang.Registry, file string, cmd []string) bool {
	if _, err := reg.ByUnit(file); err != nil {
		return false
	}
	base := strings.ToLower(filepath.Base(file))
	for _, marker := range []string{".test.", ".spec.", "_test.", "test_", "conftest"} {
		if strings.Contains(base, marker) {
			return false
		}
	}
	for _, part := range strings.Split(filepath.ToSlash(file), "/") {
		if part == "test" || part == "tests" || part == "__tests__" {
			return false
		}
	}
	for _, arg := range cmd {
		if filepath.ToSlash(filepath.Clean(arg)) == file {
			return false
		}
	}
	return true
}

// WriteText prints the report for a terminal: the hottest functions first.
func (r *Report) WriteText(w io.Writer, top int) error {
	var b strings.Builder
	fmt.Fprintf(&b, "profile (%s): %s\n", r.Lang, strings.Join(r.Command, " "))
	if len(r.Entries) == 0 {
		b.WriteString("no function of the repo ran long enough to be seen\n")
	} else {
		fmt.Fprintf(&b, "%-34s %9s %10s %10s %10s\n", "function", "calls", "self ms", "total ms", "us/call")
		shown := r.Entries
		if top > 0 && len(shown) > top {
			shown = shown[:top]
		}
		for _, e := range shown {
			fmt.Fprintf(&b, "%-34s %9d %10.2f %10.2f %10.1f\n", e.File+":"+e.Func, e.Calls, e.SelfMS, e.TotalMS, e.PerCallUS)
			fmt.Fprintf(&b, "  %s\n", e.Advice)
		}
	}
	if r.Hottest != "" {
		fmt.Fprintf(&b, "hottest unit: %s\n", r.Hottest)
	} else {
		b.WriteString("hottest unit: none (no portable file of the repo showed up)\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}
