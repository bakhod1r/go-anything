package gen

import (
	"math"
	"math/big"
	"strings"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/lang"
	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/value"
)

// DefaultMaxCases is the cap per export when Options.MaxCases is zero.
const DefaultMaxCases = 256

// Options tune generation.
type Options struct {
	MaxCases int  // per export; zero means DefaultMaxCases
	Regex    bool // the unit uses regular expressions: add strings that stress them
	JS       bool // JavaScript has one number type: integral floats become integers
	// Lang is the manifest language id. Languages with fixed-width integers get
	// integer pools that fit the parameter's width, plus its boundaries.
	Lang string
	// Literals are string literals read from the unit's own source. They join the
	// string pool: a function that matches, splits or looks up its own constants is
	// exercised with exactly those constants. Pass them sorted; the generator takes
	// the first MaxLiterals, so the same source gives the same inputs.
	Literals []string

	intType string // the Go integer type of the parameter being pooled, or ""
}

// Generate returns the inputs for every export of m, in export order. Each
// export gets the pairwise combinations of its parameters' pools, at most
// Options.MaxCases of them.
func Generate(m *manifest.Manifest, o Options) []cases.Input {
	limit := o.MaxCases
	if limit <= 0 {
		limit = DefaultMaxCases
	}
	var out []cases.Input
	for _, e := range m.Exports {
		out = append(out, forExport(e, o, limit)...)
	}
	return out
}

func forExport(e manifest.Export, o Options, limit int) []cases.Input {
	pools := make([][]value.V, len(e.Params))
	for i, p := range e.Params {
		pools[i] = paramPool(p, o)
	}
	rows := pairwise(pools, limit)
	seen := map[string]bool{}
	var out []cases.Input
	for _, row := range rows {
		args := buildArgs(e, row)
		key := value.Canonical(value.List(args))
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, cases.Input{Fn: e.FullName(), Args: args, Source: cases.SourceGenerated})
	}
	return out
}

// buildArgs turns a row of pool choices into call arguments. Parameter i's
// pool starts with a "leave out" entry when it is optional, which is a nil
// slot in the pool.
func buildArgs(e manifest.Export, row []choice) []value.V {
	last := len(row)
	for last > 0 && row[last-1].omit {
		last--
	}
	args := make([]value.V, last)
	for i := 0; i < last; i++ {
		if row[i].omit {
			args[i] = defaultOf(e.Params[i])
			continue
		}
		args[i] = row[i].v
	}
	return args
}

func defaultOf(p manifest.Param) value.V {
	if len(p.Default) > 0 {
		if v, err := value.Unmarshal(p.Default); err == nil {
			return v
		}
	}
	return value.Null{}
}

func paramPool(p manifest.Param, o Options) []value.V {
	if t, ok := lang.IntWidth(o.Lang, p.Native); ok {
		o.intType = t
	}
	pool := hintPool(p.Hint, o)
	if len(p.Default) > 0 && string(p.Default) != "null" {
		if d, err := value.Unmarshal(p.Default); err == nil {
			pool = addUnique(pool, normalize(d, o))
		}
	}
	if p.Optional {
		pool = append([]value.V{nil}, pool...) // nil: the call leaves the parameter out
	}
	return pool
}

func addUnique(pool []value.V, v value.V) []value.V {
	k := value.Canonical(v)
	for _, p := range pool {
		if value.Canonical(p) == k {
			return pool
		}
	}
	return append(pool, v)
}

func dedupe(vs []value.V) []value.V {
	var out []value.V
	for _, v := range vs {
		out = addUnique(out, v)
	}
	return out
}

// normalize applies the JavaScript rule: a finite integral float other than
// -0 is an integer.
func normalize(v value.V, o Options) value.V {
	if !o.JS {
		return v
	}
	switch x := v.(type) {
	case value.Float:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || (f == 0 && math.Signbit(f)) {
			return v
		}
		n, _ := new(big.Float).SetFloat64(f).Int(nil)
		return value.NewInt(n)
	case value.List:
		out := make(value.List, len(x))
		for i, it := range x {
			out[i] = normalize(it, o)
		}
		return out
	}
	return v
}

// MaxLiterals is how many source literals join a string pool.
const MaxLiterals = 24

func floats() []value.V {
	return []value.V{
		value.Float(0), value.Float(math.Copysign(0, -1)), value.Float(1), value.Float(-1), value.Float(2),
		value.Float(0.5), value.Float(-1.5), value.Float(1e21), value.Float(1 << 53),
		value.Float(math.NaN()), value.Float(math.Inf(1)), value.Float(math.Inf(-1)),
		// Rounding ties, representation limits and where text formats switch to exponents.
		value.Float(2.5), value.Float(-2.5), value.Float(0.1), value.Float(1e20), value.Float(1e16), value.Float(1e-5),
		value.Float(1e-7), value.Float(5e-324), value.Float(1e300),
	}
}

