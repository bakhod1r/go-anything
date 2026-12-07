package node

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/bakhod1r/go-anything/internal/lang"
)

func TestRepoFile(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(repo); err == nil {
		repo = resolved
	}
	url := func(p string) string { return "file://" + filepath.ToSlash(filepath.Join(repo, p)) }
	tests := []struct {
		name, url string
		want      string
		ok        bool
	}{
		{"inside", url("src/a.js"), "src/a.js", true},
		{"node_modules", url("node_modules/x/i.js"), "", false},
		{"nested node_modules", url("pkg/node_modules/x.js"), "", false},
		{"outside", "file:///elsewhere/a.js", "", false},
		{"builtin", "node:fs", "", false},
		{"empty", "", "", false},
	}
	for _, tc := range tests {
		got, ok := repoFile(repo, tc.url)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: %q, %v; want %q, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestAddCPUSplitsSelfAndTotal(t *testing.T) {
	t.Parallel()
	// root -> outer -> inner, recursion via outer -> outer2(outer)
	const profile = `{
	  "nodes": [
	    {"id":1,"callFrame":{"functionName":"(root)","url":"","lineNumber":-1},"children":[2]},
	    {"id":2,"callFrame":{"functionName":"outer","url":"file:///r/a.js","lineNumber":4},"children":[3,4]},
	    {"id":3,"callFrame":{"functionName":"inner","url":"file:///r/a.js","lineNumber":9},"children":[]},
	    {"id":4,"callFrame":{"functionName":"outer","url":"file:///r/a.js","lineNumber":4},"children":[]}
	  ],
	  "samples":[3,3,2,4],
	  "timeDeltas":[10,10,5,20]
	}`
	var cp cpuProfile
	if err := json.Unmarshal([]byte(profile), &cp); err != nil {
		t.Fatal(err)
	}
	acc := map[string]*lang.ProfileEntry{}
	get := func(file, name string, line int) *lang.ProfileEntry {
		k := file + ":" + name
		if acc[k] == nil {
			acc[k] = &lang.ProfileEntry{File: file, Func: name, Line: line}
		}
		return acc[k]
	}
	addCPU(&cp, func(u string) (string, bool) { return "a.js", u == "file:///r/a.js" }, get)
	inner, outer := acc["a.js:inner"], acc["a.js:outer"]
	if inner == nil || outer == nil {
		t.Fatalf("acc = %v", acc)
	}
	if inner.SelfNS != 20_000 || inner.TotalNS != 20_000 || inner.Line != 10 {
		t.Errorf("inner = %+v", inner)
	}
	// outer: self 5us (sample 3) + 20us (sample 4 on the recursive frame); total counts each sample once.
	if outer.SelfNS != 25_000 || outer.TotalNS != 45_000 || outer.Line != 5 {
		t.Errorf("outer = %+v", outer)
	}
}
