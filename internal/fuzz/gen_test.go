package fuzz

import (
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/value"
)

func exportOf(hints ...string) manifest.Export {
	e := manifest.Export{Name: "f"}
	for i, h := range hints {
		opt := strings.HasSuffix(h, "!")
		e.Params = append(e.Params, manifest.Param{Name: string(rune('a' + i)), Hint: strings.TrimSuffix(h, "!"), Optional: opt})
	}
	return e
}

func TestSameSeedSameInputs(t *testing.T) {
	t.Parallel()
	e := exportOf("string", "number", "list<int>", "dict", "any")
	canon := func(seed uint64) string {
		g := newGen(seed, false)
		var b strings.Builder
		for i := 0; i < 50; i++ {
			b.WriteString(value.Canonical(value.List(g.args(e))) + "\n")
		}
		return b.String()
	}
	first, second := canon(1), canon(1)
	if first != second {
		t.Error("the same seed gave different inputs")
	}
	if first == canon(2) {
		t.Error("two seeds gave the same inputs")
	}
}

func TestArgsFollowTheHintsAndOptionalParams(t *testing.T) {
	t.Parallel()
	e := exportOf("string", "int!", "bool!")
	g := newGen(7, false)
	lengths := map[int]bool{}
	for i := 0; i < 200; i++ {
		args := g.args(e)
		lengths[len(args)] = true
		if _, ok := args[0].(value.String); !ok {
			t.Fatalf("param a = %T, want a string", args[0])
		}
		if len(args) > 1 {
			if _, ok := args[1].(value.Int); !ok {
				t.Fatalf("param b = %T, want an int", args[1])
			}
		}
		if len(args) > 2 {
			if _, ok := args[2].(value.Bool); !ok {
				t.Fatalf("param c = %T, want a bool", args[2])
			}
		}
	}
	for n := 1; n <= 3; n++ {
		if !lengths[n] {
			t.Errorf("never produced %d arguments", n)
		}
	}
}

func TestJavaScriptNumbersAreIntegersWhenIntegral(t *testing.T) {
	t.Parallel()
	e := exportOf("number")
	js, other := newGen(3, true), newGen(3, false)
	sawInt, sawFloat := false, false
	for i := 0; i < 500; i++ {
		switch js.args(e)[0].(type) {
		case value.Int:
			sawInt = true
		case value.Float:
			sawFloat = true
		}
		if _, isInt := other.args(e)[0].(value.Int); isInt {
			t.Fatal("a non-JS generator made an int for a number hint")
		}
	}
	if !sawInt || !sawFloat {
		t.Errorf("int %v float %v", sawInt, sawFloat)
	}
}

func TestStringsAreValidUTF8(t *testing.T) {
	t.Parallel()
	g := newGen(11, false)
	for i := 0; i < 500; i++ {
		s := string(g.str().(value.String))
		for _, r := range s {
			if r == '�' {
				t.Fatalf("invalid UTF-8 in %q", s)
			}
		}
	}
}