// tricky are strings that separate a port from the original in ways plain ASCII never does: case
// mappings with context (final sigma) or length changes (sharp s, U+0130, the dz digraph), blank
// strings of every kind, combining and joining characters, astral characters, and word shapes.
func tricky() []string {
	return []string{
		"", " ", "\t", " \t\n ", "\u00a0", "\u2003", "\ufeff", "a", "Hello World", "  x  ",
		"\u0130", "\u0131", "\u212a", "\u00df", "stra\u00dfe", "\u0130stanbul", "\u01c6", "\u03a3", "\u0391\u03a3", "\u039f\u0394\u03a5\u03a3\u03a3\u0395\u03a5\u03a3 \u03a3",
		"e\u0301", "a\u200db", "\u0661\u0662", "\u05d0\u05d1",
		"fooBar", "FOO_BAR", "foo-bar baz", "123abc", "-", ".", "null", "0",
	}
}

func strs(o Options) []value.V {
	list := tricky()
	list = append(list, strings.Repeat("abc", 100))
	if o.Lang != "c" && o.Lang != "cpp" {
		list = append(list, "a\x00b") // a C string ends at the first NUL
	}
	if o.Lang == "py" || o.Lang == "rb" {
		// Astral characters only where a string is cut by code points: a function that cuts a UTF-16 or UTF-8
		// string in the middle of one makes a result that cannot be recorded, and the input would be dropped.
		list = append(list, "\U0001F600", "a\U0001F600b")
	}
	if o.Regex {
		list = append(list, "\n", "a\nb", "^$", "\r\n", "\u2028")
	}
	n := len(o.Literals)
	if n > MaxLiterals {
		n = MaxLiterals
	}
	list = append(list, o.Literals[:n]...)
	out := make([]value.V, 0, len(list))
	seen := map[string]bool{}
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, value.String(s))
		}
	}
	return out
}

// hintPool returns the values for one type hint. A trailing "?" adds null.
func hintPool(hint string, o Options) []value.V {
	nullable := strings.HasSuffix(hint, "?")
	hint = strings.TrimSuffix(hint, "?")
	var pool []value.V
	switch {
	case hint == "string":
		pool = strs(o)
	case hint == "number" || hint == "float":
		for _, f := range floats() {
			pool = append(pool, normalize(f, o))
		}
	case hint == "int":
		pool = []value.V{
			value.Int(0), value.Int(1), value.Int(-1), value.Int(2), value.Int(255), value.Int(256), value.Int(-255), value.Int(1 << 53), value.Int(1<<53 + 1),
			value.Int(3), value.Int(10), value.Int(-10), value.Int(100), value.Int(1000), value.Int(1 << 31), value.Int(-(1 << 31)), value.Int(1 << 32),
		}
		if o.intType != "" {
			pool = fitInts(pool, o.intType)
		}
	case hint == "bool":
		pool = []value.V{value.Bool(true), value.Bool(false)}
	case hint == "bytes":
		pool = []value.V{value.Bytes{}, value.Bytes("abc"), value.Bytes{0, 255}}
	case hint == "dict":
		pool = []value.V{value.Object{}, value.Object{Entries: []value.Entry{{Key: "a", Value: value.Int(1)}}}}
	case hint == "set":
		pool = []value.V{value.Set{}, value.Set{Items: []value.V{value.Int(1), value.Int(2)}}}
	case hint == "tuple":
		pool = []value.V{value.Tuple{}, value.Tuple{value.Int(1), value.Int(2)}}
	case strings.HasPrefix(hint, "list<") && strings.HasSuffix(hint, ">"):
		pool = listPool(hintPool(hint[5:len(hint)-1], o))
	case hint == "list":
		pool = listPool(hintPool("any", o))
	default: // any, function and unknown hints
		pool = []value.V{
			value.Null{}, value.Bool(true), value.Bool(false), normalize(value.Float(0), o), value.Int(1), value.Int(-1),
			value.Float(1.5), value.String(""), value.String("a"), value.String("Hello World"),
			value.List{}, value.List{value.Int(1), value.Int(2), value.Int(3)}, value.Object{},
			value.Object{Entries: []value.Entry{{Key: "a", Value: value.Int(1)}}},
			// Nested and mixed values: a list that holds blanks, NaN and a list; an object of objects.
			value.List{value.String("a b"), value.Float(math.NaN()), value.Float(math.Inf(1)), value.Null{}, value.List{value.Int(1)}},
			value.Object{Entries: []value.Entry{{Key: "a", Value: value.Object{Entries: []value.Entry{{Key: "b", Value: value.List{value.Int(1), value.String("x")}}}}}, {Key: "z", Value: value.Null{}}}},
			value.String("\u0391\u03a3"), value.String("\u00df"), value.String(" "), value.Float(1e20),
		}
		if o.JS {
			pool = append(pool, value.Undefined{})
		}
	}
	if nullable {
		pool = append(pool, value.Null{})
	}
	return dedupe(pool)
}

