package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/bakhod1r/go-anything/internal/process"
)

func newServer(allowWrite bool) *Server {
	return &Server{
		Name: "test", Version: "9", AllowWrite: allowWrite,
		Tools: []Tool{
			{Name: "look", Description: "reads", InputSchema: json.RawMessage(`{"type":"object"}`), ReadOnly: true, Annotations: Annotations{ReadOnlyHint: true}},
			{Name: "change", Description: "writes", InputSchema: json.RawMessage(`{"type":"object"}`)},
		},
		Handler: func(_ context.Context, tool string, args json.RawMessage) (string, bool, error) {
			switch tool {
			case "look":
				return `{"seen":` + string(args) + `}`, false, nil
			case "change":
				return "changed", false, nil
			}
			return "", false, errors.New("no handler")
		},
	}
}

// exchange sends the lines to a server and returns its output lines.
func exchange(t *testing.T, s *Server, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	in := strings.NewReader(strings.Join(lines, "\n") + "\n")
	if err := s.Serve(context.Background(), in, &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var msgs []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("output line is not JSON: %q", l)
		}
		if m["jsonrpc"] != "2.0" {
			t.Errorf("not JSON-RPC 2.0: %q", l)
		}
		msgs = append(msgs, m)
	}
	return msgs
}

func TestInitializeListAndPing(t *testing.T) {
	t.Parallel()
	msgs := exchange(t, newServer(false),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"a","method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
	)
	if len(msgs) != 3 {
		t.Fatalf("%d responses, want 3 (a notification gets none): %v", len(msgs), msgs)
	}
	init := msgs[0]["result"].(map[string]any)
	if init["protocolVersion"] != "2025-03-26" || init["serverInfo"].(map[string]any)["name"] != "test" {
		t.Errorf("initialize = %v", init)
	}
	if _, ok := init["capabilities"].(map[string]any)["tools"]; !ok {
		t.Errorf("no tools capability: %v", init)
	}
	if msgs[1]["id"] != "a" || len(msgs[1]["result"].(map[string]any)) != 0 {
		t.Errorf("ping = %v", msgs[1])
	}
	tools := msgs[2]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["name"] != "look" || tools[0].(map[string]any)["annotations"].(map[string]any)["readOnlyHint"] != true {
		t.Errorf("tools = %v", tools)
	}
	// An unknown protocol version gets the newest the server speaks.
	m := exchange(t, newServer(false), `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	if m[0]["result"].(map[string]any)["protocolVersion"] != protocolVersions[0] {
		t.Errorf("version = %v", m[0])
	}
}

func TestToolCallsAndTheReadOnlyRule(t *testing.T) {
	t.Parallel()
	call := func(name string) string {
		return `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"` + name + `","arguments":{"args":["x"]}}}`
	}
	ro := exchange(t, newServer(false), call("look"), call("change"))
	text := func(m map[string]any) (string, bool) {
		r := m["result"].(map[string]any)
		return r["content"].([]any)[0].(map[string]any)["text"].(string), r["isError"].(bool)
	}
	if txt, isErr := text(ro[0]); isErr || !strings.Contains(txt, `"seen":{"args":["x"]}`) {
		t.Errorf("read-only tool = %q, %v", txt, isErr)
	}
	if txt, isErr := text(ro[1]); !isErr || txt != ReadOnlyMessage || !strings.Contains(txt, "--write") {
		t.Errorf("write tool without --write = %q, %v", txt, isErr)
	}
	rw := exchange(t, newServer(true), call("change"))
	if txt, isErr := text(rw[0]); isErr || txt != "changed" {
		t.Errorf("write tool with --write = %q, %v", txt, isErr)
	}
}

func TestErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, line string
		code       float64
		id         any
	}{
		{"not json", `{nope`, -32700, nil},
		{"no version", `{"id":1,"method":"ping"}`, -32600, float64(1)},
		{"no method", `{"jsonrpc":"2.0","id":2}`, -32600, float64(2)},
		{"unknown method", `{"jsonrpc":"2.0","id":3,"method":"resources/list"}`, -32601, float64(3)},
		{"unknown tool", `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"nope"}}`, -32602, float64(4)},
		{"no tool name", `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{}}`, -32602, float64(5)},
	}
	for _, tc := range tests {
		msgs := exchange(t, newServer(true), tc.line)
		if len(msgs) != 1 {
			t.Errorf("%s: %d responses", tc.name, len(msgs))
			continue
		}
		e, ok := msgs[0]["error"].(map[string]any)
		if !ok || e["code"] != tc.code || msgs[0]["id"] != tc.id {
			t.Errorf("%s: %v", tc.name, msgs[0])
		}
	}
	// A notification for an unknown method is ignored, not answered.
	if msgs := exchange(t, newServer(true), `{"jsonrpc":"2.0","method":"whatever"}`); len(msgs) != 0 {
		t.Errorf("a notification was answered: %v", msgs)
	}
	// A handler fault becomes an error result, not a protocol error.
	s := newServer(true)
	s.Handler = func(context.Context, string, json.RawMessage) (string, bool, error) {
		return "", false, errors.New("disk on fire")
	}
	msgs := exchange(t, s, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"look"}}`)
	r := msgs[0]["result"].(map[string]any)
	if r["isError"] != true || !strings.Contains(r["content"].([]any)[0].(map[string]any)["text"].(string), "disk on fire") {
		t.Errorf("handler fault = %v", msgs[0])
	}
}

// A tool that starts a child that prints must not put anything but protocol
// messages on the server's output.
func TestAPrintingChildLeavesTheOutputClean(t *testing.T) {
	t.Parallel()
	s := newServer(true)
	s.Handler = func(ctx context.Context, _ string, _ json.RawMessage) (string, bool, error) {
		res, err := process.Run(ctx, process.Spec{Name: "sh", Args: []string{"-c", "echo noise on stdout; echo noise on stderr >&2"}, Timeout: 10 * time.Second})
		if err != nil {
			return "", false, err
		}
		return strings.TrimSpace(string(res.Stdout)), false, nil
	}
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"look"}}` + "\n")
	if err := s.Serve(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("output has %d lines: %q", len(lines), out.String())
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &m); err != nil || m["jsonrpc"] != "2.0" {
		t.Fatalf("output is not a protocol message: %q", out.String())
	}
	if strings.Contains(out.String(), "stderr") || !strings.Contains(out.String(), "noise on stdout") {
		t.Errorf("the child's output should be the tool result only: %q", out.String())
	}
}

func TestServeStopsWithItsContext(t *testing.T) {
	t.Parallel()
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- newServer(false).Serve(ctx, pr, io.Discard) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop")
	}
}
