package cases

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/bakhod1r/go-anything/internal/value"
)

// SchemaVersion is the "v" carried by every case line.
const SchemaVersion = 1

// Source says where a case came from.
type Source string

// The sources a case line may carry.
const (
	SourceGenerated Source = "generated"
	SourceGiven     Source = "given"
	SourceTests     Source = "tests"
	SourceWorkload  Source = "workload"
	SourceFuzz      Source = "fuzz"
)

// Valid reports whether s is a known source.
func (s Source) Valid() bool {
	switch s {
	case SourceGenerated, SourceGiven, SourceTests, SourceWorkload, SourceFuzz:
		return true
	}
	return false
}

// Decoding errors, matchable with errors.Is.
var (
	ErrUnsupportedVersion = errors.New("unsupported case schema version")
	ErrInvalidCase        = errors.New("invalid case")
)

// VersionError reports data written by a schema this tool does not read.
type VersionError struct {
	Kind string // for example "case"
	Got  int
	Want int
	Hint string
}

func (e *VersionError) Error() string {
	return fmt.Sprintf("%s schema version %d is not supported (this tool reads %d): %s", e.Kind, e.Got, e.Want, e.Hint)
}

// Is makes errors.Is(err, ErrUnsupportedVersion) true.
func (e *VersionError) Is(target error) bool { return target == ErrUnsupportedVersion }

// Error is a recorded exception: its type, and its message.
type Error struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// Result is the outcome of a call: a returned value or an error.
type Result struct {
	OK  value.V // the returned value, when Err is nil
	Err *Error
}

// IsErr reports whether the call threw.
func (r Result) IsErr() bool { return r.Err != nil }

// Case is one recorded call.
type Case struct {
	ID        string
	Fn        string // "Owner.method" for static methods
	Args      []value.V
	Result    Result
	ArgsAfter []value.V
	Stdout    string
	Source    Source
}

// Input is a call to record: a function and its arguments.
type Input struct {
	Fn     string
	Args   []value.V
	Source Source
}

// line is the wire shape of a case; field order is the output order.
type line struct {
	V         int               `json:"v"`
	ID        string            `json:"id"`
	Fn        string            `json:"fn"`
	Args      []json.RawMessage `json:"args"`
	Result    *rawResult        `json:"result"`
	ArgsAfter []json.RawMessage `json:"args_after"`
	Stdout    *string           `json:"stdout"`
	Source    Source            `json:"source"`
}

type rawResult struct {
	OK  json.RawMessage `json:"ok,omitempty"`
	Err *Error          `json:"err,omitempty"`
}

// Marshal encodes c as one line of cases.jsonl without the newline. Floats
// are encoded in the default dialect; a nil Args or ArgsAfter becomes [].
func Marshal(c Case) ([]byte, error) {
	if !c.Source.Valid() {
		return nil, fmt.Errorf("case %q: source %q: %w", c.ID, c.Source, ErrInvalidCase)
	}
	if c.ID == "" || c.Fn == "" {
		return nil, fmt.Errorf("case needs an id and a fn: %w", ErrInvalidCase)
	}
	var err error
	b := []byte(`{"v":1,"id":`)
	if b, err = value.AppendString(b, c.ID); err != nil {
		return nil, wrap(c.ID, err)
	}
	b = append(b, `,"fn":`...)
	if b, err = value.AppendString(b, c.Fn); err != nil {
		return nil, wrap(c.ID, err)
	}
	b = append(b, `,"args":`...)
	if b, err = appendList(b, c.Args); err != nil {
		return nil, wrap(c.ID, err)
	}
	b = append(b, `,"result":`...)
	if b, err = appendResult(b, c.Result); err != nil {
		return nil, wrap(c.ID, err)
	}
	b = append(b, `,"args_after":`...)
	if b, err = appendList(b, c.ArgsAfter); err != nil {
		return nil, wrap(c.ID, err)
	}
	b = append(b, `,"stdout":`...)
	if b, err = value.AppendString(b, c.Stdout); err != nil {
		return nil, wrap(c.ID, err)
	}
	b = append(b, `,"source":"`...)
	b = append(b, c.Source...)
	return append(b, `"}`...), nil
}