// fitInts keeps the integers that fit the Go integer type t and adds the
// type's boundaries and the values around the square root of its range, where
// products overflow.
func fitInts(pool []value.V, t string) []value.V {
	lo, hi := intRange(t)
	var out []value.V
	for _, v := range pool {
		if n, ok := v.(value.Int); ok && (int64(n) < lo || (hi >= 0 && int64(n) > hi)) {
			continue
		}
		out = append(out, v)
	}
	extra := []int64{hi, lo, hi - 1, lo + 1}
	if hi > 0 && hi < 1<<62 {
		root := int64(math.Sqrt(float64(hi)))
		extra = append(extra, root, root+1, 1<<(bitsOf(t)/2))
	}
	for _, e := range extra {
		if e >= lo && (hi < 0 || e <= hi) {
			out = addUnique(out, value.Int(e))
		}
	}
	return out
}

func bitsOf(t string) uint {
	switch t {
	case "int8", "uint8":
		return 8
	case "int16", "uint16":
		return 16
	case "int32", "uint32":
		return 32
	}
	return 64
}

// intRange returns the smallest and largest value of t; hi is -1 for uint64,
// whose top does not fit an int64.
func intRange(t string) (lo, hi int64) {
	bits := bitsOf(t)
	switch t {
	case "uint8", "uint16", "uint32":
		return 0, int64(1)<<bits - 1
	case "uint64":
		return 0, -1
	case "int64":
		return math.MinInt64, math.MaxInt64
	}
	return -(int64(1) << (bits - 1)), int64(1)<<(bits-1) - 1
}

func listPool(elems []value.V) []value.V {
	pick := func(i int) value.V { return elems[i%len(elems)] }
	if len(elems) == 0 {
		return []value.V{value.List{}}
	}
	long := make(value.List, 0, 24)
	for i := 0; i < 24; i++ {
		long = append(long, pick(i))
	}
	return []value.V{
		value.List{},
		value.List{pick(0)},
		value.List{pick(1), pick(2), pick(3)},
		value.List{pick(3), pick(3)},
		long,
	}
}

// pairwise returns rows that cover every pair of values of two parameters, or
// all combinations when there are at most limit of them. A parameter-free
// export gets one empty row.
func pairwise(pools [][]value.V, limit int) [][]choice {
	n := len(pools)
	if n == 0 {
		return [][]choice{{}}
	}
	total := 1
	for _, p := range pools {
		if total > limit/maxInt(len(p), 1)+1 {
			total = limit + 1
			break
		}
		total *= len(p)
	}
	if total <= limit {
		return product(pools)
	}
	if n == 1 {
		return product(pools)[:limit]
	}
	type pair struct{ a, i, b, j int }
	uncovered := map[pair]bool{}
	var order []pair
	// Every pair must be coverable, but a limit may cut the rows short. Take the pairs by diagonal, round
	// robin over the parameter pairs, so that the first rows already use every value of every pool once;
	// otherwise the values at the end of a pool (the unusual ones) are never reached.
	longest := 0
	for _, p := range pools {
		longest = max(longest, len(p))
	}
	for a := 0; a < n; a++ {
		for b := a + 1; b < n; b++ {
			for i := range pools[a] {
				for j := range pools[b] {
					uncovered[pair{a, i, b, j}] = true
				}
			}
		}
	}
	queued := map[pair]bool{}
	for d := 0; d < longest; d++ {
		for a := 0; a < n; a++ {
			for b := a + 1; b < n; b++ {
				for i := 0; i < longest; i++ {
					p := pair{a, i % len(pools[a]), b, (i + d) % len(pools[b])}
					if !queued[p] {
						queued[p] = true
						order = append(order, p)
					}
				}
			}
		}
	}
	var rows [][]choice
	for _, seed := range order {
		if len(rows) >= limit {
			break
		}
		if !uncovered[seed] {
			continue
		}
		chosen := make([]int, n)
		for k := range chosen {
			chosen[k] = -1
		}
		chosen[seed.a], chosen[seed.b] = seed.i, seed.j
		for k := 0; k < n; k++ {
			if chosen[k] >= 0 {
				continue
			}
			best, bestGain := 0, -1
			for v := range pools[k] {
				gain := 0
				for m := 0; m < n; m++ {
					if chosen[m] < 0 || m == k {
						continue
					}
					a, i, b, j := m, chosen[m], k, v
					if a > b {
						a, i, b, j = b, j, a, i
					}
					if uncovered[pair{a, i, b, j}] {
						gain++
					}
				}
				if gain > bestGain {
					best, bestGain = v, gain
				}
			}
			chosen[k] = best
		}
		row := make([]choice, n)
		for k, c := range chosen {
			row[k] = choice{v: pools[k][c], omit: pools[k][c] == nil} //nolint:gosec // c indexes pools[k] by construction
		}
		for a := 0; a < n; a++ {
			for b := a + 1; b < n; b++ {
				delete(uncovered, pair{a, chosen[a], b, chosen[b]})
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// choice is one pool entry picked for one parameter.
type choice struct {
	v    value.V
	omit bool
}

func product(pools [][]value.V) [][]choice {
	rows := [][]choice{{}}
	for _, pool := range pools {
		var next [][]choice
		for _, r := range rows {
			for _, v := range pool {
				next = append(next, append(append([]choice(nil), r...), choice{v: v, omit: v == nil}))
			}
		}
		rows = next
	}
	return rows
}
