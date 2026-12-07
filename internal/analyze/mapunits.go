package analyze

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bakhod1r/go-anything/internal/bridge"
	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/diff"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/layout"
	"github.com/bakhod1r/go-anything/internal/record"
)

// MapEntry is one bridged unit as `map` shows it.
type MapEntry struct {
	Dir       string `json:"dir"`
	Unit      string `json:"unit"`
	Lang      string `json:"lang"`
	Exports   int    `json:"exports"`
	Cases     int    `json:"cases"`
	Recording string `json:"recording"` // none, ok, stale, tampered or empty
	LastDiff  string `json:"last_diff"` // "passed/total" or "-"
	Stale     bool   `json:"stale"`
}

// MapUnits lists the bridged units of repo, by directory name.
func MapUnits(ctx context.Context, reg *lang.Registry, repo string) ([]MapEntry, error) {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return nil, fmt.Errorf("map: %w", err)
	}
	entries, err := os.ReadDir(layout.GoDir(repo))
	if errors.Is(err, fs.ErrNotExist) {
		return []MapEntry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("map %s: %w", repo, err)
	}
	out := []MapEntry{}
	for _, e := range entries {
		dir := filepath.Join(layout.GoDir(repo), e.Name())
		if !e.IsDir() {
			continue
		}
		m, err := bridge.LoadManifest(dir)
		if errors.Is(err, bridge.ErrNotBridged) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("map %s: %w", e.Name(), err)
		}
		me := MapEntry{Dir: e.Name(), Unit: m.Unit, Lang: m.Lang, Exports: len(m.Exports), Recording: "none", LastDiff: "-"}
		l, err := reg.ByID(lang.ID(m.Lang))
		if err != nil {
			return nil, err
		}
		if _, rtErr := l.Runtime(); rtErr == nil {
			fp, _, err := record.Fingerprint(ctx, l, repo, m.Unit)
			if err != nil {
				return nil, err
			}
			ver, err := cases.Verify(os.DirFS(dir), fp)
			switch {
			case err == nil:
				me.Recording, me.Cases = "ok", ver.Total
			case errors.Is(err, cases.ErrStale):
				me.Recording, me.Stale = "stale", true
			case errors.Is(err, cases.ErrTampered):
				me.Recording = "tampered"
			case errors.Is(err, cases.ErrEmpty):
				me.Recording = "empty"
			case errors.Is(err, cases.ErrMissing):
			default:
				return nil, fmt.Errorf("map %s: %w", e.Name(), err)
			}
		} else {
			me.Recording = "unknown (runtime missing)"
		}
		if trend, err := diff.ReadTrend(dir); err == nil && len(trend) > 0 {
			last := trend[len(trend)-1]
			me.LastDiff = fmt.Sprintf("%d/%d", last.Passed, last.Total)
		}
		out = append(out, me)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dir < out[j].Dir })
	return out, nil
}

// WriteMap prints the map as a table.
func WriteMap(w io.Writer, entries []MapEntry) error {
	var b strings.Builder
	if len(entries) == 0 {
		b.WriteString("no bridged units; run `go-anything bridge <repo> <unit>`\n")
	}
	for _, e := range entries {
		fmt.Fprintf(&b, "%-20s %-3s %-28s exports=%-3d cases=%-4d recording=%-9s last diff=%s\n", e.Dir, e.Lang, e.Unit, e.Exports, e.Cases, e.Recording, e.LastDiff)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
