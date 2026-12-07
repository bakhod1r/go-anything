package registry

import (
	"testing"

	"github.com/bakhod1r/go-anything/internal/lang"
)

func TestDefaultHasEveryBuiltLanguage(t *testing.T) {
	t.Parallel()
	r := Default()
	for unit, want := range map[string]lang.ID{"a.js": lang.JS, "a.ts": lang.JS, "a.mjs": lang.JS, "a.py": lang.PY, "a.php": lang.PHP, "a.rb": lang.RB, "a.java": lang.JAVA, "a.kt": lang.KT, "a.cs": lang.CS, "a.c": lang.C, "a.cpp": lang.CPP, "a.cc": lang.CPP, "a.rs": lang.RS} {
		l, err := r.ByUnit(unit)
		if err != nil || l.ID() != want {
			t.Errorf("ByUnit(%q) = %v, %v", unit, l, err)
		}
	}
	if len(r.All()) != 10 {
		t.Errorf("registry has %d languages", len(r.All()))
	}
}
