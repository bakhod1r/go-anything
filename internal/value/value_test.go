package value

import (
	"errors"
	"math"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/bakhod1r/go-anything/internal/goldentest"
)

func bigFrom(t *testing.T, s string) *big.Int {
	t.Helper()
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		t.Fatalf("bad big %q", s)
	}
	return n
}

// rows covers every row of the tagged encoding table.
func rows(t *testing.T) []struct {
	name string
	v    V
	json string
} {
	return []struct {
		name string
		v    V
		json string
	}{
		{"null", Null{}, `null`},
		{"true", Bool(true), `true`},
		{"false", Bool(false), `false`},
		{"string", String("héllo \"q\" \n"), `"héllo \"q\" \n"`},
		{"empty string", String(""), `""`},
		{"control char", String("a\x01b"), `"a\u0001b"`},
		{"int", Int(42), `42`},
		{"negative int", Int(-7), `-7`},
		{"int64 max", Int(math.MaxInt64), `9223372036854775807`},
		{"int64 min", Int(math.MinInt64), `-9223372036854775808`},
		{"wide positive", Wide{bigFrom(t, "9223372036854775808")}, `{"$t":"int","v":"9223372036854775808"}`},
		{"wide negative", Wide{bigFrom(t, "-9223372036854775809")}, `{"$t":"int","v":"-9223372036854775809"}`},
		{"float", Float(0.5), `0.5`},
		{"float whole", Float(3), `3.0`},
		{"float negative", Float(-1.5), `-1.5`},
		{"float zero", Float(0), `0.0`},
		{"float big", Float(1e21), `1e+21`},
		{"float small", Float(1.5e-9), `1.5e-09`},
		{"float 2^53", Float(9007199254740992), `9007199254740992.0`},
		{"nan", Float(math.NaN()), `{"$t":"nan"}`},
		{"inf", Float(math.Inf(1)), `{"$t":"inf"}`},
		{"-inf", Float(math.Inf(-1)), `{"$t":"-inf"}`},
		{"-0", Float(math.Copysign(0, -1)), `{"$t":"-0"}`},
		{"undefined", Undefined{}, `{"$t":"undefined"}`},
		{"bigint", BigInt("-123456789012345678901234567890"), `{"$t":"bigint","v":"-123456789012345678901234567890"}`},
		{"bytes", Bytes("hi\xff"), `{"$t":"bytes","b64":"aGn/"}`},
		{"empty bytes", Bytes{}, `{"$t":"bytes","b64":""}`},
		{"date", Date{time.Date(2026, 1, 1, 0, 0, 0, 5, time.UTC)}, `{"$t":"date","v":"2026-01-01T00:00:00.000000005Z"}`},
		{"map", Map{[]Pair{{Int(1), String("a")}, {Null{}, Bool(true)}}}, `{"$t":"map","entries":[[1,"a"],[null,true]]}`},
		{"ordered set", Set{[]V{Int(2), Int(1)}, true}, `{"$t":"set","items":[2,1],"ordered":true}`},
		{"unordered set sorted", Set{[]V{Int(2), Int(10), Int(1)}, false}, `{"$t":"set","items":[1,10,2],"ordered":false}`},
		{"tuple", Tuple{Int(1), String("x")}, `{"$t":"tuple","items":[1,"x"]}`},
		{"list", List{Int(1), List{}, Null{}}, `[1,[],null]`},
		{"object keeps order", Object{[]Entry{{"b", Int(1)}, {"a", Int(2)}}}, `{"b":1,"a":2}`},
		{"empty object", Object{}, `{}`},
		{"object with $t key", Object{[]Entry{{"$t", String("nan")}, {"x", Int(1)}}}, `{"$t":"object","entries":[["$t","nan"],["x",1]]}`},
		{"instance", Instance{"Foo", Object{[]Entry{{"n", Int(1)}}}}, `{"$t":"instance","class":"Foo","fields":{"n":1}}`},
		{"nested", Object{[]Entry{{"items", List{Object{[]Entry{{"k", Float(1.25)}}}}}}}, `{"items":[{"k":1.25}]}`},
	}
}

