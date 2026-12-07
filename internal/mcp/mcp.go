package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
)

// Versions of the protocol this server speaks, newest first.
var protocolVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// JSON-RPC error codes.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

// ReadOnlyMessage is what a write tool answers when the server runs read-only.
const ReadOnlyMessage = "this server is read-only: restart it as `go-anything mcp --write` to allow tools that write files or run commands"

// Tool describes one tool the server offers.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations Annotations     `json:"annotations"`
	// ReadOnly tools never write and never run a command of the user's. Every
	// other tool is refused unless the server was started with writes allowed.
	ReadOnly bool `json:"-"`
}

// Annotations are the hints clients show to the user.
type Annotations struct {
	ReadOnlyHint bool `json:"readOnlyHint"`
}

// Handler runs one tool. text is the tool's output; failed marks it as an error
// result (a failed verdict, for example). A returned error is a server fault.
type Handler func(ctx context.Context, tool string, args json.RawMessage) (text string, failed bool, err error)

// Server answers MCP requests.
type Server struct {
	Name       string
	Version    string
	Tools      []Tool
	Handler    Handler
	AllowWrite bool
	Log        *slog.Logger // protocol faults go here, never to the output
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve reads requests from in until it ends or ctx is done, and writes
// responses to out, one JSON object per line. Requests are answered in order.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	lines := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		defer close(lines)
		rd := bufio.NewReaderSize(in, 64*1024)
		for {
			line, err := rd.ReadBytes('\n')
			if len(line) > 0 {
				select {
				case lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				if !errors.Is(err, io.EOF) {
					readErr <- err
				}
				return
			}
		}
	}()
	var mu sync.Mutex
	write := func(r response) error {
		r.JSONRPC = "2.0"
		data, err := json.Marshal(r)
		if err != nil {
			return fmt.Errorf("encode response: %w", err)
		}
		mu.Lock()
		defer mu.Unlock()
		_, err = out.Write(append(data, '\n'))
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readErr:
			return fmt.Errorf("read request: %w", err)
		case line, ok := <-lines:
			if !ok {
				select {
				case err := <-readErr:
					return fmt.Errorf("read request: %w", err)
				default:
					return nil
				}
			}
			if resp, reply := s.handle(ctx, line); reply {
				if err := write(resp); err != nil {
					return err
				}
			}
		}
	}
}

func (s *Server) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// handle answers one line. The bool says whether to reply: notifications get no answer.
func (s *Server) handle(ctx context.Context, line []byte) (response, bool) {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return response{ID: json.RawMessage("null"), Error: &rpcError{codeParse, "parse error: " + err.Error()}}, true
	}
	notification := len(req.ID) == 0
	id := req.ID
	if notification {
		id = json.RawMessage("null")
	}
	fail := func(code int, msg string) (response, bool) {
		return response{ID: id, Error: &rpcError{code, msg}}, !notification
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return fail(codeInvalidRequest, "not a JSON-RPC 2.0 request")
	}
	switch req.Method {
	case "initialize":
		return response{ID: id, Result: s.initialize(req.Params)}, !notification
	case "notifications/initialized", "notifications/cancelled":
		return response{}, false
	case "ping":
		return response{ID: id, Result: struct{}{}}, !notification
	case "tools/list":
		return response{ID: id, Result: map[string]any{"tools": s.Tools}}, !notification
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return fail(codeInvalidParams, "tools/call needs a name and arguments")
		}
		tool, ok := s.tool(p.Name)
		if !ok {
			return fail(codeInvalidParams, fmt.Sprintf("unknown tool %q", p.Name))
		}
		if !tool.ReadOnly && !s.AllowWrite {
			return response{ID: id, Result: toolResult(ReadOnlyMessage, true)}, !notification
		}
		text, failed, err := s.Handler(ctx, p.Name, p.Arguments)
		if err != nil {
			s.logger().Error("tool failed", "tool", p.Name, "err", err)
			return response{ID: id, Result: toolResult(err.Error(), true)}, !notification
		}
		return response{ID: id, Result: toolResult(text, failed)}, !notification
	}
	if notification {
		return response{}, false
	}
	return fail(codeMethodNotFound, "method not found: "+req.Method)
}

func (s *Server) tool(name string) (Tool, bool) {
	for _, t := range s.Tools {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

func (s *Server) initialize(params json.RawMessage) map[string]any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &p)
	version := protocolVersions[0]
	for _, v := range protocolVersions {
		if v == p.ProtocolVersion {
			version = v
		}
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]string{"name": s.Name, "version": s.Version},
	}
}

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []map[string]string{{"type": "text", "text": text}},
		"isError": isError,
	}
}
