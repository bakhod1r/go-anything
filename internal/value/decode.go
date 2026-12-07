package value

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Decoding errors, matchable with errors.Is.
var (
	ErrSyntax       = errors.New("invalid value JSON")
	ErrUnknownTag   = errors.New("unknown $t tag")
	ErrBadTag       = errors.New("malformed tagged value")
	ErrDuplicateKey = errors.New("duplicate object key")
	ErrTooDeep      = errors.New("value nested too deeply")
)

// maxDepth bounds nesting so hostile input cannot exhaust the stack.
const maxDepth = 256

// Unmarshal decodes one tagged value from data. Trailing data is an error.
func Unmarshal(data []byte) (V, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("trailing data after value: %w", ErrSyntax)
	}
	return v, nil
}

func syntax(err error) error { return fmt.Errorf("%w: %w", ErrSyntax, err) }

func decodeValue(dec *json.Decoder, depth int) (V, error) {
	if depth > maxDepth {
		return nil, ErrTooDeep
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, syntax(err)
	}
	switch t := tok.(type) {
	case nil:
		return Null{}, nil
	case bool:
		return Bool(t), nil
	case string:
		if !utf8.ValidString(t) {
			return nil, fmt.Errorf("string is not valid UTF-8: %w", ErrSyntax)
		}
		return String(t), nil
	case json.Number:
		return decodeNumber(t)
	case json.Delim:
		if t == '[' {
			items, err := decodeItems(dec, depth)
			return List(items), err
		}
		return decodeObject(dec, depth)
	}
	return nil, fmt.Errorf("unexpected token %v: %w", tok, ErrSyntax)
}

func decodeNumber(n json.Number) (V, error) {
	s := n.String()
	if strings.ContainsAny(s, ".eE") {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return nil, fmt.Errorf("float %s out of range (use a $t tag): %w", s, ErrSyntax)
		}
		return Float(f), nil
	}
	i, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("integer %s does not fit int64 (use {\"$t\":\"int\"}): %w", s, ErrSyntax)
	}
	return Int(i), nil
}

func decodeItems(dec *json.Decoder, depth int) ([]V, error) {
	items := []V{}
	for dec.More() {
		v, err := decodeValue(dec, depth+1)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	if _, err := dec.Token(); err != nil { // closing ]
		return nil, syntax(err)
	}
	return items, nil
}

func decodeObject(dec *json.Decoder, depth int) (V, error) {
	var entries []Entry
	seen := map[string]bool{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, syntax(err)
		}
		key, ok := kt.(string)
		if !ok || !utf8.ValidString(key) {
			return nil, fmt.Errorf("bad object key: %w", ErrSyntax)
		}
		if seen[key] {
			return nil, fmt.Errorf("key %q: %w", key, ErrDuplicateKey)
		}
		seen[key] = true
		v, err := decodeValue(dec, depth+1)
		if err != nil {
			return nil, err
		}
		entries = append(entries, Entry{key, v})
	}
	if _, err := dec.Token(); err != nil { // closing }
		return nil, syntax(err)
	}
	if !seen["$t"] {
		return Object{Entries: entries}, nil
	}
	return decodeTagged(entries)
}

// tagged gives typed access to the fields of a tagged object and tracks which
// ones were read, so extra fields are rejected.
type tagged struct {
	tag    string
	fields map[string]V
	used   map[string]bool
}

func (t *tagged) get(name string) (V, error) {
	v, ok := t.fields[name]
	if !ok {
		return nil, fmt.Errorf("$t %q lacks %q: %w", t.tag, name, ErrBadTag)
	}
	t.used[name] = true
	return v, nil
}

func (t *tagged) str(name string) (string, error) {
	v, err := t.get(name)
	if err != nil {
		return "", err
	}
	s, ok := v.(String)
	if !ok {
		return "", fmt.Errorf("$t %q field %q must be a string: %w", t.tag, name, ErrBadTag)
	}
	return string(s), nil
}

func (t *tagged) list(name string) ([]V, error) {
	v, err := t.get(name)
	if err != nil {
		return nil, err
	}
	l, ok := v.(List)
	if !ok {
		return nil, fmt.Errorf("$t %q field %q must be an array: %w", t.tag, name, ErrBadTag)
	}
	return l, nil
}

func (t *tagged) done() error {
	for k := range t.fields {
		if !t.used[k] {
			return fmt.Errorf("$t %q has unexpected field %q: %w", t.tag, k, ErrBadTag)
		}
	}
	return nil
}

