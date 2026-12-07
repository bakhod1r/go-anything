package compare

import (
	"fmt"
	"math"
	"strings"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/value"
)

// Channel names where a difference was seen. When several channels differ, the
// first of these in order is reported.
const (
	ChanPanic    = "panic"
	ChanOutcome  = "outcome" // one side returned, the other threw
	ChanThrow    = "throw"
	ChanReturn   = "return"
	ChanArgsPost = "args_after"
	ChanStdout   = "stdout"
)

// Kinds of difference.
const (
	KindValue      = "value"
	KindType       = "type"
	KindKind       = "kind"
	KindMissingKey = "missing key"
	KindExtraKey   = "extra key"
	KindLength     = "length"
	KindText       = "text"
	KindKeyOrder   = "key order"
)

// Observed is what one side did for one call.
type Observed struct {
	Result    cases.Result
	ArgsAfter []value.V
	Stdout    string
	Panic     string // a recovered Go panic; never matches anything
}

// Options tune the comparison. The zero value is exact.
type Options struct {
	// Messages also compares error messages, not just error types.
	Messages bool
	// FloatTolerance t (0 <= t < 1) matches floats within t*max(|e|,|a|,1).
	FloatTolerance float64
	// IgnoreKeyOrder treats objects and maps with the same entries in any order as equal.
	IgnoreKeyOrder bool
	// Float32 says the floats of this call are float32: both sides are rounded to float32 first.
	Float32 bool
}

// maxTolerance is the largest tolerance accepted without allowLarge.
const maxTolerance = 1e-6

// Validate checks the tolerance range: 0 <= t < 1, and above 1e-6 only when
// allowLarge is set.
func (o Options) Validate(allowLarge bool) error {
	t := o.FloatTolerance
	switch {
	case math.IsNaN(t) || t < 0 || t >= 1:
		return fmt.Errorf("float tolerance %v must satisfy 0 <= t < 1", t)
	case t > maxTolerance && !allowLarge:
		return fmt.Errorf("float tolerance %v is above %v; pass --allow-large-tolerance to accept it", t, maxTolerance)
	}
	return nil
}

// At locates the first difference between an expected and an actual call.
type At struct {
	Channel      string  `json:"channel"`
	Path         string  `json:"path"`
	Kind         string  `json:"kind"`
	ExpectedType string  `json:"expected_type,omitempty"`
	ActualType   string  `json:"actual_type,omitempty"`
	Context      Context `json:"context"`
}

// Context shows the difference. For text it is a 16 character window on each
// side with the differing character wrapped in [[ ]]; for other kinds it is the
// shortened canonical value.
type Context struct {
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
}

func (a *At) String() string {
	return fmt.Sprintf("%s %s (%s): expected %s, got %s", a.Channel, a.Path, a.Kind, a.Context.Expected, a.Context.Actual)
}

// Compare returns nil when got matches want under o, and otherwise the first
// difference, checking the channels in order: panic, outcome, throw, return,
// args_after, stdout.
func Compare(want, got Observed, o Options) *At {
	if got.Panic != "" {
		return &At{Channel: ChanPanic, Path: "$", Kind: KindText, ExpectedType: "no panic", ActualType: "panic",
			Context: Context{Expected: "", Actual: shorten(got.Panic)}}
	}
	c := comparer{o: o}
	switch wantErr, gotErr := want.Result.IsErr(), got.Result.IsErr(); {
	case wantErr != gotErr:
		return &At{Channel: ChanOutcome, Path: "$", Kind: KindKind,
			ExpectedType: outcomeName(want.Result), ActualType: outcomeName(got.Result),
			Context: Context{Expected: describeResult(want.Result), Actual: describeResult(got.Result)}}
	case wantErr:
		if want.Result.Err.Type != got.Result.Err.Type {
			return &At{Channel: ChanThrow, Path: "$.type", Kind: KindType,
				ExpectedType: want.Result.Err.Type, ActualType: got.Result.Err.Type,
				Context: Context{Expected: want.Result.Err.Type, Actual: got.Result.Err.Type}}
		}
		if o.Messages && want.Result.Err.Message != got.Result.Err.Message {
			return textAt(ChanThrow, "$.message", want.Result.Err.Message, got.Result.Err.Message)
		}
	default:
		if at := c.values(ChanReturn, "$", want.Result.OK, got.Result.OK); at != nil {
			return at
		}
	}
	if at := c.values(ChanArgsPost, "$", value.List(want.ArgsAfter), value.List(got.ArgsAfter)); at != nil {
		return at
	}
	if want.Stdout != got.Stdout {
		return textAt(ChanStdout, "$", want.Stdout, got.Stdout)
	}
	return nil
}

