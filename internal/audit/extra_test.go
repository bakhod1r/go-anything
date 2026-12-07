package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// directory as file: open ok on unix, read fails
	for _, err := range Read(dir) {
		if err == nil {
			t.Fatal("want error reading directory")
		}
		break
	}
	bad := filepath.Join(dir, "bad.jsonl")
	if err := os.WriteFile(bad, []byte("\n{not json}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, err := range Read(bad) {
		n++
		if err == nil {
			t.Fatal("want error")
		}
	}
	if n != 1 {
		t.Fatalf("n=%d", n)
	}
}

func TestReadEarlyStop(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "a.jsonl")
	l := fixedLog(p)
	for range 3 {
		if err := l.Append(Event{Cmd: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	for _, err := range Read(p) {
		if err != nil {
			t.Fatal(err)
		}
		n++
		break
	}
	if n != 1 {
		t.Fatal(n)
	}
}

func TestAppendMkdirFails(t *testing.T) {
	t.Parallel()
	f := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(f, nil, 0o644)
	if err := fixedLog(filepath.Join(f, "sub", "a.jsonl")).Append(Event{}); err == nil {
		t.Fatal("want error")
	}
}

func TestDecodeTooLong(t *testing.T) {
	t.Parallel()
	r := strings.NewReader(strings.Repeat("a", maxLine+10))
	var got error
	for _, err := range decode(r) {
		got = err
	}
	if got == nil {
		t.Fatal("want scanner error")
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(`{"v":1,"cmd":"x","pass":true}` + "\n")
	f.Add("\n\n{bad")
	f.Add(`{"v":99}`)
	f.Fuzz(func(t *testing.T, s string) {
		for _, err := range decode(strings.NewReader(s)) {
			if err != nil {
				break
			}
		}
	})
}
