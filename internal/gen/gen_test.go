package gen

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/value"
)

func export(name string, params ...manifest.Param) manifest.Export {
	return manifest.Export{Name: name, GoName: strings.ToUpper(name[:1]) + name[1:], Params: params}
}

func param(name, hint string, optional bool, def string) manifest.Param {
	p := manifest.Param{Name: name, Hint: hint, Optional: optional}
	if def != "" {
		p.Default = json.RawMessage(def)
	}
	return p
}

func canon(in cases.Input) string { return in.Fn + value.Canonical(value.List(in.Args)) }

func TestHintPools(t *testing.T) {
	t.Parallel()
	tests := []struct {
		hint    string
		o       Options
		must    []string // canonical values that must appear
		mustNot []string
	}{
		{"string", Options{}, []string{`""`, `"Hello World"`, `"İ"`, `"null"`}, []string{`"\n"`}},
		{"string", Options{Regex: true}, []string{`"\n"`, `"a\nb"`}, nil},
		{"string?", Options{}, []string{`null`, `"a"`}, nil},
		{"number", Options{}, []string{`0.0`, `{"$t":"-0"}`, `0.5`, `{"$t":"nan"}`, `{"$t":"inf"}`, `1e+21`}, nil},
		{"number", Options{JS: true}, []string{`1`, `{"$t":"-0"}`, `0.5`, `{"$t":"int","v":"1000000000000000000000"}`}, []string{`1.0`}},
		{"float", Options{}, []string{`0.0`, `1.0`, `-1.5`}, []string{`1`}},
		{"int", Options{}, []string{`0`, `255`, `9007199254740993`}, []string{`0.5`}},
		{"bool", Options{}, []string{`true`, `false`}, nil},
		{"bytes", Options{}, []string{`{"$t":"bytes","b64":"YWJj"}`}, nil},
		{"dict", Options{}, []string{`{}`, `{"a":1}`}, nil},
		{"set", Options{}, []string{`{"$t":"set","items":[],"ordered":false}`}, nil},
		{"tuple", Options{}, []string{`{"$t":"tuple","items":[1,2]}`}, nil},
		{"list<int>", Options{}, []string{`[]`, `[0]`}, nil},
		{"list", Options{}, []string{`[]`}, nil},
		{"any", Options{}, []string{`null`, `true`, `"a"`, `[1,2,3]`, `{"a":1}`}, nil},
		{"function", Options{}, []string{`null`}, nil},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprintf("%s/%+v", tc.hint, tc.o), func(t *testing.T) {
			t.Parallel()
			have := map[string]bool{}
			for _, v := range hintPool(tc.hint, tc.o) {
				have[value.Canonical(v)] = true
			}
			for _, m := range tc.must {
				if !have[m] {
					t.Errorf("pool lacks %s", m)
				}
			}
			for _, m := range tc.mustNot {
				if have[m] {
					t.Errorf("pool has %s", m)
				}
			}
		})
	}
}

func TestPairwiseCoversEveryPair(t *testing.T) {
	t.Parallel()
	mk := func(n int) []value.V {
		out := make([]value.V, n)
		for i := range out {
			out[i] = value.Int(i)
		}
		return out
	}
	pools := [][]value.V{mk(6), mk(6), mk(6), mk(6)} // 1296 combinations
	rows := pairwise(pools, 100)
	if len(rows) > 100 || len(rows) < 36 {
		t.Fatalf("got %d rows", len(rows))
	}
	type pair struct{ a, b, x, y int64 }
	covered := map[pair]bool{}
	for _, r := range rows {
		for a := 0; a < 4; a++ {
			for b := a + 1; b < 4; b++ {
				covered[pair{int64(a), int64(b), int64(r[a].v.(value.Int)), int64(r[b].v.(value.Int))}] = true
			}
		}
	}
	want := 6 * 4 * 3 / 2 * 6 // pairs of params times value pairs
	if len(covered) != want {
		t.Errorf("covered %d pairs, want %d", len(covered), want)
	}
}

func TestPairwiseCaps(t *testing.T) {
	t.Parallel()
	pools := [][]value.V{make([]value.V, 20), make([]value.V, 20), make([]value.V, 20)}
	for _, p := range pools {
		for i := range p {
			p[i] = value.Int(i)
		}
	}
	if rows := pairwise(pools, 50); len(rows) != 50 {
		t.Errorf("got %d rows, want the cap 50", len(rows))
	}
	if rows := pairwise(pools[:1], 5); len(rows) != 5 {
		t.Errorf("one parameter: got %d rows, want 5", len(rows))
	}
	if rows := pairwise(nil, 5); len(rows) != 1 || len(rows[0]) != 0 {
		t.Errorf("no parameters: got %v", rows)
	}
}

