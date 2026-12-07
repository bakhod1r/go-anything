package goflow

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bakhod1r/go-anything/internal/lang"
)

func TestSplitCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want []string
		bad  bool
	}{
		{"", nil, false},
		{"   ", nil, false},
		{"sh agent.sh", []string{"sh", "agent.sh"}, false},
		{`sh "/path with space/agent.sh" --flag`, []string{"sh", "/path with space/agent.sh", "--flag"}, false},
		{`sh '/a b/c' "d e"`, []string{"sh", "/a b/c", "d e"}, false},
		{`echo a\ b`, []string{"echo", "a b"}, false},
		{`echo ""`, []string{"echo", ""}, false},
		{`say 'it''s'`, []string{"say", "its"}, false},
		{`echo "unterminated`, nil, true},
		{`echo trailing\`, nil, true},
	}
	for _, tc := range tests {
		got, err := SplitCommand(tc.in)
		if (err != nil) != tc.bad || strings.Join(got, "\x00") != strings.Join(tc.want, "\x00") {
			t.Errorf("SplitCommand(%q) = %q, %v; want %q (bad %v)", tc.in, got, err, tc.want, tc.bad)
		}
	}
}

func TestRunNeedsAWorkloadOrAUnit(t *testing.T) {
	t.Parallel()
	_, err := Run(context.Background(), lang.NewRegistry(), Options{Repo: t.TempDir()})
	if !errors.Is(err, ErrNoWorkload) {
		t.Errorf("err = %v, want ErrNoWorkload", err)
	}
}

func TestBadAgentCommandIsRefusedBeforeAnyWork(t *testing.T) {
	t.Parallel()
	f := &flow{o: Options{Agent: `sh "x`}, res: &Result{}}
	if _, err := f.port(context.Background()); err == nil || !strings.Contains(err.Error(), "--agent") {
		t.Errorf("err = %v", err)
	}
}
