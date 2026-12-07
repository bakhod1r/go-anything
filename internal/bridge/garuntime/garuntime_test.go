package garuntime

import (
	"bytes"
	"context"
	"errors"
	"math"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestEncodeDecodeRoundTrip(t *testing.T) {
	t.Parallel()
	m := &Map{}
	m.Set("a", Int(1))
	m.Set("b", "x")
	tests := []struct {
		name string
		v    Value
		want string
	}{
		{"null", nil, `null`},
		{"bool", true, `true`},
		{"string", "h\u00e9\n", "\"h\u00e9\\n\""},
		{"int", Int(-7), `-7`},
		{"float", 3.0, `3.0`},
		{"float exp", 1e21, `1e+21`},
		{"nan", math.NaN(), `{"$t":"nan"}`},
		{"inf", math.Inf(1), `{"$t":"inf"}`},
		{"-inf", math.Inf(-1), `{"$t":"-inf"}`},
		{"-0", math.Copysign(0, -1), `{"$t":"-0"}`},
		{"undefined", Undefined{}, `{"$t":"undefined"}`},
		{"bigint", BigInt("123"), `{"$t":"bigint","v":"123"}`},
		{"wide", new(big.Int).Lsh(big.NewInt(1), 70), `{"$t":"int","v":"1180591620717411303424"}`},
		{"bytes", Bytes("hi"), `{"$t":"bytes","b64":"aGk="}`},
		{"date", Date{T: time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)}, `{"$t":"date","v":"2026-01-02T03:04:05.000000006Z"}`},
		{"list", []Value{Int(1), "a"}, `[1,"a"]`},
		{"tuple", Tuple{Int(1)}, `{"$t":"tuple","items":[1]}`},
		{"set sorted", Set{Items: []Value{Int(2), Int(1)}}, `{"$t":"set","items":[1,2],"ordered":false}`},
		{"set ordered", Set{Items: []Value{Int(2), Int(1)}, Ordered: true}, `{"$t":"set","items":[2,1],"ordered":true}`},
		{"map", m, `{"a":1,"b":"x"}`},
		{"pairmap", &PairMap{Pairs: []Pair{{Key: Int(1), Value: "x"}}}, `{"$t":"map","entries":[[1,"x"]]}`},
		{"instance", &Instance{Class: "P", Fields: m}, `{"$t":"instance","class":"P","fields":{"a":1,"b":"x"}}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Encode(tc.v, "py")
			if err != nil || string(got) != tc.want {
				t.Fatalf("Encode = %s, %v; want %s", got, err, tc.want)
			}
			back, err := Decode(got)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			again, err := Encode(back, "py")
			if err != nil || !bytes.Equal(again, got) {
				t.Fatalf("round trip = %s, %v; want %s", again, err, got)
			}
		})
	}
}

func TestEncodeJSIntegralFloats(t *testing.T) {
	t.Parallel()
	tests := []struct {
		v    float64
		want string
	}{{3, `3`}, {0.5, `0.5`}, {1e21, `{"$t":"int","v":"1000000000000000000000"}`}, {math.Copysign(0, -1), `{"$t":"-0"}`}}
	for _, tc := range tests {
		got, err := Encode(tc.v, "js")
		if err != nil || string(got) != tc.want {
			t.Errorf("Encode(%v, js) = %s, %v; want %s", tc.v, got, err, tc.want)
		}
	}
}

func TestTaggedObjectKey(t *testing.T) {
	t.Parallel()
	m := &Map{}
	m.Set("$t", "x")
	got, err := Encode(m, "py")
	if err != nil || string(got) != `{"$t":"object","entries":[["$t","x"]]}` {
		t.Fatalf("got %s, %v", got, err)
	}
	back, err := Decode(got)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := back.(*Map).Get("$t"); v != "x" {
		t.Fatalf("decoded %v", back)
	}
}

func TestDecodeErrors(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		`{"a":1,"a":2}`, `{"$t":"wat"}`, `{"$t":"int","v":"x"}`, `99999999999999999999`, `[1] 2`, `{"$t":"bytes","b64":"!"}`,
		`{"$t":"date","v":"no"}`, `{"$t":"map","entries":[1]}`, `{"$t":"set"}`, `{`, strings.Repeat("[", 300) + strings.Repeat("]", 300),
	} {
		if _, err := Decode([]byte(in)); err == nil {
			t.Errorf("Decode(%q) succeeded", in)
		}
	}
}

func TestEncodeRejects(t *testing.T) {
	t.Parallel()
	for _, v := range []Value{func() {}, "bad\xff", map[string]int{}} {
		if _, err := Encode(v, "py"); !errors.Is(err, ErrEncoded) {
			t.Errorf("Encode(%T) = %v, want ErrEncoded", v, err)
		}
	}
}

func TestConversions(t *testing.T) {
	t.Parallel()
	if s, err := ToString("a"); err != nil || s != "a" {
		t.Error("ToString")
	}
	if _, err := ToString(Int(1)); err == nil {
		t.Error("ToString accepted an int")
	}
	if f, err := ToFloat64(Int(3)); err != nil || f != 3 {
		t.Error("ToFloat64 int")
	}
	if f, err := ToFloat64(new(big.Int).Lsh(big.NewInt(1), 70)); err != nil || f != math.Pow(2, 70) {
		t.Error("ToFloat64 big")
	}
	if _, err := ToFloat64("x"); err == nil {
		t.Error("ToFloat64 accepted a string")
	}
	if n, err := ToInt64(4.0); err != nil || n != 4 {
		t.Error("ToInt64 float")
	}
	if _, err := ToInt64(4.5); err == nil {
		t.Error("ToInt64 accepted 4.5")
	}
	if b, err := ToBool(true); err != nil || !b {
		t.Error("ToBool")
	}
	if _, err := ToBool(nil); err == nil {
		t.Error("ToBool nil")
	}
	if b, err := ToBytes(Bytes("x")); err != nil || string(b) != "x" {
		t.Error("ToBytes")
	}
	if _, err := ToList(Tuple{}); err != nil {
		t.Error("ToList tuple")
	}
	if _, err := ToMap(&Map{}); err != nil {
		t.Error("ToMap")
	}
	if _, err := ToMap(nil); err == nil {
		t.Error("ToMap nil")
	}
	if _, err := ToSet(Set{}); err != nil {
		t.Error("ToSet")
	}
	if _, err := ToTuple(Tuple{}); err != nil {
		t.Error("ToTuple")
	}
	if v, err := ToAny(7); err != nil || v != 7 {
		t.Error("ToAny")
	}
	got, err := ToSlice([]Value{"a", "b"}, ToString)
	if err != nil || len(got) != 2 {
		t.Errorf("ToSlice = %v, %v", got, err)
	}
	if _, err := ToSlice([]Value{"a", Int(1)}, ToString); err == nil {
		t.Error("ToSlice accepted a mixed list")
	}
	if _, err := ToSlice("x", ToString); err == nil {
		t.Error("ToSlice accepted a string")
	}
}

func TestFromAny(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   any
		want string
	}{
		{nil, `null`}, {"a", `"a"`}, {int(3), `3`}, {int32(4), `4`}, {uint8(5), `5`}, {int64(6), `6`}, {1.5, `1.5`},
		{[]byte("x"), `{"$t":"bytes","b64":"eA=="}`}, {[]string{"a", "b"}, `["a","b"]`}, {[]float64{1, 2.5}, `[1.0,2.5]`},
		{[][]int64{{1}, {2}}, `[[1],[2]]`},
	}
	for _, tc := range tests {
		v, err := FromAny(tc.in)
		if err != nil {
			t.Errorf("FromAny(%T): %v", tc.in, err)
			continue
		}
		b, err := Encode(v, "py")
		if err != nil || string(b) != tc.want {
			t.Errorf("FromAny(%v) encodes %s, %v; want %s", tc.in, b, err, tc.want)
		}
	}
	s := "x"
	if v, err := FromAny(&s); err != nil || v != "x" {
		t.Errorf("pointer: %v, %v", v, err)
	}
	var np *string
	if v, err := FromAny(np); err != nil || v != nil {
		t.Errorf("nil pointer: %v, %v", v, err)
	}
	if _, err := FromAny(struct{}{}); err == nil {
		t.Error("struct accepted")
	}
}

func TestArg(t *testing.T) {
	t.Parallel()
	args := []Value{"a"}
	if s, err := Arg(args, 0, ToString, "null", false); err != nil || s != "a" {
		t.Errorf("present: %v, %v", s, err)
	}
	if s, err := Arg(args, 1, ToString, `"-"`, true); err != nil || s != "-" {
		t.Errorf("default: %v, %v", s, err)
	}
	if s, err := Arg(args, 1, ToString, "null", true); err != nil || s != "" {
		t.Errorf("null default: %v, %v", s, err)
	}
	if _, err := Arg(args, 1, ToString, "null", false); err == nil {
		t.Error("missing argument accepted")
	}
	if _, err := Arg(args, 1, ToString, `{`, true); err == nil {
		t.Error("bad default accepted")
	}
}

func TestErrors(t *testing.T) {
	t.Parallel()
	err := Errorf("RangeError", "n=%d", 3)
	if err.Error() != "RangeError: n=3" {
		t.Errorf("Error() = %q", err.Error())
	}
	if typ, msg := errorType(err); typ != "RangeError" || msg != "n=3" {
		t.Errorf("errorType = %q, %q", typ, msg)
	}
	if typ, _ := errorType(errors.New("x")); typ != "Error" {
		t.Errorf("plain error type = %q", typ)
	}
	if typ, _ := errorType(Unported("f")); typ != "Unported" {
		t.Errorf("Unported type = %q", typ)
	}
}

func TestClock(t *testing.T) {
	t.Setenv(PinEnv, "2026-01-01T00:00:00Z;seed=7")
	if got := Now(); !got.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("pinned Now = %v", got)
	}
	a, b := NewRand(), NewRand()
	for i := 0; i < 3; i++ {
		if x, y := a.Float64(), b.Float64(); x != y || x < 0 || x >= 1 {
			t.Fatalf("pinned rand differs: %v %v", x, y)
		}
	}
	t.Setenv(PinEnv, "2026-01-01T00:00:00Z;seed=1")
	if got := NewRand().Float64(); got != 0.6270739405881613 { // the Node.js driver's first pinned Math.random
		t.Errorf("pinned first value = %v", got)
	}
	t.Setenv(PinEnv, "garbage")
	if Now().Year() < 2000 {
		t.Error("unpinned Now is not the real time")
	}
	if r := NewRand().Float64(); r < 0 || r >= 1 {
		t.Errorf("unpinned rand out of range: %v", r)
	}
}

func TestServe(t *testing.T) {
	t.Parallel()
	d := func(fn string, args []Value, out *strings.Builder) (Value, []Value, error) {
		switch fn {
		case "__exports":
			return []Value{"echo"}, nil, nil
		case "echo":
			out.WriteString("hi\n")
			return args[0], []Value{"changed"}, nil
		case "fail":
			return nil, nil, Errorf("RangeError", "no")
		case "plain":
			return nil, nil, errors.New("boom")
		case "panic":
			panic("kaboom")
		case "bad":
			return func() {}, nil, nil
		}
		return nil, nil, Errorf("UnknownFunction", "no %s", fn)
	}
	in := strings.Join([]string{
		`{"id":1,"fn":"__exports"}`,
		`{"id":2,"fn":"echo","args":[{"$t":"nan"}]}`,
		`{"id":3,"fn":"fail","args":[]}`,
		`{"id":4,"fn":"plain","args":[]}`,
		`{"id":5,"fn":"panic","args":[]}`,
		`{"id":6,"fn":"bad","args":[]}`,
		`{"id":7,"fn":"nope","args":[]}`,
		``,
		`not json`,
		`{"id":8,"fn":"echo","args":[{"$t":"zzz"}]}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := ServeIO(context.Background(), strings.NewReader(in), &out, d, "js"); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{
		`{"id":1,"result":{"ok":["echo"]},"panic":"","args_after":[],"stdout":""}`,
		`{"id":2,"result":{"ok":{"$t":"nan"}},"panic":"","args_after":["changed"],"stdout":"hi\n"}`,
		`{"id":3,"result":{"err":{"type":"RangeError","message":"no"}},"panic":"","args_after":[],"stdout":""}`,
		`{"id":4,"result":{"err":{"type":"Error","message":"boom"}},"panic":"","args_after":[],"stdout":""}`,
		`{"id":5,"result":{"err":{"type":"panic","message":"kaboom"}},"panic":"kaboom","args_after":[],"stdout":""}`,
		`{"id":6,"result":{"err":{"type":"EncodeError","message":"type func(): value cannot be encoded"}},"panic":"","args_after":[],"stdout":""}`,
		`{"id":7,"result":{"err":{"type":"UnknownFunction","message":"no nope"}},"panic":"","args_after":[],"stdout":""}`,
	}
	if len(lines) != len(want)+2 {
		t.Fatalf("got %d lines:\n%s", len(lines), out.String())
	}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("line %d:\n got %s\nwant %s", i+1, lines[i], w)
		}
	}
	for _, l := range lines[len(want):] {
		if !strings.Contains(l, `"BadRequest"`) {
			t.Errorf("expected a BadRequest answer, got %s", l)
		}
	}
}

func TestServeStopsOnCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := ServeIO(ctx, strings.NewReader(`{"id":1,"fn":"x"}`+"\n"), &bytes.Buffer{}, nil, "py")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
