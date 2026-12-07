package worker

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bakhod1r/go-anything/internal/bridge/garuntime"
	"github.com/bakhod1r/go-anything/internal/value"
)

// TestMain turns the test binary into a fake worker when GA_FAKE_WORKER is set.
func TestMain(m *testing.M) {
	if mode := os.Getenv("GA_FAKE_WORKER"); mode != "" {
		os.Exit(fakeWorker(mode))
	}
	os.Exit(m.Run())
}

func fakeWorker(mode string) int {
	d := func(fn string, args []garuntime.Value, out *strings.Builder) (garuntime.Value, []garuntime.Value, error) {
		switch fn {
		case "__exports":
			if mode == "badexports" {
				return garuntime.Int(1), nil, nil
			}
			return []garuntime.Value{"echo", "fail"}, nil, nil
		case "echo":
			out.WriteString("said\n")
			return args[0], nil, nil
		case "fail":
			return nil, nil, garuntime.Errorf("RangeError", "bad")
		case "slow":
			time.Sleep(5 * time.Second)
		case "die":
			fmt.Fprintln(os.Stderr, "going down")
			os.Exit(3)
		case "garbage":
			fmt.Println("this is not json")
			os.Exit(0)
		}
		return nil, nil, nil
	}
	switch mode {
	case "oneshot", "stray":
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if mode == "stray" {
			fmt.Println("stray debug line")
		}
		id := 1
		if i := strings.Index(line, `"id":`); i >= 0 {
			_, _ = fmt.Sscanf(line[i+5:], "%d", &id)
		}
		fmt.Printf(`{"id":%d,"result":{"ok":7},"panic":"","args_after":[],"stdout":""}`+"\n", id)
		if mode == "stray" {
			time.Sleep(30 * time.Second) // stays alive: the client must stop it
		}
		return 0
	}
	if mode == "badid" {
		fmt.Println(`{"id":99,"result":{"ok":1},"panic":"","args_after":[],"stdout":""}`)
		return 0
	}
	if err := garuntime.ServeIO(context.Background(), os.Stdin, os.Stdout, d, "py"); err != nil {
		return 1
	}
	return 0
}

func start(t *testing.T, mode string, timeout time.Duration) *Client {
	t.Helper()
	c, err := Start(context.Background(), os.Args[0], Options{Env: append(os.Environ(), "GA_FAKE_WORKER="+mode), Timeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestCallReturnsResults(t *testing.T) {
	t.Parallel()
	c := start(t, "ok", 0)
	ctx := context.Background()
	resp, err := c.Call(ctx, "echo", []value.V{value.String("hi")})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Result.OK != value.V(value.String("hi")) || resp.Stdout != "said\n" || resp.Panic != "" || resp.ID != 1 {
		t.Errorf("response = %+v", resp)
	}
	if obs := resp.Observed(); obs.Stdout != "said\n" {
		t.Errorf("Observed = %+v", obs)
	}
	resp, err = c.Call(ctx, "fail", nil)
	if err != nil || resp.Result.Err == nil || resp.Result.Err.Type != "RangeError" {
		t.Errorf("error call = %+v, %v", resp, err)
	}
	names, err := c.Exports(ctx)
	if err != nil || strings.Join(names, ",") != "echo,fail" {
		t.Errorf("Exports = %v, %v", names, err)
	}
}

func TestExportsRejectsBadAnswer(t *testing.T) {
	t.Parallel()
	c := start(t, "badexports", 0)
	if _, err := c.Exports(context.Background()); !errors.Is(err, ErrProtocol) {
		t.Fatalf("got %v", err)
	}
}

func TestCallTimeout(t *testing.T) {
	t.Parallel()
	c := start(t, "ok", 200*time.Millisecond)
	began := time.Now()
	_, err := c.Call(context.Background(), "slow", nil)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("got %v, want ErrTimeout", err)
	}
	if time.Since(began) > 3*time.Second {
		t.Errorf("timeout took %v", time.Since(began))
	}
	if _, err := c.Call(context.Background(), "echo", []value.V{value.Null{}}); !errors.Is(err, ErrTimeout) {
		t.Errorf("call after timeout = %v, want the same error", err)
	}
}

func TestCallCancelled(t *testing.T) {
	t.Parallel()
	c := start(t, "ok", time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err := c.Call(ctx, "slow", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func TestWorkerDeath(t *testing.T) {
	t.Parallel()
	c := start(t, "ok", 0)
	_, err := c.Call(context.Background(), "die", nil)
	if !errors.Is(err, ErrClosed) || !strings.Contains(err.Error(), "going down") {
		t.Fatalf("got %v", err)
	}
	if _, err := c.Call(context.Background(), "echo", nil); !errors.Is(err, ErrClosed) {
		t.Errorf("call after death = %v", err)
	}
}

func TestProtocolViolations(t *testing.T) {
	t.Parallel()
	tests := map[string]string{"garbage": "ok", "badid": "badid"}
	for name, mode := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := start(t, mode, 0)
			fn := "echo"
			if name == "garbage" {
				fn = "garbage"
			}
			if _, err := c.Call(context.Background(), fn, []value.V{value.Null{}}); !errors.Is(err, ErrProtocol) {
				t.Fatalf("got %v, want ErrProtocol", err)
			}
		})
	}
}

func TestCallRejectsUnencodableArgs(t *testing.T) {
	t.Parallel()
	c := start(t, "ok", 0)
	if _, err := c.Call(context.Background(), "echo", []value.V{value.String("bad\xff")}); err == nil {
		t.Fatal("invalid UTF-8 argument accepted")
	}
}

func TestStartMissingProgram(t *testing.T) {
	t.Parallel()
	if _, err := Start(context.Background(), "/no/such/worker", Options{}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestDecodeResponse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, line string
		ok         bool
	}{
		{"ok", `{"id":1,"result":{"ok":null},"panic":"","args_after":[1],"stdout":""}`, true},
		{"err", `{"id":1,"result":{"err":{"type":"E","message":"m"}},"panic":"","args_after":[],"stdout":""}`, true},
		{"no result", `{"id":1}`, false},
		{"neither", `{"id":1,"result":{}}`, false},
		{"bad json", `{`, false},
		{"bad value", `{"id":1,"result":{"ok":{"$t":"zzz"}}}`, false},
		{"bad args", `{"id":1,"result":{"ok":1},"args_after":[{"$t":"zzz"}]}`, false},
	}
	for _, tc := range tests {
		_, err := DecodeResponse([]byte(tc.line))
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}
}

func TestResponseSurvivesImmediateExit(t *testing.T) {
	t.Parallel()
	for i := 0; i < 20; i++ {
		c := start(t, "oneshot", 5*time.Second)
		resp, err := c.Call(context.Background(), "x", nil)
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		if resp.Result.OK != value.V(value.Int(7)) {
			t.Fatalf("run %d: response = %+v", i, resp)
		}
	}
}

func TestProtocolFailureKillsTheClient(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"stray", "badid", "garbage"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			c := start(t, mode, 5*time.Second)
			fn := "x"
			if mode == "garbage" {
				fn = "garbage"
			}
			_, err := c.Call(context.Background(), fn, nil)
			if !errors.Is(err, ErrProtocol) {
				t.Fatalf("first call err = %v, want ErrProtocol", err)
			}
			select {
			case <-c.proc.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("process still running after a protocol failure")
			}
			if _, err := c.Call(context.Background(), "x", nil); err == nil {
				t.Fatal("second call succeeded on a dead client")
			}
		})
	}
}
