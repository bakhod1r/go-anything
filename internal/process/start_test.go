package process

import (
	"bufio"
	"context"
	"strings"
	"testing"
	"time"
)

func TestStartEchoesLines(t *testing.T) {
	t.Parallel()
	p, err := Start(context.Background(), Spec{Name: "sh", Args: []string{"-c", "while read l; do echo \"got $l\"; echo oops >&2; done"}})
	if err != nil {
		t.Fatal(err)
	}
	rd := bufio.NewReader(p.Stdout)
	for _, w := range []string{"a", "b"} {
		if _, err := p.Stdin.Write([]byte(w + "\n")); err != nil {
			t.Fatal(err)
		}
		line, err := rd.ReadString('\n')
		if err != nil || strings.TrimSpace(line) != "got "+w {
			t.Fatalf("read %q, %v", line, err)
		}
	}
	if err := p.Close(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
	default:
		t.Error("Done is not closed after Close")
	}
	if !strings.Contains(p.Stderr(), "oops") {
		t.Errorf("Stderr = %q", p.Stderr())
	}
}

func TestStartCancelKillsGroup(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	p, err := Start(ctx, Spec{Name: "sh", Args: []string{"-c", "sleep 30 & sleep 30"}, WaitDelay: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("child still running after cancel")
	}
}

func TestStartClosesStuckChild(t *testing.T) {
	t.Parallel()
	p, err := Start(context.Background(), Spec{Name: "sleep", Args: []string{"30"}, WaitDelay: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if err := p.Close(100 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if time.Since(began) > 3*time.Second {
		t.Errorf("Close took %v", time.Since(began))
	}
}

func TestStartMissingProgram(t *testing.T) {
	t.Parallel()
	if _, err := Start(context.Background(), Spec{Name: "/no/such/program"}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestStartKeepsOutputOfAFastExit(t *testing.T) {
	t.Parallel()
	for i := 0; i < 20; i++ {
		p, err := Start(context.Background(), Spec{Name: "sh", Args: []string{"-c", "echo hello"}})
		if err != nil {
			t.Fatal(err)
		}
		<-p.Done() // the child has exited and been waited on before we read
		line, err := bufio.NewReader(p.Stdout).ReadString('\n')
		if err != nil || strings.TrimSpace(line) != "hello" {
			t.Fatalf("run %d: read %q, %v", i, line, err)
		}
		if err := p.Close(time.Second); err != nil {
			t.Fatal(err)
		}
	}
}