func TestGenerate(t *testing.T) {
	t.Parallel()
	m := &manifest.Manifest{Exports: []manifest.Export{
		export("slug", param("s", "string", false, ""), param("sep", "string", true, `"-"`)),
		export("clamp", param("n", "number", false, "")),
		export("now"),
	}}
	a := Generate(m, Options{MaxCases: 40})
	b := Generate(m, Options{MaxCases: 40})
	if len(a) != len(b) {
		t.Fatalf("two runs differ in length: %d and %d", len(a), len(b))
	}
	for i := range a {
		if canon(a[i]) != canon(b[i]) {
			t.Fatalf("input %d differs: %s and %s", i, canon(a[i]), canon(b[i]))
		}
	}
	counts := map[string]int{}
	seen := map[string]bool{}
	var omitted, defaulted bool
	for _, in := range a {
		counts[in.Fn]++
		if seen[canon(in)] {
			t.Errorf("duplicate input %s", canon(in))
		}
		seen[canon(in)] = true
		if in.Source != cases.SourceGenerated {
			t.Errorf("source = %q", in.Source)
		}
		if in.Fn == "slug" && len(in.Args) == 1 {
			omitted = true
		}
		if in.Fn == "slug" && len(in.Args) == 2 && in.Args[1] == value.V(value.String("-")) {
			defaulted = true
		}
	}
	if counts["slug"] > 40 || counts["clamp"] != len(hintPool("number", Options{})) || counts["now"] != 1 {
		t.Errorf("counts = %v", counts)
	}
	if !omitted || !defaulted {
		t.Errorf("optional parameter: omitted=%v defaulted=%v", omitted, defaulted)
	}
}

func TestOmittedMiddleParameterGetsItsDefault(t *testing.T) {
	t.Parallel()
	e := export("f", param("a", "int", true, "5"), param("b", "int", false, ""))
	args := buildArgs(e, []choice{{omit: true}, {v: value.Int(9)}})
	if len(args) != 2 || args[0] != value.V(value.Int(5)) {
		t.Errorf("args = %v", args)
	}
	if got := buildArgs(e, []choice{{omit: true}, {omit: true}}); len(got) != 0 {
		t.Errorf("trailing omitted arguments kept: %v", got)
	}
	if v := defaultOf(param("x", "any", true, "")); v != value.V(value.Null{}) {
		t.Errorf("no default = %v", v)
	}
}

func TestDefaultJoinsPool(t *testing.T) {
	t.Parallel()
	pool := paramPool(param("n", "int", false, "777"), Options{})
	found := false
	for _, v := range pool {
		found = found || v == value.V(value.Int(777))
	}
	if !found {
		t.Error("declared default missing from the pool")
	}
}

func TestNormalizeJS(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want value.V }{
		{value.Float(3), value.Int(3)},
		{value.Float(0.5), value.Float(0.5)},
		{value.List{value.Float(2), value.Float(2.5)}, value.List{value.Int(2), value.Float(2.5)}},
		{value.String("x"), value.String("x")},
	}
	for _, tc := range tests {
		if got := normalize(tc.in, Options{JS: true}); value.Canonical(got) != value.Canonical(tc.want) {
			t.Errorf("normalize(%s) = %s, want %s", value.Canonical(tc.in), value.Canonical(got), value.Canonical(tc.want))
		}
	}
	if got := normalize(value.Float(3), Options{}); got != value.V(value.Float(3)) {
		t.Errorf("non-js normalize changed the value: %v", got)
	}
}

// jsLower and jsUpper are the JavaScript case mappings that Go's strings package gets wrong, the ones
// the verification runs found (docs/verification/js-change-case.md): final sigma, U+0130 and the sharp s.
func jsLower(s string) string {
	r := []rune(s)
	var b strings.Builder
	for i, c := range r {
		switch {
		case c == 0x130:
			b.WriteString("i̇")
		case c == 0x3a3 && i > 0 && unicode.IsLetter(r[i-1]) && (i+1 == len(r) || !unicode.IsLetter(r[i+1])):
			b.WriteRune(0x3c2)
		default:
			b.WriteString(strings.ToLower(string(c)))
		}
	}
	return b.String()
}