func TestEncodeDecodeRows(t *testing.T) {
	t.Parallel()
	for _, tc := range rows(t) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Marshal(tc.v)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.json {
				t.Fatalf("Marshal = %s, want %s", got, tc.json)
			}
			back, err := Unmarshal([]byte(tc.json))
			if err != nil {
				t.Fatal(err)
			}
			again, err := Marshal(back)
			if err != nil || string(again) != tc.json {
				t.Fatalf("round trip = %s, %v; want %s", again, err, tc.json)
			}
			if TypeName(back) != TypeName(tc.v) {
				t.Fatalf("kind changed: %s -> %s", TypeName(tc.v), TypeName(back))
			}
		})
	}
}

func TestIntegerAndFloatStayApart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   string
		want string
	}{{"3", "int"}, {"3.0", "float"}, {"3e0", "float"}, {"-0.0", "float"}} {
		v, err := Unmarshal([]byte(tc.in))
		if err != nil || TypeName(v) != tc.want {
			t.Errorf("%s -> %v, %v; want %s", tc.in, TypeName(v), err, tc.want)
		}
	}
	if f, _ := Unmarshal([]byte("-0.0")); math.Signbit(float64(f.(Float))) == false {
		t.Error("-0.0 must keep its sign bit")
	}
}

func TestJSDialect(t *testing.T) {
	t.Parallel()
	tests := []struct {
		v    V
		want string
	}{
		{Float(3), `3`},
		{Float(-12), `-12`},
		{Float(0.5), `0.5`},
		{Float(0), `0`},
		{Float(math.Copysign(0, -1)), `{"$t":"-0"}`},
		{Float(math.NaN()), `{"$t":"nan"}`},
		{Float(1e21), `{"$t":"int","v":"1000000000000000000000"}`},
		{Float(9007199254740993), `9007199254740992`},
		{List{Float(2), Float(2.5)}, `[2,2.5]`},
	}
	for _, tc := range tests {
		got, err := Encode(tc.v, EncodeOptions{IntegralFloatsAsInt: true})
		if err != nil || string(got) != tc.want {
			t.Errorf("Encode(%v) = %s, %v; want %s", tc.v, got, err, tc.want)
		}
	}
}

func TestNilEncodesAsNull(t *testing.T) {
	t.Parallel()
	got, err := Marshal(List{nil})
	if err != nil || string(got) != "[null]" {
		t.Fatalf("got %s, %v", got, err)
	}
}

func TestEncodeErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		v    V
	}{
		{"bad utf8", String("a\xffb")},
		{"bad utf8 key", Object{[]Entry{{"\xff", Null{}}}}},
		{"wide in range", Wide{big.NewInt(5)}},
		{"wide nil", Wide{}},
		{"bad bigint", BigInt("12x")},
		{"bad bigint leading zero", BigInt("012")},
	}
	for _, tc := range tests {
		if _, err := Marshal(tc.v); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", tc.name, err)
		}
	}
}

func TestDecodeErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, in string
		want     error
	}{
		{"empty", ``, ErrSyntax},
		{"trailing", `1 2`, ErrSyntax},
		{"unterminated", `[1,`, ErrSyntax},
		{"huge int", `9223372036854775808`, ErrSyntax},
		{"huge float", `1e999`, ErrSyntax},
		{"duplicate key", `{"a":1,"a":2}`, ErrDuplicateKey},
		{"unknown tag", `{"$t":"quux"}`, ErrUnknownTag},
		{"tag not string", `{"$t":1}`, ErrBadTag},
		{"extra field", `{"$t":"nan","x":1}`, ErrBadTag},
		{"missing field", `{"$t":"bytes"}`, ErrBadTag},
		{"bad base64", `{"$t":"bytes","b64":"!!"}`, ErrBadTag},
		{"non canonical base64", `{"$t":"bytes","b64":"aGl="}`, ErrBadTag},
		{"bad date", `{"$t":"date","v":"yesterday"}`, ErrBadTag},
		{"wide in range", `{"$t":"int","v":"5"}`, ErrBadTag},
		{"wide not canonical", `{"$t":"int","v":"+9223372036854775808"}`, ErrBadTag},
		{"bad bigint", `{"$t":"bigint","v":"1.5"}`, ErrBadTag},
		{"bad map entry", `{"$t":"map","entries":[[1]]}`, ErrBadTag},
		{"object non-string key", `{"$t":"object","entries":[[1,2]]}`, ErrBadTag},
		{"object duplicate key", `{"$t":"object","entries":[["a",1],["a",2]]}`, ErrDuplicateKey},
		{"set missing ordered", `{"$t":"set","items":[]}`, ErrBadTag},
		{"set bad ordered", `{"$t":"set","items":[],"ordered":"yes"}`, ErrBadTag},
		{"instance fields type", `{"$t":"instance","class":"A","fields":[]}`, ErrBadTag},
		{"too deep", strings.Repeat("[", 300) + strings.Repeat("]", 300), ErrTooDeep},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := Unmarshal([]byte(tc.in)); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestUnorderedSetEncodingIsStable(t *testing.T) {
	t.Parallel()
	a := Canonical(Set{Items: []V{String("b"), String("a"), Int(3)}})
	b := Canonical(Set{Items: []V{Int(3), String("a"), String("b")}})
	if a != b {
		t.Fatalf("%s != %s", a, b)
	}
}

func TestObjectGet(t *testing.T) {
	t.Parallel()
	o := Object{[]Entry{{"a", Int(1)}}}
	if v, ok := o.Get("a"); !ok || v != Int(1) {
		t.Fatalf("Get(a) = %v, %v", v, ok)
	}
	if _, ok := o.Get("b"); ok {
		t.Fatal("Get(b) should miss")
	}
}

func TestNewInt(t *testing.T) {
	t.Parallel()
	if v := NewInt(big.NewInt(7)); v != Int(7) {
		t.Errorf("small -> %#v", v)
	}
	w, ok := NewInt(bigFrom(t, "99999999999999999999")).(Wide)
	if !ok || w.N.String() != "99999999999999999999" {
		t.Errorf("large -> %#v", w)
	}
}

func TestTypeName(t *testing.T) {
	t.Parallel()
	got := []string{TypeName(nil), TypeName(Set{Ordered: true}), TypeName(Set{}), TypeName(Wide{}), TypeName(Instance{}), TypeName(Map{})}
	want := []string{"null", "ordered_set", "set", "int", "instance", "map"}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("TypeName #%d = %s, want %s", i, got[i], want[i])
		}
	}
}

func TestCanonicalOfUnencodable(t *testing.T) {
	t.Parallel()
	if s := Canonical(String("\xff")); !strings.HasPrefix(s, "<unencodable") {
		t.Fatalf("got %q", s)
	}
}

func FuzzValueRoundTrip(f *testing.F) {
	for _, r := range rows(&testing.T{}) {
		f.Add(r.json)
	}
	f.Add(`{"$t":"object","entries":[["$t",1]]}`)
	f.Add(`[{"a":[1,2.5,{"$t":"nan"}]},"x"]`)
	f.Fuzz(func(t *testing.T, in string) {
		v, err := Unmarshal([]byte(in))
		if err != nil {
			return
		}
		c1, err := Marshal(v)
		if err != nil {
			t.Fatalf("decoded value does not encode: %v", err)
		}
		v2, err := Unmarshal(c1)
		if err != nil {
			t.Fatalf("canonical text %s does not decode: %v", c1, err)
		}
		c2, err := Marshal(v2)
		if err != nil || string(c1) != string(c2) {
			t.Fatalf("not idempotent: %s vs %s (%v)", c1, c2, err)
		}
	})
}

func FuzzCanonical(f *testing.F) {
	f.Add(`{"$t":"set","items":[3,1,2],"ordered":false}`)
	f.Add(`{"b":1,"a":2}`)
	f.Fuzz(func(t *testing.T, in string) {
		v, err := Unmarshal([]byte(in))
		if err != nil {
			return
		}
		first, second := Canonical(v), Canonical(v)
		if first != second {
			t.Fatal("Canonical is not deterministic")
		}
		// Canonical text decodes to a value with the same canonical text.
		back, err := Unmarshal([]byte(Canonical(v)))
		if err != nil || Canonical(back) != Canonical(v) {
			t.Fatalf("canonical not stable: %v", err)
		}
	})
}

func TestGoldenRows(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for _, r := range rows(t) {
		enc, err := Marshal(r.v)
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(r.name + "\t" + string(enc) + "\n")
	}
	goldentest.Check(t, "rows.tsv", []byte(b.String()))
}
