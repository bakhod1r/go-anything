package cases

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bakhod1r/go-anything/internal/goldentest"
	"github.com/bakhod1r/go-anything/internal/value"
)

func sample() Case {
	return Case{
		ID: "slugify-0007", Fn: "slugify",
		Args:      []value.V{value.String("Hello World")},
		Result:    Result{OK: value.String("hello-world")},
		ArgsAfter: []value.V{value.String("Hello World")},
		Source:    SourceGenerated,
	}
}

const sampleLine = `{"v":1,"id":"slugify-0007","fn":"slugify","args":["Hello World"],"result":{"ok":"hello-world"},"args_after":["Hello World"],"stdout":"","source":"generated"}`

func TestMarshalMatchesPlanExample(t *testing.T) {
	t.Parallel()
	got, err := Marshal(sample())
	if err != nil || string(got) != sampleLine {
		t.Fatalf("got %s, %v", got, err)
	}
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()
	errCase := sample()
	errCase.ID, errCase.Result = "e-1", Result{Err: &Error{Type: "TypeError", Message: "bad \"x\""}}
	nullOK := sample()
	nullOK.ID, nullOK.Result = "n-1", Result{OK: value.Null{}}
	rich := Case{
		ID: "r-1", Fn: "Owner.method", Source: SourceFuzz, Stdout: "printed\n",
		Args:      []value.V{value.Float(math.NaN()), value.Int(1), value.Object{Entries: []value.Entry{{Key: "k", Value: value.List{}}}}},
		Result:    Result{OK: value.Float(math.Inf(-1))},
		ArgsAfter: []value.V{},
	}
	for _, c := range []Case{sample(), errCase, nullOK, rich} {
		b, err := Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		back, err := Unmarshal(b)
		if err != nil {
			t.Fatalf("%s: %v", b, err)
		}
		again, err := Marshal(back)
		if err != nil || !bytes.Equal(b, again) {
			t.Fatalf("round trip differs:\n%s\n%s", b, again)
		}
		if back.Result.IsErr() != c.Result.IsErr() {
			t.Fatalf("IsErr changed")
		}
	}
}

