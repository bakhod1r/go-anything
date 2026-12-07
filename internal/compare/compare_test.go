package compare

import (
	"math"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/value"
)

func ret(v value.V) Observed { return Observed{Result: cases.Result{OK: v}} }
func thrown(typ, msg string) Observed {
	return Observed{Result: cases.Result{Err: &cases.Error{Type: typ, Message: msg}}}
}
func obj(kv ...any) value.Object {
	var es []value.Entry
	for i := 0; i < len(kv); i += 2 {
		es = append(es, value.Entry{Key: kv[i].(string), Value: kv[i+1].(value.V)})
	}
	return value.Object{Entries: es}
}

func TestCompare(t *testing.T) {
	t.Parallel()
	nan, negZero := value.Float(math.NaN()), value.Float(math.Copysign(0, -1))
	tests := []struct {
		name       string
		want, got  Observed
		opts       Options
		match      bool
		channel    string
		path, kind string
	}{
		{name: "equal ints", want: ret(value.Int(1)), got: ret(value.Int(1)), match: true},
		{name: "ok vs err", want: ret(value.Int(1)), got: thrown("E", "m"), channel: ChanOutcome, path: "$", kind: KindKind},
		{name: "err vs ok", want: thrown("E", "m"), got: ret(value.Null{}), channel: ChanOutcome, path: "$", kind: KindKind},
		{name: "same err type, different message, messages off", want: thrown("E", "a"), got: thrown("E", "b"), match: true},
		{name: "different message, messages on", want: thrown("E", "a"), got: thrown("E", "b"), opts: Options{Messages: true}, channel: ChanThrow, path: "$.message", kind: KindText},
		{name: "same message, messages on", want: thrown("E", "a"), got: thrown("E", "a"), opts: Options{Messages: true}, match: true},
		{name: "different err type", want: thrown("TypeError", ""), got: thrown("ValueError", ""), channel: ChanThrow, path: "$.type", kind: KindType},
		{name: "nan equals nan", want: ret(nan), got: ret(nan), match: true},
		{name: "nan vs number", want: ret(nan), got: ret(value.Float(1)), channel: ChanReturn, path: "$", kind: KindValue},
		{name: "-0 vs 0", want: ret(negZero), got: ret(value.Float(0)), channel: ChanReturn, path: "$", kind: KindValue},
		{name: "-0 equals -0", want: ret(negZero), got: ret(negZero), match: true},
		{name: "-0 vs 0 even with tolerance", want: ret(negZero), got: ret(value.Float(0)), opts: Options{FloatTolerance: 0.5}, channel: ChanReturn, path: "$", kind: KindValue},
		{name: "bit exact floats differ", want: ret(value.Float(0.1)), got: ret(value.Float(0.1 + 1e-17 + 1e-16)), channel: ChanReturn, path: "$", kind: KindValue},
		{name: "tolerance matches near floats", want: ret(value.Float(1000)), got: ret(value.Float(1000.0000001)), opts: Options{FloatTolerance: 1e-9}, match: true},
		{name: "tolerance too small", want: ret(value.Float(1000)), got: ret(value.Float(1000.1)), opts: Options{FloatTolerance: 1e-9}, channel: ChanReturn, path: "$", kind: KindValue},
		{name: "tolerance floor of 1 near zero", want: ret(value.Float(0)), got: ret(value.Float(5e-10)), opts: Options{FloatTolerance: 1e-9}, match: true},
		{name: "invalid tolerance fails closed", want: ret(value.Float(1)), got: ret(value.Float(1.0000001)), opts: Options{FloatTolerance: 2}, channel: ChanReturn, path: "$", kind: KindValue},
		{name: "inf equal", want: ret(value.Float(math.Inf(1))), got: ret(value.Float(math.Inf(1))), opts: Options{FloatTolerance: 0.5}, match: true},
		{name: "inf vs finite", want: ret(value.Float(math.Inf(1))), got: ret(value.Float(1e308)), opts: Options{FloatTolerance: 0.5}, channel: ChanReturn, path: "$", kind: KindValue},
		{name: "int vs float", want: ret(value.Int(3)), got: ret(value.Float(3)), channel: ChanReturn, path: "$", kind: KindKind},
		{name: "float32 rounding matches", want: ret(value.Float(0.1)), got: ret(value.Float(float64(float32(0.1)))), opts: Options{Float32: true}, match: true},
		{name: "float32 rounding off differs", want: ret(value.Float(0.1)), got: ret(value.Float(float64(float32(0.1)))), channel: ChanReturn, path: "$", kind: KindValue},
		{name: "wide vs int", want: ret(value.Int(1)), got: ret(value.Wide{N: mustBig("99999999999999999999")}), channel: ChanReturn, path: "$", kind: KindValue},
		{name: "wide equal", want: ret(value.Wide{N: mustBig("99999999999999999999")}), got: ret(value.Wide{N: mustBig("99999999999999999999")}), match: true},
		{name: "wide differ", want: ret(value.Wide{N: mustBig("99999999999999999999")}), got: ret(value.Wide{N: mustBig("99999999999999999998")}), channel: ChanReturn, path: "$", kind: KindValue},
		{name: "same key order", want: ret(obj("a", value.Int(1), "b", value.Int(2))), got: ret(obj("a", value.Int(1), "b", value.Int(2))), match: true},
		{name: "key order differs", want: ret(obj("a", value.Int(1), "b", value.Int(2))), got: ret(obj("b", value.Int(2), "a", value.Int(1))), channel: ChanReturn, path: "$", kind: KindKeyOrder},
		{name: "key order ignored", want: ret(obj("a", value.Int(1), "b", value.Int(2))), got: ret(obj("b", value.Int(2), "a", value.Int(1))), opts: Options{IgnoreKeyOrder: true}, match: true},
		{name: "missing key", want: ret(obj("a", value.Int(1), "b", value.Int(2))), got: ret(obj("a", value.Int(1))), channel: ChanReturn, path: "$.b", kind: KindMissingKey},
		{name: "extra key", want: ret(obj("a", value.Int(1))), got: ret(obj("a", value.Int(1), "z z", value.Int(2))), channel: ChanReturn, path: `$["z z"]`, kind: KindExtraKey},
		{name: "nested path", want: ret(obj("items", value.List{obj("name", value.String("a"))})), got: ret(obj("items", value.List{obj("name", value.String("b"))})), channel: ChanReturn, path: "$.items[0].name", kind: KindText},
		{name: "list length", want: ret(value.List{value.Int(1)}), got: ret(value.List{}), channel: ChanReturn, path: "$", kind: KindLength},
		{name: "list element", want: ret(value.List{value.Int(1), value.Int(2)}), got: ret(value.List{value.Int(1), value.Int(3)}), channel: ChanReturn, path: "$[1]", kind: KindValue},
		{name: "list vs tuple", want: ret(value.List{}), got: ret(value.Tuple{}), channel: ChanReturn, path: "$", kind: KindKind},
		{name: "tuple ordered", want: ret(value.Tuple{value.Int(1), value.Int(2)}), got: ret(value.Tuple{value.Int(2), value.Int(1)}), channel: ChanReturn, path: "$[0]", kind: KindValue},
		{name: "unordered sets as multisets", want: ret(value.Set{Items: []value.V{value.Int(1), value.Int(2)}}), got: ret(value.Set{Items: []value.V{value.Int(2), value.Int(1)}}), match: true},
		{name: "unordered sets multiplicity", want: ret(value.Set{Items: []value.V{value.Int(1), value.Int(1), value.Int(2)}}), got: ret(value.Set{Items: []value.V{value.Int(1), value.Int(2), value.Int(2)}}), channel: ChanReturn, path: "$", kind: KindValue},
		{name: "set length", want: ret(value.Set{Items: []value.V{value.Int(1)}}), got: ret(value.Set{}), channel: ChanReturn, path: "$", kind: KindLength},
		{name: "ordered sets keep order", want: ret(value.Set{Items: []value.V{value.Int(1), value.Int(2)}, Ordered: true}), got: ret(value.Set{Items: []value.V{value.Int(2), value.Int(1)}, Ordered: true}), channel: ChanReturn, path: "$[0]", kind: KindValue},
		{name: "ordered vs unordered set", want: ret(value.Set{Ordered: true}), got: ret(value.Set{}), channel: ChanReturn, path: "$", kind: KindKind},
		{name: "map missing key", want: ret(value.Map{Pairs: []value.Pair{{Key: value.Int(1), Value: value.Int(1)}}}), got: ret(value.Map{}), channel: ChanReturn, path: "${1}", kind: KindMissingKey},
		{name: "map value differs", want: ret(value.Map{Pairs: []value.Pair{{Key: value.Int(1), Value: value.Int(1)}}}), got: ret(value.Map{Pairs: []value.Pair{{Key: value.Int(1), Value: value.Int(2)}}}), channel: ChanReturn, path: "${1}", kind: KindValue},
		{name: "map order", want: ret(value.Map{Pairs: []value.Pair{{Key: value.Int(1), Value: value.Null{}}, {Key: value.Int(2), Value: value.Null{}}}}), got: ret(value.Map{Pairs: []value.Pair{{Key: value.Int(2), Value: value.Null{}}, {Key: value.Int(1), Value: value.Null{}}}}), channel: ChanReturn, path: "$", kind: KindKeyOrder},
		{name: "instance class", want: ret(value.Instance{Class: "A"}), got: ret(value.Instance{Class: "B"}), channel: ChanReturn, path: "$", kind: KindType},
		{name: "instance field", want: ret(value.Instance{Class: "A", Fields: obj("x", value.Int(1))}), got: ret(value.Instance{Class: "A", Fields: obj("x", value.Int(2))}), channel: ChanReturn, path: "$.x", kind: KindValue},
		{name: "date same instant", want: ret(mustDate("2026-01-01T00:00:00Z")), got: ret(mustDate("2026-01-01T01:00:00+01:00")), match: true},
		{name: "date differs", want: ret(mustDate("2026-01-01T00:00:00Z")), got: ret(mustDate("2026-01-02T00:00:00Z")), channel: ChanReturn, path: "$", kind: KindValue},
		{name: "bytes", want: ret(value.Bytes("a")), got: ret(value.Bytes("b")), channel: ChanReturn, path: "$", kind: KindValue},
		{name: "null vs nil", want: ret(nil), got: ret(value.Null{}), match: true},
		{name: "kind mismatch", want: ret(value.String("1")), got: ret(value.Int(1)), channel: ChanReturn, path: "$", kind: KindKind},
		{name: "args_after differs", want: Observed{Result: cases.Result{OK: value.Null{}}, ArgsAfter: []value.V{value.List{value.Int(1)}}}, got: Observed{Result: cases.Result{OK: value.Null{}}, ArgsAfter: []value.V{value.List{value.Int(2)}}}, channel: ChanArgsPost, path: "$[0][0]", kind: KindValue},
		{name: "args_after length", want: Observed{Result: cases.Result{OK: value.Null{}}, ArgsAfter: []value.V{value.Int(1)}}, got: ret(value.Null{}), channel: ChanArgsPost, path: "$", kind: KindLength},
		{name: "stdout differs", want: Observed{Result: cases.Result{OK: value.Null{}}, Stdout: "hello"}, got: Observed{Result: cases.Result{OK: value.Null{}}, Stdout: "hellp"}, channel: ChanStdout, path: "$", kind: KindText},
		{name: "channel order: return beats stdout", want: Observed{Result: cases.Result{OK: value.Int(1)}, Stdout: "a"}, got: Observed{Result: cases.Result{OK: value.Int(2)}, Stdout: "b"}, channel: ChanReturn, path: "$", kind: KindValue},
		{name: "channel order: args_after beats stdout", want: Observed{Result: cases.Result{OK: value.Int(1)}, ArgsAfter: []value.V{value.Int(1)}, Stdout: "a"}, got: Observed{Result: cases.Result{OK: value.Int(1)}, ArgsAfter: []value.V{value.Int(2)}, Stdout: "b"}, channel: ChanArgsPost, path: "$[0]", kind: KindValue},
		{name: "panic never matches", want: ret(value.Int(1)), got: Observed{Result: cases.Result{OK: value.Int(1)}, Panic: "boom"}, channel: ChanPanic, path: "$", kind: KindText},
		{name: "panic beats a matching error", want: thrown("E", ""), got: Observed{Result: cases.Result{Err: &cases.Error{Type: "E"}}, Panic: "x"}, channel: ChanPanic, path: "$", kind: KindText},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			at := Compare(tc.want, tc.got, tc.opts)
			if tc.match {
				if at != nil {
					t.Fatalf("want match, got %v", at)
				}
				return
			}
			if at == nil {
				t.Fatal("want a difference, got none")
			}
			if at.Channel != tc.channel || at.Path != tc.path || at.Kind != tc.kind {
				t.Fatalf("got channel=%q path=%q kind=%q (%v); want %q %q %q", at.Channel, at.Path, at.Kind, at, tc.channel, tc.path, tc.kind)
			}
		})
	}
}

