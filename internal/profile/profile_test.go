package profile

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/langtest"
)

func registry() *lang.Registry {
	return lang.NewRegistry(&langtest.Fake{LangID: lang.JS, Extensions: []string{".js", ".py"}})
}

func TestRankOrdersAndAdvises(t *testing.T) {
	t.Parallel()
	raw := []lang.ProfileEntry{
		{File: "src/cheap.js", Func: "tiny", Calls: 1_000_000, SelfNS: 10e6, TotalNS: 20e6}, // 50 ns per call
		{File: "src/big.js", Func: "heavy", Calls: 10, SelfNS: 30e6, TotalNS: 90e6},         // 9 ms per call
		{File: "src/slug.test.js", Func: "t", Calls: 1, SelfNS: 500e6, TotalNS: 500e6},      // the hottest file is a test
		{File: "bench/run.js", Func: "loop", Calls: 1, SelfNS: 400e6, TotalNS: 400e6},       // named by the workload
		{File: "src/none.js", Func: "never", Calls: 0, SelfNS: 1e6, TotalNS: 1e6},           // no call count
		{File: "notes.txt", Func: "x", Calls: 1, SelfNS: 900e6, TotalNS: 900e6},             // no plugin serves it
	}
	rep := Rank(registry(), lang.JS, []string{"node", "bench/run.js"}, raw)
	if rep.Format != Format || rep.Hottest != "src/big.js" {
		t.Fatalf("hottest = %q (format %q)", rep.Hottest, rep.Format)
	}
	if rep.Entries[0].Func != "x" || rep.Entries[1].Func != "t" {
		t.Errorf("entries are not ordered by self time: %+v", rep.Entries[:2])
	}
	by := map[string]Entry{}
	for _, e := range rep.Entries {
		by[e.Func] = e
	}
	if !strings.HasPrefix(by["tiny"].Advice, "port with callers") || by["tiny"].PerCallUS >= BridgeCostUS {
		t.Errorf("tiny = %+v", by["tiny"])
	}
	if !strings.HasPrefix(by["heavy"].Advice, "port it alone") || by["heavy"].PerCallUS < 9000-1 {
		t.Errorf("heavy = %+v", by["heavy"])
	}
	if !strings.Contains(by["never"].Advice, "no call count") {
		t.Errorf("never = %+v", by["never"])
	}
	if by["heavy"].SelfMS != 30 || by["heavy"].TotalMS != 90 {
		t.Errorf("milliseconds = %+v", by["heavy"])
	}
	// Same input, same output.
	again := Rank(registry(), lang.JS, []string{"node", "bench/run.js"}, raw)
	if len(again.Entries) != len(rep.Entries) || again.Entries[3] != rep.Entries[3] {
		t.Error("Rank is not deterministic")
	}
}

func TestRankWithNothingPortable(t *testing.T) {
	t.Parallel()
	rep := Rank(registry(), lang.JS, []string{"node", "a.js"}, []lang.ProfileEntry{{File: "a.js", Func: "f", Calls: 1, SelfNS: 1}})
	if rep.Hottest != "" || len(rep.Units) != 1 {
		t.Errorf("rep = %+v", rep)
	}
	var b bytes.Buffer
	if err := rep.WriteText(&b, 5); err != nil || !strings.Contains(b.String(), "hottest unit: none") {
		t.Errorf("text = %q, %v", b.String(), err)
	}
	empty := Rank(registry(), lang.JS, []string{"node", "a.js"}, nil)
	b.Reset()
	if err := empty.WriteText(&b, 5); err != nil || !strings.Contains(b.String(), "no function of the repo ran long enough") {
		t.Errorf("empty text = %q, %v", b.String(), err)
	}
}

func TestRunRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := Run(ctx, registry(), Options{Repo: "."}); err == nil {
		t.Error("an empty workload was accepted")
	}
	// The fake plugin cannot profile.
	if _, err := Run(ctx, registry(), Options{Repo: ".", Cmd: []string{"node", "x.js"}, Lang: "js"}); !errors.Is(err, lang.ErrUnsupported) {
		t.Errorf("a plugin without a profiler: %v", err)
	}
	tests := map[string]string{
		"ruby": "stackprof", "php": "Xdebug", "java": "Flight Recorder", "dotnet": "dotnet-trace", "cargo": "perf", "make": "perf",
	}
	for program, want := range tests {
		_, err := Run(ctx, registry(), Options{Repo: ".", Cmd: []string{program, "x"}})
		if !errors.Is(err, ErrNoLanguage) || !errors.Is(err, lang.ErrUnsupported) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", program, err)
		}
	}
}