func TestMarshalRejects(t *testing.T) {
	t.Parallel()
	bad := func(mut func(*Case)) Case { c := sample(); mut(&c); return c }
	for name, c := range map[string]Case{
		"no id":      bad(func(c *Case) { c.ID = "" }),
		"no fn":      bad(func(c *Case) { c.Fn = "" }),
		"bad source": bad(func(c *Case) { c.Source = "made-up" }),
		"bad utf8":   bad(func(c *Case) { c.Stdout = "\xff" }),
		"bad arg":    bad(func(c *Case) { c.Args = []value.V{value.String("\xff")} }),
		"bad result": bad(func(c *Case) { c.Result = Result{OK: value.String("\xff")} }),
		"bad err":    bad(func(c *Case) { c.Result = Result{Err: &Error{Type: "\xff"}} }),
	} {
		if _, err := Marshal(c); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestUnmarshalRejects(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, in string
		want     error
	}{
		{"future version", strings.Replace(sampleLine, `"v":1`, `"v":2`, 1), ErrUnsupportedVersion},
		{"no version", strings.Replace(sampleLine, `"v":1,`, ``, 1), ErrUnsupportedVersion},
		{"unknown field", strings.Replace(sampleLine, `"v":1`, `"v":1,"extra":1`, 1), ErrInvalidCase},
		{"missing result", strings.Replace(sampleLine, `"result":{"ok":"hello-world"},`, ``, 1), ErrInvalidCase},
		{"missing stdout", strings.Replace(sampleLine, `"stdout":"",`, ``, 1), ErrInvalidCase},
		{"bad source", strings.Replace(sampleLine, `"generated"`, `"magic"`, 1), ErrInvalidCase},
		{"ok and err", strings.Replace(sampleLine, `{"ok":"hello-world"}`, `{"ok":1,"err":{"type":"E","message":""}}`, 1), ErrInvalidCase},
		{"neither", strings.Replace(sampleLine, `{"ok":"hello-world"}`, `{}`, 1), ErrInvalidCase},
		{"bad value", strings.Replace(sampleLine, `"Hello World"]`, `{"$t":"nope"}]`, 1), value.ErrUnknownTag},
		{"garbage", `not json`, ErrInvalidCase},
		{"no id", strings.Replace(sampleLine, `"id":"slugify-0007",`, ``, 1), ErrInvalidCase},
	}
	for _, tc := range tests {
		if _, err := Unmarshal([]byte(tc.in)); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	var ve *VersionError
	_, err := Unmarshal([]byte(strings.Replace(sampleLine, `"v":1`, `"v":9`, 1)))
	if !errors.As(err, &ve) || ve.Got != 9 || ve.Hint == "" {
		t.Errorf("want *VersionError with a hint, got %v", err)
	}
}

func TestUnmarshalInput(t *testing.T) {
	t.Parallel()
	in, err := UnmarshalInput([]byte(`{"fn":"f","args":[1,"a"]}`))
	if err != nil || in.Fn != "f" || len(in.Args) != 2 || in.Source != SourceGiven {
		t.Fatalf("got %+v, %v", in, err)
	}
	for _, bad := range []string{`{"fn":"f"}`, `{"args":[]}`, `{"fn":"f","args":[{"$t":"x"}]}`, `{"fn":"f","args":[],"z":1}`, `x`} {
		if _, err := UnmarshalInput([]byte(bad)); err == nil {
			t.Errorf("%s: want error", bad)
		}
	}
}

func TestReadWriteStream(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	w := NewWriter(&buf)
	for i := range 3 {
		c := sample()
		c.ID = fmt.Sprintf("c-%d", i)
		if err := w.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil || w.Count() != 3 {
		t.Fatalf("flush %v count %d", err, w.Count())
	}
	data := "\n" + buf.String() + "\n"
	n := 0
	for c, err := range Read(strings.NewReader(data)) {
		if err != nil {
			t.Fatal(err)
		}
		if c.ID != fmt.Sprintf("c-%d", n) {
			t.Fatalf("order: %s", c.ID)
		}
		n++
	}
	if n != 3 {
		t.Fatalf("n = %d", n)
	}
	// early stop
	for _, err := range Read(strings.NewReader(data)) {
		if err != nil {
			t.Fatal(err)
		}
		break
	}
}

func TestReadReportsLine(t *testing.T) {
	t.Parallel()
	data := sampleLine + "\n" + "garbage\n" + sampleLine + "\n"
	var seen int
	var last error
	for _, err := range Read(strings.NewReader(data)) {
		seen++
		last = err
	}
	if seen != 2 || last == nil || !strings.Contains(last.Error(), "line 2") {
		t.Fatalf("seen %d err %v", seen, last)
	}
}

func TestReadHugeLine(t *testing.T) {
	t.Parallel()
	c := sample()
	c.Stdout = strings.Repeat("x", 2<<20) // beyond bufio's default 64 KiB
	b, _ := Marshal(c)
	for got, err := range Read(bytes.NewReader(b)) {
		if err != nil || len(got.Stdout) != 2<<20 {
			t.Fatalf("err %v len %d", err, len(got.Stdout))
		}
	}
}

func TestWriterRejectsBadCase(t *testing.T) {
	t.Parallel()
	w := NewWriter(&bytes.Buffer{})
	c := sample()
	c.Source = ""
	if err := w.Write(c); err == nil || w.Count() != 0 {
		t.Fatalf("err %v count %d", err, w.Count())
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWriterIOError(t *testing.T) {
	t.Parallel()
	w := NewWriter(failWriter{})
	big := sample()
	big.Stdout = strings.Repeat("x", 1<<20)
	if err := w.Write(big); err == nil {
		if err := w.Flush(); err == nil {
			t.Fatal("want an error from the failing writer")
		}
	}
}

func FuzzCasesDecode(f *testing.F) {
	f.Add(sampleLine)
	f.Add(`{"v":1,"id":"a","fn":"f","args":[],"result":{"err":{"type":"E","message":"m"}},"args_after":[],"stdout":"x","source":"fuzz"}`)
	f.Add(`{"v":1,"id":"a","fn":"f","args":[{"$t":"nan"}],"result":{"ok":null},"args_after":[],"stdout":"","source":"given"}`)
	f.Fuzz(func(t *testing.T, in string) {
		c, err := Unmarshal([]byte(in))
		if err != nil {
			return
		}
		b1, err := Marshal(c)
		if err != nil {
			t.Fatalf("decoded case does not encode: %v", err)
		}
		c2, err := Unmarshal(b1)
		if err != nil {
			t.Fatalf("canonical line does not decode: %v\n%s", err, b1)
		}
		b2, err := Marshal(c2)
		if err != nil || !bytes.Equal(b1, b2) {
			t.Fatalf("not idempotent:\n%s\n%s", b1, b2)
		}
	})
}

func ExampleMarshal() {
	b, _ := Marshal(Case{
		ID: "add-0001", Fn: "add", Source: SourceGenerated,
		Args:   []value.V{value.Int(1), value.Int(2)},
		Result: Result{OK: value.Int(3)},
	})
	fmt.Println(string(b))
	// Output: {"v":1,"id":"add-0001","fn":"add","args":[1,2],"result":{"ok":3},"args_after":[],"stdout":"","source":"generated"}
}

func ExampleVerify() {
	lines := sampleLine + "\n"
	hash, n, _ := HashLines(strings.NewReader(lines), 1)
	rf, _ := MarshalRecordedFrom(RecordedFrom{Fingerprint: "fp1", Cases: n, CasesHash: hash})
	fsys := fstest.MapFS{
		CasesFile:        {Data: []byte(lines)},
		RecordedFromFile: {Data: rf},
	}
	v, err := Verify(fsys, "fp1")
	fmt.Println(v.Total, err)
	_, err = Verify(fsys, "changed")
	fmt.Println(errors.Is(err, ErrStale))
	// Output:
	// 1 <nil>
	// true
}

func TestGoldenCases(t *testing.T) {
	t.Parallel()
	errCase := sample()
	errCase.ID, errCase.Fn, errCase.Source = "slugify-0008", "slugify", SourceGiven
	errCase.Args = []value.V{value.Null{}}
	errCase.Result = Result{Err: &Error{Type: "TypeError", Message: "expected a string"}}
	rich := Case{
		ID: "stats-0001", Fn: "Stats.mean", Source: SourceTests, Stdout: "computing\n",
		Args:      []value.V{value.List{value.Float(1), value.Float(2.5), value.Float(math.NaN())}, value.Object{Entries: []value.Entry{{Key: "k", Value: value.Int(1)}}}},
		Result:    Result{OK: value.Float(math.Copysign(0, -1))},
		ArgsAfter: []value.V{value.List{value.Float(1)}, value.Null{}},
	}
	var buf bytes.Buffer
	w := NewWriter(&buf)
	for _, c := range []Case{sample(), errCase, rich} {
		if err := w.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	goldentest.Check(t, "cases.jsonl", buf.Bytes())
	for c, err := range Read(bytes.NewReader(buf.Bytes())) {
		if err != nil {
			t.Fatalf("golden file does not read back: %v (%s)", err, c.ID)
		}
	}
}