func TestAtTypesAndContext(t *testing.T) {
	t.Parallel()
	at := Compare(ret(value.Int(1)), ret(value.String("x")), Options{})
	if at.ExpectedType != "int" || at.ActualType != "string" {
		t.Fatalf("types %q %q", at.ExpectedType, at.ActualType)
	}
	at = Compare(thrown("A", ""), thrown("B", ""), Options{})
	if at.ExpectedType != "A" || at.ActualType != "B" {
		t.Fatalf("throw types %q %q", at.ExpectedType, at.ActualType)
	}
	if s := at.String(); !strings.Contains(s, "throw") {
		t.Fatalf("String = %q", s)
	}
}

func TestTextContext(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, want, got, wantCtx, gotCtx string
	}{
		{"short", "hello", "hallo", "h[[e]]llo", "h[[a]]llo"},
		{"first char", "abc", "xbc", "[[a]]bc", "[[x]]bc"},
		{"prefix shorter", "ab", "abc", "ab[[]]", "ab[[c]]"},
		{"prefix longer", "abc", "ab", "ab[[c]]", "ab[[]]"},
		{"long strings are windowed", strings.Repeat("a", 40) + "X" + strings.Repeat("b", 40), strings.Repeat("a", 40) + "Y" + strings.Repeat("b", 40),
			"…" + strings.Repeat("a", 8) + "[[X]]" + strings.Repeat("b", 7) + "…", "…" + strings.Repeat("a", 8) + "[[Y]]" + strings.Repeat("b", 7) + "…"},
		{"unicode is by character", "héllo", "hello", "h[[é]]llo", "h[[e]]llo"},
	}
	for _, tc := range tests {
		at := Compare(Observed{Result: cases.Result{OK: value.String(tc.want)}}, Observed{Result: cases.Result{OK: value.String(tc.got)}}, Options{})
		if at == nil || at.Kind != KindText {
			t.Fatalf("%s: %v", tc.name, at)
		}
		if at.Context.Expected != tc.wantCtx || at.Context.Actual != tc.gotCtx {
			t.Errorf("%s: context %q / %q, want %q / %q", tc.name, at.Context.Expected, at.Context.Actual, tc.wantCtx, tc.gotCtx)
		}
	}
}