func outcomeName(r cases.Result) string {
	if r.IsErr() {
		return "throw"
	}
	return "return"
}

func describeResult(r cases.Result) string {
	if r.IsErr() {
		return shorten(r.Err.Type + ": " + r.Err.Message)
	}
	return shorten(value.Canonical(r.OK))
}

// comparer carries the options through the recursive comparison.
type comparer struct{ o Options }

func (c comparer) values(channel, path string, want, got value.V) *At {
	if want == nil {
		want = value.Null{}
	}
	if got == nil {
		got = value.Null{}
	}
	if at := c.compare(path, want, got); at != nil {
		at.Channel = channel
		return at
	}
	return nil
}

func (c comparer) compare(path string, want, got value.V) *At {
	if wt, gt := value.TypeName(want), value.TypeName(got); wt != gt {
		return &At{Path: path, Kind: KindKind, ExpectedType: wt, ActualType: gt, Context: leafContext(want, got)}
	}
	switch w := want.(type) {
	case value.Float:
		if !c.floatsMatch(float64(w), float64(got.(value.Float))) {
			return valueAt(path, want, got)
		}
	case value.String:
		if g := got.(value.String); w != g {
			return textAt("", path, string(w), string(g))
		}
	case value.Date:
		if !w.T.Equal(got.(value.Date).T) {
			return valueAt(path, want, got)
		}
	case value.Wide:
		if g, ok := got.(value.Wide); !ok || w.N.Cmp(g.N) != 0 {
			return valueAt(path, want, got)
		}
	case value.List:
		return c.seq(path, w, got.(value.List))
	case value.Tuple:
		return c.seq(path, w, got.(value.Tuple))
	case value.Set:
		return c.set(path, w, got.(value.Set))
	case value.Object:
		return c.object(path, w, got.(value.Object))
	case value.Map:
		return c.mapping(path, w, got.(value.Map))
	case value.Instance:
		g := got.(value.Instance)
		if w.Class != g.Class {
			return &At{Path: path, Kind: KindType, ExpectedType: w.Class, ActualType: g.Class,
				Context: Context{Expected: w.Class, Actual: g.Class}}
		}
		return c.object(path, w.Fields, g.Fields)
	default: // null, undefined, bool, int, bigint, bytes
		if value.Canonical(want) != value.Canonical(got) {
			return valueAt(path, want, got)
		}
	}
	return nil
}

func (c comparer) floatsMatch(e, a float64) bool {
	if c.o.Float32 {
		e, a = float64(float32(e)), float64(float32(a))
	}
	switch {
	case math.IsNaN(e) || math.IsNaN(a):
		return math.IsNaN(e) && math.IsNaN(a)
	case e == 0 && a == 0:
		return math.Signbit(e) == math.Signbit(a)
	case e == a:
		return true
	case math.IsInf(e, 0) || math.IsInf(a, 0):
		return false
	}
	t := c.o.FloatTolerance
	if math.IsNaN(t) || t <= 0 || t >= 1 {
		return false // an invalid tolerance fails closed
	}
	return math.Abs(e-a) <= t*math.Max(math.Max(math.Abs(e), math.Abs(a)), 1)
}

func (c comparer) seq(path string, want, got []value.V) *At {
	if len(want) != len(got) {
		return lengthAt(path, len(want), len(got))
	}
	for i := range want {
		if at := c.compare(fmt.Sprintf("%s[%d]", path, i), want[i], got[i]); at != nil {
			return at
		}
	}
	return nil
}

func (c comparer) set(path string, want, got value.Set) *At {
	if len(want.Items) != len(got.Items) {
		return lengthAt(path, len(want.Items), len(got.Items))
	}
	if want.Ordered {
		return c.seq(path, want.Items, got.Items)
	}
	counts := map[string]int{}
	for _, it := range want.Items {
		counts[value.Canonical(it)]++
	}
	for _, it := range got.Items {
		counts[value.Canonical(it)]--
	}
	var missing, extra string
	for k, n := range counts {
		switch {
		case n > 0 && (missing == "" || k < missing):
			missing = k
		case n < 0 && (extra == "" || k < extra):
			extra = k
		}
	}
	if missing == "" && extra == "" {
		return nil
	}
	return &At{Path: path, Kind: KindValue, ExpectedType: "set", ActualType: "set",
		Context: Context{Expected: shorten(missing), Actual: shorten(extra)}}
}

// keyed is one entry of an object or map, keyed by a comparable text.
type keyed struct {
	key  string
	path string
	val  value.V
}

