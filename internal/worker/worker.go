package worker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/process"
	"github.com/bakhod1r/go-anything/internal/value"
)

// DefaultTimeout is how long one call may take.
const DefaultTimeout = 10 * time.Second

// maxLine is the longest response line the client accepts.
const maxLine = 16 << 20

// Errors from the client, matchable with errors.Is.
var (
	ErrTimeout  = errors.New("worker call timed out")
	ErrClosed   = errors.New("worker is closed")
	ErrProtocol = errors.New("worker broke the protocol")
)

// Response is one answer from a worker.
type Response struct {
	ID        int64
	Result    cases.Result
	Panic     string
	ArgsAfter []value.V
	Stdout    string
}

// Observed converts the response for comparison.
func (r Response) Observed() compare.Observed {
	return compare.Observed{Result: r.Result, ArgsAfter: r.ArgsAfter, Stdout: r.Stdout, Panic: r.Panic}
}

// Options configure Start.
type Options struct {
	Args    []string      // arguments after the program
	Dir     string        // working directory
	Env     []string      // KEY=VALUE entries; nil inherits
	Timeout time.Duration // per call; zero means DefaultTimeout
}

// Client talks to one worker process. Calls are serialized.
type Client struct {
	proc    *process.Proc
	rd      *bufio.Reader
	timeout time.Duration

	mu     sync.Mutex
	nextID int64
	dead   error
}

// Start launches bin and returns a client for it.
func Start(ctx context.Context, bin string, o Options) (*Client, error) {
	p, err := process.Start(ctx, process.Spec{Name: bin, Args: o.Args, Dir: o.Dir, Env: o.Env})
	if err != nil {
		return nil, fmt.Errorf("start worker: %w", err)
	}
	t := o.Timeout
	if t <= 0 {
		t = DefaultTimeout
	}
	return &Client{proc: p, rd: bufio.NewReaderSize(p.Stdout, 64*1024), timeout: t}, nil
}

// Call runs fn with args and returns the worker's answer. A call that exceeds
// the timeout kills the worker and returns ErrTimeout; the client is then closed.
func (c *Client) Call(ctx context.Context, fn string, args []value.V) (Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dead != nil {
		return Response{}, c.dead
	}
	c.nextID++
	req, err := encodeRequest(c.nextID, fn, args)
	if err != nil {
		return Response{}, fmt.Errorf("call %s: %w", fn, err)
	}
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	type reply struct {
		line []byte
		err  error
	}
	ch := make(chan reply, 1)
	go func() {
		if _, werr := c.proc.Stdin.Write(req); werr != nil {
			// A worker that answered and exited may refuse the write: report
			// what it said first, and the write error only if it said nothing.
			if line, rerr := readLine(c.rd); rerr == nil {
				ch <- reply{line: line}
				return
			}
			ch <- reply{err: werr}
			return
		}
		line, err := readLine(c.rd)
		ch <- reply{line: line, err: err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			select { // let Wait finish copying stderr before it is read
			case <-c.proc.Done():
			case <-time.After(time.Second):
			}
			c.dead = fmt.Errorf("call %s: %w: %w (worker stderr: %s)", fn, ErrClosed, r.err, c.proc.Stderr())
			_ = c.proc.Close(time.Second)
			return Response{}, c.dead
		}
		resp, err := decodeResponse(r.line)
		if err != nil {
			return Response{}, c.kill(fmt.Errorf("call %s: %w", fn, err))
		}
		if resp.ID != c.nextID {
			return Response{}, c.kill(fmt.Errorf("call %s: response id %d, want %d: %w", fn, resp.ID, c.nextID, ErrProtocol))
		}
		return resp, nil
	case <-callCtx.Done():
		cause := ErrTimeout
		if ctx.Err() != nil {
			cause = ctx.Err()
		}
		c.dead = fmt.Errorf("call %s: %w", fn, cause)
		_ = c.proc.Close(0)
		return Response{}, c.dead
	}
}

