package compare

import (
	"math"
	"testing"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/value"
)

// FuzzCompare checks properties that must hold for any two decoded values:
// a value matches itself, the comparison is symmetric, and a larger float
// tolerance never turns a match into a mismatch.
func FuzzCompare(f *testing.F) {
	seeds := [][2]string{
		{`1`, `1.0`}, {`0.1`, `0.10000000000001`}, {`{"$t":"nan"}`, `{"$t":"nan"}`}, {`{"$t":"-0"}`, `0.0`},
		{`{"a":1,"b":[1,2]}`, `{"b":[1,2],"a":1}`}, {`{"$t":"set","items":[1,2],"ordered":false}`, `{"$t":"set","items":[2,1],"ordered":false}`},
		{`"hello"`, `"hallo"`}, {`[1,2,3]`, `[1,2]`}, {`{"$t":"inf"}`, `1e308`},
	}
	for _, s := range seeds {
		f.Add(s[0], s[1], 1e-9, true, false)
	}
	f.Fuzz(func(t *testing.T, a, b string, tol float64, ignoreOrder, f32 bool) {
		va, err := value.Unmarshal([]byte(a))
		if err != nil {
			return
		}
		vb, err := value.Unmarshal([]byte(b))
		if err != nil {
			return
		}
		if math.IsNaN(tol) || tol < 0 || tol >= 1 {
			tol = 0
		}
		o := Options{FloatTolerance: tol, IgnoreKeyOrder: ignoreOrder, Float32: f32}
		A := Observed{Result: cases.Result{OK: va}}
		B := Observed{Result: cases.Result{OK: vb}}

		if at := Compare(A, A, o); at != nil {
			t.Fatalf("not reflexive: %s vs itself: %v", a, at)
		}
		ab, ba := Compare(A, B, o) == nil, Compare(B, A, o) == nil
		if ab != ba {
			t.Fatalf("not symmetric: %s / %s: %v vs %v", a, b, ab, ba)
		}
		looser := o
		looser.FloatTolerance = math.Min(tol*2+1e-12, 0.99)
		if ab && Compare(A, B, looser) != nil {
			t.Fatalf("tolerance not monotonic: %s / %s matched at %v but not at %v", a, b, tol, looser.FloatTolerance)
		}
		if Compare(A, B, o) == nil && o.FloatTolerance == 0 && !ignoreOrder && !f32 {
			if value.Canonical(va) != value.Canonical(vb) && !hasSet(va) {
				t.Fatalf("exact match with different canonical text: %s / %s", a, b)
			}
		}
	})
}

// hasSet reports whether v contains an unordered set, which compares as a multiset.
func hasSet(v value.V) bool {
	switch x := v.(type) {
	case value.Set:
		return true
	case value.List:
		for _, e := range x {
			if hasSet(e) {
				return true
			}
		}
	case value.Tuple:
		for _, e := range x {
			if hasSet(e) {
				return true
			}
		}
	case value.Object:
		for _, e := range x.Entries {
			if hasSet(e.Value) {
				return true
			}
		}
	case value.Map:
		for _, p := range x.Pairs {
			if hasSet(p.Key) || hasSet(p.Value) {
				return true
			}
		}
	case value.Instance:
		return hasSet(x.Fields)
	}
	return false
}