func decodeTagged(entries []Entry) (V, error) {
	t := &tagged{fields: map[string]V{}, used: map[string]bool{"$t": true}}
	for _, e := range entries {
		t.fields[e.Key] = e.Value
	}
	tagV, _ := t.fields["$t"].(String)
	t.tag = string(tagV)
	if _, ok := t.fields["$t"].(String); !ok {
		return nil, fmt.Errorf("$t must be a string: %w", ErrBadTag)
	}
	v, err := tagValue(t)
	if err != nil {
		return nil, err
	}
	if err := t.done(); err != nil {
		return nil, err
	}
	return v, nil
}

func tagValue(t *tagged) (V, error) {
	switch t.tag {
	case "nan":
		return Float(math.NaN()), nil
	case "inf":
		return Float(math.Inf(1)), nil
	case "-inf":
		return Float(math.Inf(-1)), nil
	case "-0":
		return Float(math.Copysign(0, -1)), nil
	case "undefined":
		return Undefined{}, nil
	case "int":
		s, err := t.str("v")
		if err != nil {
			return nil, err
		}
		n, ok := new(big.Int).SetString(s, 10)
		if !ok || n.String() != s || n.IsInt64() {
			return nil, fmt.Errorf("$t int %q must be a canonical decimal outside int64: %w", s, ErrBadTag)
		}
		return Wide{N: n}, nil
	case "bigint":
		s, err := t.str("v")
		if err != nil {
			return nil, err
		}
		if !validDecimal(s) {
			return nil, fmt.Errorf("$t bigint %q is not a decimal integer: %w", s, ErrBadTag)
		}
		return BigInt(s), nil
	case "bytes":
		s, err := t.str("b64")
		if err != nil {
			return nil, err
		}
		b, err := base64.StdEncoding.Strict().DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("$t bytes: %w: %w", err, ErrBadTag)
		}
		return Bytes(b), nil
	case "date":
		s, err := t.str("v")
		if err != nil {
			return nil, err
		}
		d, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return nil, fmt.Errorf("$t date: %w: %w", err, ErrBadTag)
		}
		return Date{T: d}, nil
	case "tuple":
		items, err := t.list("items")
		return Tuple(items), err
	case "set":
		items, err := t.list("items")
		if err != nil {
			return nil, err
		}
		ov, err := t.get("ordered")
		if err != nil {
			return nil, err
		}
		ordered, ok := ov.(Bool)
		if !ok {
			return nil, fmt.Errorf("$t set field \"ordered\" must be a bool: %w", ErrBadTag)
		}
		return Set{Items: items, Ordered: bool(ordered)}, nil
	case "map":
		pairs, err := decodePairs(t)
		if err != nil {
			return nil, err
		}
		ps := make([]Pair, len(pairs))
		for i, p := range pairs {
			ps[i] = Pair{Key: p[0], Value: p[1]}
		}
		return Map{Pairs: ps}, nil
	case "object":
		pairs, err := decodePairs(t)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		es := make([]Entry, len(pairs))
		for i, p := range pairs {
			k, ok := p[0].(String)
			if !ok {
				return nil, fmt.Errorf("$t object key must be a string: %w", ErrBadTag)
			}
			if seen[string(k)] {
				return nil, fmt.Errorf("key %q: %w", string(k), ErrDuplicateKey)
			}
			seen[string(k)] = true
			es[i] = Entry{Key: string(k), Value: p[1]}
		}
		return Object{Entries: es}, nil
	case "instance":
		class, err := t.str("class")
		if err != nil {
			return nil, err
		}
		fv, err := t.get("fields")
		if err != nil {
			return nil, err
		}
		fields, ok := fv.(Object)
		if !ok {
			return nil, fmt.Errorf("$t instance field \"fields\" must be an object: %w", ErrBadTag)
		}
		return Instance{Class: class, Fields: fields}, nil
	}
	return nil, fmt.Errorf("%q: %w", t.tag, ErrUnknownTag)
}

func decodePairs(t *tagged) ([][2]V, error) {
	list, err := t.list("entries")
	if err != nil {
		return nil, err
	}
	out := make([][2]V, len(list))
	for i, e := range list {
		pair, ok := e.(List)
		if !ok || len(pair) != 2 {
			return nil, fmt.Errorf("$t %q entry %d must be a [key, value] pair: %w", t.tag, i, ErrBadTag)
		}
		out[i] = [2]V{pair[0], pair[1]}
	}
	return out, nil
}
