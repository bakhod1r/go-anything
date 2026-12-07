package compare

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// Mismatch is one failed case.
type Mismatch struct {
	Fn     string
	CaseID string
	At     *At
}

// Group collects mismatches that share a cause: the same function, channel,
// path (with indexes removed) and kind.
type Group struct {
	ID      string   `json:"id"` // 6 hex digits, stable across runs
	Fn      string   `json:"fn"`
	Channel string   `json:"channel"`
	Path    string   `json:"path"`
	Kind    string   `json:"kind"`
	Count   int      `json:"count"`
	CaseIDs []string `json:"case_ids"` // in input order
	First   *At      `json:"first"`    // the first mismatch of the group
}

// Groups groups mismatches and orders the groups largest first. Ties break by
// function, channel, path, kind, so the order never depends on map iteration.
func Groups(ms []Mismatch) []Group {
	byKey := map[string]*Group{}
	var order []string
	for _, m := range ms {
		path := StripIndexes(m.At.Path)
		key := strings.Join([]string{m.Fn, m.At.Channel, path, m.At.Kind}, "\x00")
		g, ok := byKey[key]
		if !ok {
			sum := sha256.Sum256([]byte(key))
			g = &Group{ID: hex.EncodeToString(sum[:3]), Fn: m.Fn, Channel: m.At.Channel, Path: path, Kind: m.At.Kind, First: m.At}
			byKey[key] = g
			order = append(order, key)
		}
		g.Count++
		g.CaseIDs = append(g.CaseIDs, m.CaseID)
	}
	out := make([]Group, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return strings.Join([]string{a.Fn, a.Channel, a.Path, a.Kind}, "\x00") < strings.Join([]string{b.Fn, b.Channel, b.Path, b.Kind}, "\x00")
	})
	return out
}

// StripIndexes turns "$.items[2].name" into "$.items[].name". Quoted keys such
// as ["a b"] and map keys in {} are left alone.
func StripIndexes(path string) string {
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		if path[i] != '[' {
			b.WriteByte(path[i])
			continue
		}
		j := i + 1
		for j < len(path) && path[j] >= '0' && path[j] <= '9' {
			j++
		}
		if j > i+1 && j < len(path) && path[j] == ']' {
			b.WriteString("[]")
			i = j
			continue
		}
		b.WriteByte('[')
	}
	return b.String()
}