func (c comparer) object(path string, want, got value.Object) *At {
	w := make([]keyed, len(want.Entries))
	for i, e := range want.Entries {
		w[i] = keyed{e.Key, path + keyPath(e.Key), e.Value}
	}
	g := make([]keyed, len(got.Entries))
	for i, e := range got.Entries {
		g[i] = keyed{e.Key, path + keyPath(e.Key), e.Value}
	}
	return c.entries(path, w, g)
}

func (c comparer) mapping(path string, want, got value.Map) *At {
	build := func(ps []value.Pair) []keyed {
		out := make([]keyed, len(ps))
		for i, p := range ps {
			k := value.Canonical(p.Key)
			out[i] = keyed{k, path + "{" + k + "}", p.Value}
		}
		return out
	}
	return c.entries(path, build(want.Pairs), build(got.Pairs))
}

func (c comparer) entries(path string, want, got []keyed) *At {
	gotBy := make(map[string]keyed, len(got))
	for _, g := range got {
		gotBy[g.key] = g
	}
	wantBy := make(map[string]bool, len(want))
	for _, w := range want {
		wantBy[w.key] = true
	}
	for _, w := range want {
		if _, ok := gotBy[w.key]; !ok {
			return &At{Path: w.path, Kind: KindMissingKey, Context: Context{Expected: shorten(w.key), Actual: ""}}
		}
	}
	for _, g := range got {
		if !wantBy[g.key] {
			return &At{Path: g.path, Kind: KindExtraKey, Context: Context{Expected: "", Actual: shorten(g.key)}}
		}
	}
	if !c.o.IgnoreKeyOrder {
		for i := range want {
			if want[i].key != got[i].key {
				return &At{Path: path, Kind: KindKeyOrder, Context: Context{
					Expected: shorten(joinKeys(want)), Actual: shorten(joinKeys(got))}}
			}
		}
	}
	for _, w := range want {
		if at := c.compare(w.path, w.val, gotBy[w.key].val); at != nil {
			return at
		}
	}
	return nil
}

func joinKeys(ks []keyed) string {
	parts := make([]string, len(ks))
	for i, k := range ks {
		parts[i] = k.key
	}
	return strings.Join(parts, ",")
}

// keyPath renders an object key as a path step: ".name" for identifiers and
// ["any key"] for everything else.
func keyPath(k string) string {
	if k != "" && isIdent(k) {
		return "." + k
	}
	b, err := value.AppendString(nil, k)
	if err != nil {
		return "[?]"
	}
	return "[" + string(b) + "]"
}

func isIdent(s string) bool {
	for i, r := range s {
		letter := r == '_' || r == '$' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func lengthAt(path string, want, got int) *At {
	return &At{Path: path, Kind: KindLength, Context: Context{Expected: fmt.Sprint(want), Actual: fmt.Sprint(got)}}
}

func valueAt(path string, want, got value.V) *At {
	return &At{Path: path, Kind: KindValue, ExpectedType: value.TypeName(want), ActualType: value.TypeName(got), Context: leafContext(want, got)}
}

func leafContext(want, got value.V) Context {
	return Context{Expected: shorten(value.Canonical(want)), Actual: shorten(value.Canonical(got))}
}

// contextWidth is the number of characters shown on each side of a text difference.
const contextWidth = 16

// textAt builds a text difference with a window around the first differing
// character, wrapped in [[ ]].
func textAt(channel, path, want, got string) *At {
	w, g := []rune(want), []rune(got)
	i := 0
	for i < len(w) && i < len(g) && w[i] == g[i] {
		i++
	}
	return &At{Channel: channel, Path: path, Kind: KindText, ExpectedType: "string", ActualType: "string",
		Context: Context{Expected: window(w, i), Actual: window(g, i)}}
}

// window shows contextWidth characters of r around position i, marking r[i].
// When i is past the end the marker is empty and sits at the end.
func window(r []rune, i int) string {
	start := max(0, i-contextWidth/2)
	end := min(len(r), start+contextWidth)
	if i >= len(r) {
		return string(r[start:min(len(r), i)]) + "[[]]"
	}
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(r[start:i]))
	b.WriteString("[[" + string(r[i]) + "]]")
	if i+1 < end {
		b.WriteString(string(r[i+1 : end]))
	}
	if end < len(r) {
		b.WriteString("…")
	}
	return b.String()
}

// shorten cuts s to 2*contextWidth runes.
func shorten(s string) string {
	r := []rune(s)
	if len(r) <= 2*contextWidth {
		return s
	}
	return string(r[:2*contextWidth]) + "…"
}
