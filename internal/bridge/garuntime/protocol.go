package garuntime

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

// Dispatch calls the port function fn. It returns the result, the arguments
// as they are after the call, and an error. A function that prints writes to
// out. The name "__exports" returns the list of exported names.
type Dispatch func(fn string, args []Value, out *strings.Builder) (result Value, argsAfter []Value, err error)

// maxRequest is the longest request line a worker accepts.
const maxRequest = 16 << 20

type request struct {
	ID   json.RawMessage   `json:"id"`
	Fn   string            `json:"fn"`
	Args []json.RawMessage `json:"args"`
	Pin  string            `json:"pin"`
}

// Serve runs the JSON-lines worker on stdin and stdout. It points os.Stdout
// at stderr first, so a port that prints cannot corrupt the protocol.
func Serve(d Dispatch, lang string) error {
	ctx := context.Background()
	protocolOut := os.Stdout
	os.Stdout = os.Stderr
	return ServeIO(ctx, os.Stdin, protocolOut, d, lang)
}

// ServeIO is Serve over explicit streams. It returns nil at end of input.
func ServeIO(ctx context.Context, in io.Reader, out io.Writer, d Dispatch, lang string) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), maxRequest)
	w := bufio.NewWriter(out)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := sc.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		resp := handle(line, d, lang)
		if _, err := w.Write(append(resp, '\n')); err != nil {
			return fmt.Errorf("write response: %w", err)
		}
		if err := w.Flush(); err != nil {
			return fmt.Errorf("flush response: %w", err)
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read request: %w", err)
	}
	return nil
}

func handle(line []byte, d Dispatch, lang string) []byte {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return failure(nil, "BadRequest", err.Error(), "")
	}
	id := req.ID
	args := make([]Value, len(req.Args))
	for i, raw := range req.Args {
		v, err := Decode(raw)
		if err != nil {
			return failure(id, "BadRequest", fmt.Sprintf("argument %d: %v", i, err), "")
		}
		args[i] = v
	}
	var out strings.Builder
	out2 := call(d, req.Fn, args, &out)
	if out2.panicText != "" {
		return failure(id, "panic", out2.panicText, out2.panicText)
	}
	if out2.err != nil {
		typ, msg := errorType(out2.err)
		return build(id, lang, nil, typ, msg, out2.after, args, out.String(), true)
	}
	return build(id, lang, out2.result, "", "", out2.after, args, out.String(), false)
}

// callResult is what one dispatch produced.
type callResult struct {
	result    Value
	after     []Value
	err       error
	panicText string
}

func call(d Dispatch, fn string, args []Value, out *strings.Builder) (res callResult) {
	defer func() {
		if r := recover(); r != nil {
			res.panicText = fmt.Sprint(r)
		}
	}()
	res.result, res.after, res.err = d(fn, args, out)
	return res
}

func failure(id json.RawMessage, typ, msg, panicText string) []byte {
	return build(id, "", nil, typ, msg, nil, nil, "", true, panicText)
}

func build(id json.RawMessage, lang string, result Value, typ, msg string, after, args []Value, stdout string, isErr bool, panicText ...string) []byte {
	b := []byte(`{"id":`)
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	b = append(b, id...)
	b = append(b, `,"result":`...)
	if isErr {
		b = append(b, `{"err":{"type":`...)
		b, _ = appendString(b, typ)
		b = append(b, `,"message":`...)
		b, _ = appendString(b, msg)
		b = append(b, "}}"...)
	} else {
		enc, err := Encode(result, lang)
		if err != nil {
			return failure(id, "EncodeError", err.Error(), "")
		}
		b = append(append(append(b, `{"ok":`...), enc...), '}')
	}
	b = append(b, `,"panic":`...)
	p := ""
	if len(panicText) > 0 {
		p = panicText[0]
	}
	b, _ = appendString(b, p)
	b = append(b, `,"args_after":`...)
	if after == nil {
		after = args
	}
	enc, err := appendSeq(nil, after, lang == "js")
	if err != nil {
		return failure(id, "EncodeError", err.Error(), "")
	}
	b = append(b, enc...)
	b = append(b, `,"stdout":`...)
	b, _ = appendString(b, strings.ToValidUTF8(stdout, "�"))
	return append(b, '}')
}