func TestLeafContextIsShortened(t *testing.T) {
	t.Parallel()
	at := Compare(ret(value.Bytes(strings.Repeat("a", 100))), ret(value.Bytes(strings.Repeat("b", 100))), Options{})
	if n := len([]rune(at.Context.Expected)); n != 33 || !strings.HasSuffix(at.Context.Expected, "…") {
		t.Fatalf("context %q (%d runes)", at.Context.Expected, n)
	}
}

func TestOptionsValidate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		t     float64
		large bool
		ok    bool
	}{
		{0, false, true}, {1e-9, false, true}, {1e-6, false, true}, {1e-3, false, false}, {1e-3, true, true},
		{1, true, false}, {-1e-9, false, false}, {math.NaN(), true, false},
	}
	for _, tc := range tests {
		err := Options{FloatTolerance: tc.t}.Validate(tc.large)
		if (err == nil) != tc.ok {
			t.Errorf("Validate(%v, large=%v) = %v, want ok=%v", tc.t, tc.large, err, tc.ok)
		}
	}
}

func TestKeyPath(t *testing.T) {
	t.Parallel()
	tests := map[string]string{"name": ".name", "_x1": "._x1", "$a": ".$a", "1a": `["1a"]`, "": `[""]`, "a b": `["a b"]`, "a.b": `["a.b"]`}
	for k, want := range tests {
		if got := keyPath(k); got != want {
			t.Errorf("keyPath(%q) = %q, want %q", k, got, want)
		}
	}
	if got := keyPath("\xff"); got != "[?]" {
		t.Errorf("invalid utf8 key = %q", got)
	}
}