func jsUpper(s string) string { return strings.ReplaceAll(strings.ToUpper(s), "ß", "SS") }

func stringInputs(t *testing.T, o Options) []string {
	t.Helper()
	var out []string
	for _, v := range strs(o) {
		out = append(out, string(v.(value.String)))
	}
	return out
}

// TestGeneratedStringsSeparateANaiveCaseMappingPort is the regression for finding 9: the first
// change-case port used Go's strings.ToLower and strings.ToUpper and passed a recording of "", "a" and
// "Hello World". The generated strings must contain inputs on which that port differs from JavaScript.
func TestGeneratedStringsSeparateANaiveCaseMappingPort(t *testing.T) {
	t.Parallel()
	var finalSigma, dotted, sharpS bool
	for _, s := range stringInputs(t, Options{JS: true, Lang: "js"}) {
		if jsLower(s) != strings.ToLower(s) {
			if strings.ContainsRune(s, 0x3a3) {
				finalSigma = true
			}
			if strings.ContainsRune(s, 0x130) {
				dotted = true
			}
		}
		if jsUpper(s) != strings.ToUpper(s) && strings.ContainsRune(s, 0xdf) {
			sharpS = true
		}
	}
	if !finalSigma || !dotted || !sharpS {
		t.Errorf("final sigma=%v U+0130=%v sharp s=%v: a naive Go port would pass the recording", finalSigma, dotted, sharpS)
	}
}

func TestGeneratedStringsCoverBlanksAndAstralAndNUL(t *testing.T) {
	t.Parallel()
	have := map[string]bool{}
	for _, s := range stringInputs(t, Options{Lang: "rb"}) {
		have[s] = true
	}
	for _, want := range []string{"", " ", "\t", " \t\n ", " ", "\U0001F600", "a\x00b"} {
		if !have[want] {
			t.Errorf("no %q among the generated strings", want)
		}
	}
	for _, s := range stringInputs(t, Options{Lang: "c"}) {
		if strings.ContainsRune(s, 0) {
			t.Error("a C export got a string with a NUL in it")
		}
	}
}

func TestSourceLiteralsJoinTheStringPoolDeterministically(t *testing.T) {
	t.Parallel()
	lits := []string{"alpha", "beta", "gamma"}
	a := stringInputs(t, Options{Literals: lits})
	b := stringInputs(t, Options{Literals: lits})
	if strings.Join(a, "\x01") != strings.Join(b, "\x01") {
		t.Fatal("the pool differs between two runs with the same literals")
	}
	have := map[string]bool{}
	for _, s := range a {
		have[s] = true
	}
	for _, l := range lits {
		if !have[l] {
			t.Errorf("the literal %q is not in the pool", l)
		}
	}
	many := make([]string, 100)
	for i := range many {
		many[i] = fmt.Sprintf("lit%03d", i)
	}
	if got := len(stringInputs(t, Options{Literals: many})) - len(stringInputs(t, Options{})); got != MaxLiterals {
		t.Errorf("%d literals were added, want the cap %d", got, MaxLiterals)
	}
}

// TestAnyPoolHoldsTheValuesThatBrokeThePorts: Ruby's shelljoin port dropped NaN and Infinity inside a list,
// and its Float#to_s port failed on 1e20; both were found only by hand-made inputs.
func TestAnyPoolHoldsTheValuesThatBrokeThePorts(t *testing.T) {
	t.Parallel()
	var nanInList, bigFloat, nested bool
	for _, v := range hintPool("any", Options{}) {
		c := value.Canonical(v)
		nanInList = nanInList || (strings.HasPrefix(c, "[") && strings.Contains(c, `"$t":"nan"`))
		bigFloat = bigFloat || c == value.Canonical(value.Float(1e20))
		nested = nested || strings.Contains(c, `{"a":{"b":`)
	}
	if !nanInList || !bigFloat || !nested {
		t.Errorf("NaN in a list=%v 1e20=%v nested object=%v", nanInList, bigFloat, nested)
	}
	if !contains(hintPool("any", Options{JS: true}), value.Undefined{}) {
		t.Error("a JavaScript export is never called with undefined")
	}
}

func contains(pool []value.V, want value.V) bool {
	for _, v := range pool {
		if value.Canonical(v) == value.Canonical(want) {
			return true
		}
	}
	return false
}
