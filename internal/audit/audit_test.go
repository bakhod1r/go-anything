package audit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bakhod1r/go-anything/internal/goldentest"
)

func fixedLog(path string) Log {
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return Log{Path: path, Now: func() time.Time { return t0 }, Version: "9.9.9"}
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "go", "audit.jsonl")
	l := fixedLog(p)
	in := []Event{
		{Cmd: "record", Unit: "slug", Pass: true, Detail: "212 cases", CasesHash: "ab12"},
		{Cmd: "gate", Unit: "slug", Pass: false, Detail: "behavior failed", PortSHA: "f00"},
	}
	for _, e := range in {
		if err := l.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	var got []Event
	for e, err := range Read(p) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, e)
	}
	if len(got) != 2 {
		t.Fatalf("got %d events", len(got))
	}
	for i, e := range got {
		want := in[i]
		want.V, want.TS, want.ToolVersion = SchemaVersion, "2026-01-02T03:04:05Z", "9.9.9"
		if e != want {
			t.Errorf("event %d = %+v, want %+v", i, e, want)
		}
	}
}

func TestReadMissingIsEmpty(t *testing.T) {
	t.Parallel()
	for _, err := range Read(filepath.Join(t.TempDir(), "none.jsonl")) {
		t.Fatalf("unexpected item, err=%v", err)
	}
}

func TestReadRejects(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, content string
		wantIs        error
	}{
		{"garbage", "not json\n", nil},
		{"future version", `{"v":2,"cmd":"x"}` + "\n", ErrUnsupportedVersion},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := filepath.Join(t.TempDir(), "a.jsonl")
			if err := os.WriteFile(p, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			var gotErr error
			for _, err := range Read(p) {
				gotErr = err
			}
			if gotErr == nil {
				t.Fatal("want error")
			}
			if tc.wantIs != nil && !errors.Is(gotErr, tc.wantIs) {
				t.Fatalf("err = %v, want %v", gotErr, tc.wantIs)
			}
		})
	}
}

func TestAppendFailure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	err := fixedLog(filepath.Join(blocker, "sub", "audit.jsonl")).Append(Event{Cmd: "x"})
	if err == nil || !strings.Contains(err.Error(), "audit") {
		t.Fatalf("err = %v", err)
	}
}

func TestReadEmptyLinesSkipped(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "a.jsonl")
	if err := os.WriteFile(p, []byte("\n"+`{"v":1,"cmd":"c"}`+"\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, err := range Read(p) {
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n != 1 {
		t.Fatalf("n = %d", n)
	}
}

func TestGoldenAuditLine(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "audit.jsonl")
	l := fixedLog(p)
	events := []Event{
		{Cmd: "gate", Unit: "slug", Pass: true, Detail: "all checks passed", PortSHA: "ab12", CasesHash: "cd34"},
		{Cmd: "diff", Unit: "slug", Pass: false, Detail: "3 groups"},
	}
	for _, e := range events {
		if err := l.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	goldentest.Check(t, "audit.jsonl", got)
}