func TestLoosening(t *testing.T) {
	t.Parallel()
	tests := []struct {
		l    Loosening
		want string
	}{
		{Loosening{}, "comparison: exact"},
		{Loosening{Options: Options{Messages: true}}, "comparison: exact"},
		{Loosening{Options: Options{FloatTolerance: 1e-9, IgnoreKeyOrder: true}, KnownDiffs: 2, DroppedInputs: 3},
			"comparison loosened: float tolerance 1e-9, key order ignored, 2 known differences, 3 inputs dropped"},
		{Loosening{KnownDiffs: 1, DroppedInputs: 1}, "comparison loosened: 1 known difference, 1 input dropped"},
		{Loosening{Options: Options{FloatTolerance: 0.5}}, "comparison loosened: float tolerance 0.5"},
		{Loosening{Options: Options{FloatTolerance: 1.5e-7}}, "comparison loosened: float tolerance 1.5e-7"},
	}
	for _, tc := range tests {
		if got := tc.l.Header(); got != tc.want {
			t.Errorf("Header() = %q, want %q", got, tc.want)
		}
	}
	if got := MessagesNote(Options{}, 4); got != "error messages not compared: 4" {
		t.Errorf("MessagesNote = %q", got)
	}
	if MessagesNote(Options{Messages: true}, 4) != "" || MessagesNote(Options{}, 0) != "" {
		t.Error("MessagesNote should be empty when messages are compared or nothing threw")
	}
}