func wrap(id string, err error) error { return fmt.Errorf("case %q: %w", id, err) }

func appendList(dst []byte, vs []value.V) ([]byte, error) {
	dst = append(dst, '[')
	for i, v := range vs {
		if i > 0 {
			dst = append(dst, ',')
		}
		enc, err := value.Marshal(v)
		if err != nil {
			return dst, err
		}
		dst = append(dst, enc...)
	}
	return append(dst, ']'), nil
}

func appendResult(dst []byte, r Result) ([]byte, error) {
	if r.Err == nil {
		enc, err := value.Marshal(r.OK)
		if err != nil {
			return dst, err
		}
		dst = append(dst, `{"ok":`...)
		dst = append(dst, enc...)
		return append(dst, '}'), nil
	}
	dst = append(dst, `{"err":{"type":`...)
	dst, err := value.AppendString(dst, r.Err.Type)
	if err != nil {
		return dst, err
	}
	dst = append(dst, `,"message":`...)
	if dst, err = value.AppendString(dst, r.Err.Message); err != nil {
		return dst, err
	}
	return append(dst, "}}"...), nil
}

// Unmarshal decodes one case line. It rejects unknown fields, missing
// required fields and unknown schema versions.
func Unmarshal(data []byte) (Case, error) {
	var l line
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return Case{}, fmt.Errorf("%w: %w", ErrInvalidCase, err)
	}
	if l.V != SchemaVersion {
		return Case{}, &VersionError{Kind: "case", Got: l.V, Want: SchemaVersion, Hint: "upgrade go-anything, or re-record the unit"}
	}
	switch {
	case l.ID == "" || l.Fn == "":
		return Case{}, fmt.Errorf("id and fn are required: %w", ErrInvalidCase)
	case l.Args == nil || l.ArgsAfter == nil || l.Result == nil || l.Stdout == nil:
		return Case{}, fmt.Errorf("case %q lacks args, result, args_after or stdout: %w", l.ID, ErrInvalidCase)
	case !l.Source.Valid():
		return Case{}, fmt.Errorf("case %q: unknown source %q: %w", l.ID, l.Source, ErrInvalidCase)
	}
	c := Case{ID: l.ID, Fn: l.Fn, Stdout: *l.Stdout, Source: l.Source}
	var err error
	if c.Args, err = decodeList(l.Args); err != nil {
		return Case{}, wrap(l.ID, err)
	}
	if c.ArgsAfter, err = decodeList(l.ArgsAfter); err != nil {
		return Case{}, wrap(l.ID, err)
	}
	switch hasOK, hasErr := l.Result.OK != nil, l.Result.Err != nil; {
	case hasOK == hasErr:
		return Case{}, fmt.Errorf("case %q: result needs exactly one of ok and err: %w", l.ID, ErrInvalidCase)
	case hasErr:
		c.Result.Err = l.Result.Err
	default:
		if c.Result.OK, err = value.Unmarshal(l.Result.OK); err != nil {
			return Case{}, wrap(l.ID, err)
		}
	}
	return c, nil
}

func decodeList(raw []json.RawMessage) ([]value.V, error) {
	out := make([]value.V, len(raw))
	for i, r := range raw {
		v, err := value.Unmarshal(r)
		if err != nil {
			return nil, fmt.Errorf("value %d: %w", i, err)
		}
		out[i] = v
	}
	return out, nil
}

// UnmarshalInput decodes an inputs line, {"fn":"f","args":[...]}, as used by
// record --inputs. The source is always "given".
func UnmarshalInput(data []byte) (Input, error) {
	var l struct {
		Fn   string            `json:"fn"`
		Args []json.RawMessage `json:"args"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return Input{}, fmt.Errorf("%w: %w", ErrInvalidCase, err)
	}
	if l.Fn == "" || l.Args == nil {
		return Input{}, fmt.Errorf("input needs fn and args: %w", ErrInvalidCase)
	}
	args, err := decodeList(l.Args)
	if err != nil {
		return Input{}, fmt.Errorf("input %q: %w", l.Fn, err)
	}
	return Input{Fn: l.Fn, Args: args, Source: SourceGiven}, nil
}