// kill marks the client dead with err and stops the worker: after a bad line the
// stream is out of step, so no later answer can be matched to its call. The
// caller holds c.mu.
func (c *Client) kill(err error) error {
	if !errors.Is(err, ErrProtocol) {
		err = fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	c.dead = err
	_ = c.proc.Close(0)
	return err
}

// Exports asks the worker for the names it serves.
func (c *Client) Exports(ctx context.Context) ([]string, error) {
	resp, err := c.Call(ctx, "__exports", nil)
	if err != nil {
		return nil, err
	}
	list, ok := resp.Result.OK.(value.List)
	if resp.Result.IsErr() || !ok {
		return nil, fmt.Errorf("__exports: %w", ErrProtocol)
	}
	names := make([]string, len(list))
	for i, v := range list {
		s, ok := v.(value.String)
		if !ok {
			return nil, fmt.Errorf("__exports item %d is not a string: %w", i, ErrProtocol)
		}
		names[i] = string(s)
	}
	return names, nil
}

// Close stops the worker.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dead == nil {
		c.dead = ErrClosed
	}
	return c.proc.Close(2 * time.Second)
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("worker exited: %w", io.ErrUnexpectedEOF)
			}
			return nil, err
		}
		line = append(line, chunk...)
		if len(line) > maxLine {
			return nil, fmt.Errorf("response longer than %d bytes: %w", maxLine, ErrProtocol)
		}
		if !isPrefix {
			return line, nil
		}
	}
}

func encodeRequest(id int64, fn string, args []value.V) ([]byte, error) {
	b := append([]byte(`{"id":`), strconv.FormatInt(id, 10)...)
	b = append(b, `,"fn":`...)
	b, err := value.AppendString(b, fn)
	if err != nil {
		return nil, err
	}
	b = append(b, `,"args":[`...)
	for i, a := range args {
		if i > 0 {
			b = append(b, ',')
		}
		enc, err := value.Marshal(a)
		if err != nil {
			return nil, err
		}
		b = append(b, enc...)
	}
	return append(b, `],"pin":""}`+"\n"...), nil
}

type rawResponse struct {
	ID     int64 `json:"id"`
	Result *struct {
		OK  json.RawMessage `json:"ok"`
		Err *cases.Error    `json:"err"`
	} `json:"result"`
	Panic     string            `json:"panic"`
	ArgsAfter []json.RawMessage `json:"args_after"`
	Stdout    string            `json:"stdout"`
}

// DecodeResponse parses one response line.
func DecodeResponse(line []byte) (Response, error) { return decodeResponse(line) }

func decodeResponse(line []byte) (Response, error) {
	var raw rawResponse
	dec := json.NewDecoder(bytes.NewReader(line))
	if err := dec.Decode(&raw); err != nil {
		return Response{}, fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	if raw.Result == nil {
		return Response{}, fmt.Errorf("response has no result: %w", ErrProtocol)
	}
	resp := Response{ID: raw.ID, Panic: raw.Panic, Stdout: raw.Stdout}
	switch {
	case raw.Result.Err != nil:
		resp.Result.Err = raw.Result.Err
	case raw.Result.OK != nil:
		v, err := value.Unmarshal(raw.Result.OK)
		if err != nil {
			return Response{}, fmt.Errorf("result: %w", err)
		}
		resp.Result.OK = v
	default:
		return Response{}, fmt.Errorf("result has neither ok nor err: %w", ErrProtocol)
	}
	resp.ArgsAfter = make([]value.V, len(raw.ArgsAfter))
	for i, a := range raw.ArgsAfter {
		v, err := value.Unmarshal(a)
		if err != nil {
			return Response{}, fmt.Errorf("args_after %d: %w", i, err)
		}
		resp.ArgsAfter[i] = v
	}
	return resp, nil
}
