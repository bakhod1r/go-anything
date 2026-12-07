package cases

import (
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bakhod1r/go-anything/internal/goldentest"
)

func recording(t *testing.T, n int) (fstest.MapFS, string) {
	t.Helper()
	var b strings.Builder
	for i := range n {
		c := sample()
		c.ID = "c-" + string(rune('a'+i))
		line, err := Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	hash, got, err := HashLines(strings.NewReader(b.String()), n)
	if err != nil || got != n {
		t.Fatalf("hash: %v %d", err, got)
	}
	rf, err := MarshalRecordedFrom(RecordedFrom{Fingerprint: "fp", Files: 1, Cases: n, CasesHash: hash, Generated: n, ToolVersion: "0.1.0"})
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{CasesFile: {Data: []byte(b.String())}, RecordedFromFile: {Data: rf}}, b.String()
}

// appendRecorded appends line to the cases and records it in recorded-from.json,
// the way fuzz --save does.
func appendRecorded(t *testing.T, base fstest.MapFS, line string) fstest.MapFS {
	t.Helper()
	m := fstest.MapFS{}
	for k, v := range base {
		m[k] = &fstest.MapFile{Data: append([]byte(nil), v.Data...)}
	}
	m[CasesFile].Data = append(m[CasesFile].Data, []byte(line)...)
	rf, err := ParseRecordedFrom(m[RecordedFromFile].Data)
	if err != nil {
		t.Fatal(err)
	}
	rf, err = rf.WithAppended(strings.NewReader(string(m[CasesFile].Data)))
	if err != nil {
		t.Fatal(err)
	}
	if m[RecordedFromFile].Data, err = MarshalRecordedFrom(rf); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestVerify(t *testing.T) {
	t.Parallel()
	good, goodCases := recording(t, 3)
	edit := func(mut func(fstest.MapFS)) fstest.MapFS {
		m := fstest.MapFS{}
		for k, v := range good {
			m[k] = &fstest.MapFile{Data: append([]byte(nil), v.Data...)}
		}
		mut(m)
		return m
	}
	tests := []struct {
		name     string
		fsys     fs.FS
		current  string
		want     error
		appended int
	}{
		{"ok", good, "fp", nil, 0},
		{"appended and recorded is fine", appendRecorded(t, good, strings.Split(goodCases, "\n")[0]+"\n"), "fp", nil, 1},
		{"appended by hand is tampering", edit(func(m fstest.MapFS) {
			m[CasesFile].Data = append(m[CasesFile].Data, []byte(strings.Split(goodCases, "\n")[0]+"\n")...)
		}), "fp", ErrTampered, 0},
		{"recorded append edited later", func() fstest.MapFS {
			m := appendRecorded(t, good, strings.Split(goodCases, "\n")[0]+"\n")
			m[CasesFile].Data = []byte(strings.ReplaceAll(string(m[CasesFile].Data), "c-a", "c-z"))
			return m
		}(), "fp", ErrTampered, 0},
		{"legacy fnv hash", edit(func(m fstest.MapFS) {
			rf, _ := MarshalRecordedFrom(RecordedFrom{Fingerprint: "fp", Cases: 3, CasesHash: "e3b0c44298fc1c14"})
			m[RecordedFromFile].Data = rf
		}), "fp", ErrLegacyHash, 0},
		{"recorded-from missing", edit(func(m fstest.MapFS) { delete(m, RecordedFromFile) }), "fp", ErrMissing, 0},
		{"cases missing", edit(func(m fstest.MapFS) { delete(m, CasesFile) }), "fp", ErrMissing, 0},
		{"first line edited", edit(func(m fstest.MapFS) {
			m[CasesFile].Data = []byte(strings.Replace(goodCases, "hello-world", "hello_world", 1))
		}), "fp", ErrTampered, 0},
		{"line removed", edit(func(m fstest.MapFS) { m[CasesFile].Data = []byte(strings.SplitAfter(goodCases, "\n")[0]) }), "fp", ErrTampered, 0},
		{"stale", good, "other", ErrStale, 0},
		{"empty cases file", edit(func(m fstest.MapFS) { m[CasesFile].Data = nil }), "fp", ErrEmpty, 0},
		{"zero recorded", edit(func(m fstest.MapFS) {
			rf, _ := MarshalRecordedFrom(RecordedFrom{Fingerprint: "fp"})
			m[RecordedFromFile].Data = rf
		}), "fp", ErrEmpty, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			v, err := Verify(tc.fsys, tc.current)
			if tc.want == nil {
				if err != nil || v.Appended != tc.appended {
					t.Fatalf("err %v appended %d", err, v.Appended)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestVerifyEmptyFingerprintFailsClosed(t *testing.T) {
	t.Parallel()
	fsys, _ := recording(t, 1)
	rf, _ := MarshalRecordedFrom(RecordedFrom{Fingerprint: "", Cases: 1, CasesHash: strings.Repeat("0", 64)})
	fsys[RecordedFromFile].Data = rf
	if _, err := Verify(fsys, ""); err == nil {
		t.Fatal("an empty fingerprint must not verify")
	}
}

func TestParseRecordedFromRejects(t *testing.T) {
	t.Parallel()
	for name, in := range map[string]string{
		"future major": `{"format":"go-anything/recorded-from@2"}`,
		"no format":    `{}`,
		"unknown key":  `{"format":"go-anything/recorded-from@1","zzz":1}`,
		"garbage":      `[`,
	} {
		if _, err := ParseRecordedFrom([]byte(in)); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	var ve *VersionError
	_, err := ParseRecordedFrom([]byte(`{"format":"go-anything/recorded-from@7"}`))
	if !errors.As(err, &ve) || ve.Got != 7 {
		t.Errorf("want VersionError for @7, got %v", err)
	}
}

func TestRecordedFromRoundTrip(t *testing.T) {
	t.Parallel()
	in := RecordedFrom{Fingerprint: "ab", Files: 3, Cases: 212, CasesHash: "cd", Generated: 256, Dropped: 1, Nondeterministic: 2, ToolVersion: "0.1.0"}
	b, err := MarshalRecordedFrom(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := ParseRecordedFrom(b)
	in.Format = RecordedFromFormat
	if err != nil || !reflect.DeepEqual(out, in) {
		t.Fatalf("got %+v, %v", out, err)
	}
}

func TestHashLines(t *testing.T) {
	t.Parallel()
	h2, total, _ := HashLines(strings.NewReader("a\nb\n\nc\n"), 2)
	h2b, _, _ := HashLines(strings.NewReader("a\nb\nzzz\n"), 2)
	if total != 3 || h2 != h2b {
		t.Fatalf("total %d, hashes %s %s: only the first n lines count", total, h2, h2b)
	}
	if hAll, _, _ := HashLines(strings.NewReader("a\nb\nc\n"), -1); hAll == h2 {
		t.Fatal("hash over all lines should differ")
	}
}

func TestGoldenRecordedFrom(t *testing.T) {
	t.Parallel()
	b, err := MarshalRecordedFrom(RecordedFrom{Fingerprint: "9c1185a5c5e9fc54", Files: 3, Cases: 212, CasesHash: "e3b0c44298fc1c14", Generated: 256, Dropped: 1, Nondeterministic: 2, ToolVersion: "0.1.0"})
	if err != nil {
		t.Fatal(err)
	}
	goldentest.Check(t, "recorded-from.json", b)
}
