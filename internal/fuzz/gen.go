package fuzz

import (
	"math"
	"math/big"
	"math/rand/v2"
	"strings"

	"github.com/bakhod1r/go-anything/internal/manifest"
	"github.com/bakhod1r/go-anything/internal/value"
)

// alphabet is what random strings are made of: ASCII letters and digits,
// separators, and a few characters that are more than one byte.
var alphabet = []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789   -_.,/!?#@ß日\U0001f600")

// gen produces random values from type hints. It is deterministic for a seed.
type gen struct {
	r  *rand.Rand
	js bool // JavaScript has one number type: integral floats become integers
}

func newGen(seed uint64, js bool) *gen {
	// A seeded generator on purpose: the same seed must give the same inputs.
	return &gen{r: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)), js: js} //nolint:gosec // not a security use
}

// args returns one random argument list for e. Optional parameters at the end
// may be left out.
func (g *gen) args(e manifest.Export) []value.V {
	required := 0
	for i, p := range e.Params {
		if !p.Optional {
			required = i + 1
		}
	}
	n := required + g.r.IntN(len(e.Params)-required+1)
	out := make([]value.V, n)
	for i := 0; i < n; i++ {
		out[i] = g.value(e.Params[i].Hint, 0)
	}
	return out
}

func (g *gen) value(hint string, depth int) value.V {
	if strings.HasSuffix(hint, "?") {
		if g.r.IntN(8) == 0 {
			return value.Null{}
		}
		hint = strings.TrimSuffix(hint, "?")
	}
	switch {
	case hint == "string":
		return g.str()
	case hint == "number" || hint == "float":
		return g.norm(g.float())
	case hint == "int":
		return g.integer()
	case hint == "bool":
		return value.Bool(g.r.IntN(2) == 0)
	case hint == "bytes":
		b := make(value.Bytes, g.r.IntN(7))
		for i := range b {
			b[i] = byte(g.r.IntN(256)) //nolint:gosec // IntN(256) is below 256
		}
		return b
	case hint == "dict":
		var o value.Object
		for i, n := 0, g.r.IntN(4); i < n; i++ {
			o.Entries = append(o.Entries, value.Entry{Key: string(rune('a' + i)), Value: g.integer()})
		}
		return o
	case hint == "set":
		var s value.Set
		for i, n := 0, g.r.IntN(4); i < n; i++ {
			s.Items = append(s.Items, value.Int(g.r.IntN(5)))
		}
		return s
	case hint == "tuple":
		t := value.Tuple{}
		for i, n := 0, g.r.IntN(4); i < n; i++ {
			t = append(t, value.Int(g.r.IntN(10)))
		}
		return t
	case strings.HasPrefix(hint, "list<") && strings.HasSuffix(hint, ">"):
		return g.list(hint[5:len(hint)-1], depth)
	case hint == "list":
		return g.list("any", depth)
	}
	return g.any(depth)
}

func (g *gen) list(elem string, depth int) value.V {
	n := g.r.IntN(5)
	if depth > 1 {
		n = 0
	}
	out := make(value.List, n)
	for i := range out {
		out[i] = g.value(elem, depth+1)
	}
	return out
}

func (g *gen) any(depth int) value.V {
	switch g.r.IntN(7) {
	case 0:
		return value.Null{}
	case 1:
		return value.Bool(g.r.IntN(2) == 0)
	case 2:
		return g.integer()
	case 3:
		return g.norm(g.float())
	case 4:
		return g.str()
	case 5:
		return g.list("any", depth+1)
	}
	return value.Object{Entries: []value.Entry{{Key: "a", Value: g.integer()}}}
}

func (g *gen) str() value.V {
	n := g.r.IntN(17)
	if g.r.IntN(20) == 0 {
		n += 40
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteRune(alphabet[g.r.IntN(len(alphabet))])
	}
	return value.String(b.String())
}

func (g *gen) integer() value.V {
	switch g.r.IntN(12) {
	case 0:
		return value.Int(1 << 53)
	case 1:
		return value.Int(-(1 << 53))
	case 2, 3:
		return value.Int(g.r.IntN(7) - 3)
	}
	return value.Int(g.r.IntN(601) - 300)
}

func (g *gen) float() value.Float {
	switch g.r.IntN(20) {
	case 0:
		return value.Float(math.NaN())
	case 1:
		return value.Float(math.Inf(1))
	case 2:
		return value.Float(math.Inf(-1))
	case 3:
		return value.Float(math.Copysign(0, -1))
	case 4, 5, 6:
		return value.Float(float64(g.r.IntN(21) - 10))
	case 7:
		return value.Float(g.r.NormFloat64() * 1e12)
	}
	return value.Float(math.Round(g.r.NormFloat64()*1000) / 100)
}

// norm applies the JavaScript rule: a finite integral float other than -0 is an
// integer. Other languages keep floats as they are.
func (g *gen) norm(f value.Float) value.V {
	x := float64(f)
	if !g.js || math.IsNaN(x) || math.IsInf(x, 0) || x != math.Trunc(x) || (x == 0 && math.Signbit(x)) {
		return f
	}
	n, _ := new(big.Float).SetFloat64(x).Int(nil)
	return value.NewInt(n)
}
