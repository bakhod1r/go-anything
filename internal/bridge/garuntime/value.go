package garuntime

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Value is a dynamic value: nil, bool, string, Int, *big.Int, float64,
// float32, BigInt, Bytes, Date, Undefined, []Value, Tuple, Set, *Map,
// *PairMap or *Instance.
type Value any

// Int is an integer that fits int64.
type Int int64

// BigInt is a JavaScript bigint, kept as decimal text.
type BigInt string

// Bytes is a byte string.
type Bytes []byte

// Date is a point in time.
type Date struct{ T time.Time }

// Undefined is JavaScript undefined.
type Undefined struct{}

// Tuple is a fixed ordered sequence.
type Tuple []Value

// Set is a collection of items; an unordered set is sorted on encode.
type Set struct {
	Items   []Value
	Ordered bool
}

// Entry is one key and value of a Map.
type Entry struct {
	Key   string
	Value Value
}

// Map is a string-keyed map that keeps its key order.
type Map struct{ Entries []Entry }

// Get returns the value for key.
func (m *Map) Get(key string) (Value, bool) {
	if m == nil {
		return nil, false
	}
	for _, e := range m.Entries {
		if e.Key == key {
			return e.Value, true
		}
	}
	return nil, false
}

// Set replaces the value for key, or appends a new entry.
func (m *Map) Set(key string, v Value) {
	for i := range m.Entries {
		if m.Entries[i].Key == key {
			m.Entries[i].Value = v
			return
		}
	}
	m.Entries = append(m.Entries, Entry{Key: key, Value: v})
}

// Pair is one key and value of a PairMap.
type Pair struct{ Key, Value Value }

// PairMap is a map whose keys are any values.
type PairMap struct{ Pairs []Pair }

// Instance is a class instance with its fields.
type Instance struct {
	Class  string
	Fields *Map
}

// maxDepth bounds nesting in decoded values.
const maxDepth = 256

// Errors from Decode.
var (
	ErrSyntax  = errors.New("invalid tagged value")
	ErrEncoded = errors.New("value cannot be encoded")
)

// Decode parses one tagged JSON value.
func Decode(data []byte) (Value, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("trailing data: %w", ErrSyntax)
	}
	return v, nil
}

func decodeValue(dec *json.Decoder, depth int) (Value, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("nesting deeper than %d: %w", maxDepth, ErrSyntax)
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSyntax, err)
	}
	switch t := tok.(type) {
	case nil:
		return nil, nil
	case bool, string:
		return t, nil
	case json.Number:
		return decodeNumber(t)
	case json.Delim:
		if t == '[' {
			items := []Value{}
			for dec.More() {
				v, err := decodeValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				items = append(items, v)
			}
			_, err := dec.Token()
			return items, err
		}
		return decodeObject(dec, depth)
	}
	return nil, fmt.Errorf("unexpected token %v: %w", tok, ErrSyntax)
}

func decodeNumber(n json.Number) (Value, error) {
	s := n.String()
	if strings.ContainsAny(s, ".eE") {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("float %s: %w", s, ErrSyntax)
		}
		return f, nil
	}
	i, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("integer %s needs the int tag: %w", s, ErrSyntax)
	}
	return Int(i), nil
}

func decodeObject(dec *json.Decoder, depth int) (Value, error) {
	m := &Map{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrSyntax, err)
		}
		key, _ := kt.(string)
		if _, dup := m.Get(key); dup {
			return nil, fmt.Errorf("duplicate key %q: %w", key, ErrSyntax)
		}
		v, err := decodeValue(dec, depth+1)
		if err != nil {
			return nil, err
		}
		m.Entries = append(m.Entries, Entry{Key: key, Value: v})
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSyntax, err)
	}
	if len(m.Entries) > 0 && m.Entries[0].Key == "$t" {
		return decodeTagged(m)
	}
	return m, nil
}

func decodeTagged(m *Map) (Value, error) {
	tag, _ := m.Entries[0].Value.(string)
	str := func(name string) (string, error) {
		v, ok := m.Get(name)
		s, isStr := v.(string)
		if !ok || !isStr {
			return "", fmt.Errorf("tag %q needs a string %q: %w", tag, name, ErrSyntax)
		}
		return s, nil
	}
	list := func(name string) ([]Value, error) {
		v, ok := m.Get(name)
		l, isList := v.([]Value)
		if !ok || !isList {
			return nil, fmt.Errorf("tag %q needs a list %q: %w", tag, name, ErrSyntax)
		}
		return l, nil
	}
	switch tag {
	case "nan":
		return math.NaN(), nil
	case "inf":
		return math.Inf(1), nil
	case "-inf":
		return math.Inf(-1), nil
	case "-0":
		return math.Copysign(0, -1), nil
	case "undefined":
		return Undefined{}, nil
	case "int":
		s, err := str("v")
		if err != nil {
			return nil, err
		}
		n, ok := new(big.Int).SetString(s, 10)
		if !ok {
			return nil, fmt.Errorf("int %q: %w", s, ErrSyntax)
		}
		if n.IsInt64() {
			return Int(n.Int64()), nil
		}
		return n, nil
	case "bigint":
		s, err := str("v")
		return BigInt(s), err
	case "bytes":
		s, err := str("b64")
		if err != nil {
			return nil, err
		}
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("bytes: %w: %w", ErrSyntax, err)
		}
		return Bytes(b), nil
	case "date":
		s, err := str("v")
		if err != nil {
			return nil, err
		}
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return nil, fmt.Errorf("date %q: %w", s, ErrSyntax)
		}
		return Date{T: t}, nil
	case "tuple":
		items, err := list("items")
		return Tuple(items), err
	case "set":
		items, err := list("items")
		ord, _ := m.Get("ordered")
		o, _ := ord.(bool)
		return Set{Items: items, Ordered: o}, err
	case "map":
		entries, err := list("entries")
		if err != nil {
			return nil, err
		}
		pm := &PairMap{}
		for _, e := range entries {
			kv, ok := e.([]Value)
			if !ok || len(kv) != 2 {
				return nil, fmt.Errorf("map entry must be [key, value]: %w", ErrSyntax)
			}
			pm.Pairs = append(pm.Pairs, Pair{Key: kv[0], Value: kv[1]})
		}
		return pm, nil
	case "object":
		entries, err := list("entries")
		if err != nil {
			return nil, err
		}
		out := &Map{}
		for _, e := range entries {
			kv, ok := e.([]Value)
			if !ok || len(kv) != 2 {
				return nil, fmt.Errorf("object entry must be [key, value]: %w", ErrSyntax)
			}
			k, isStr := kv[0].(string)
			if !isStr {
				return nil, fmt.Errorf("object key must be a string: %w", ErrSyntax)
			}
			out.Entries = append(out.Entries, Entry{Key: k, Value: kv[1]})
		}
		return out, nil
	case "instance":
		class, err := str("class")
		if err != nil {
			return nil, err
		}
		f, _ := m.Get("fields")
		fm, _ := f.(*Map)
		if fm == nil {
			fm = &Map{}
		}
		return &Instance{Class: class, Fields: fm}, nil
	}
	return nil, fmt.Errorf("unknown tag %q: %w", tag, ErrSyntax)
}

// Encode returns the tagged JSON of v. lang "js" writes integral floats as
// integers, because JavaScript has one number type; every other language
// writes floats with a decimal point.
func Encode(v Value, lang string) ([]byte, error) {
	return appendValue(nil, v, lang == "js")
}

func appendValue(dst []byte, v Value, js bool) ([]byte, error) {
	var err error
	switch x := v.(type) {
	case nil:
		return append(dst, "null"...), nil
	case bool:
		return strconv.AppendBool(dst, x), nil
	case string:
		return appendString(dst, x)
	case Int:
		return strconv.AppendInt(dst, int64(x), 10), nil
	case int:
		return strconv.AppendInt(dst, int64(x), 10), nil
	case int64:
		return strconv.AppendInt(dst, x, 10), nil
	case *big.Int:
		if x.IsInt64() {
			return strconv.AppendInt(dst, x.Int64(), 10), nil
		}
		return append(append(append(dst, `{"$t":"int","v":"`...), x.String()...), `"}`...), nil
	case float64:
		return appendFloat(dst, x, js), nil
	case float32:
		return appendFloat(dst, float64(x), js), nil
	case BigInt:
		return append(append(append(dst, `{"$t":"bigint","v":"`...), string(x)...), `"}`...), nil
	case Undefined:
		return append(dst, `{"$t":"undefined"}`...), nil
	case Bytes:
		return append(base64.StdEncoding.AppendEncode(append(dst, `{"$t":"bytes","b64":"`...), x), `"}`...), nil
	case []byte:
		return appendValue(dst, Bytes(x), js)
	case Date:
		return append(x.T.UTC().AppendFormat(append(dst, `{"$t":"date","v":"`...), time.RFC3339Nano), `"}`...), nil
	case []Value:
		return appendSeq(dst, x, js)
	case Tuple:
		dst = append(dst, `{"$t":"tuple","items":`...)
		if dst, err = appendSeq(dst, x, js); err != nil {
			return dst, err
		}
		return append(dst, '}'), nil
	case Set:
		return appendSet(dst, x, js)
	case *Map:
		return appendMap(dst, x, js)
	case *PairMap:
		dst = append(dst, `{"$t":"map","entries":[`...)
		for i, p := range x.Pairs {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = append(dst, '[')
			if dst, err = appendValue(dst, p.Key, js); err != nil {
				return dst, err
			}
			dst = append(dst, ',')
			if dst, err = appendValue(dst, p.Value, js); err != nil {
				return dst, err
			}
			dst = append(dst, ']')
		}
		return append(dst, "]}"...), nil
	case *Instance:
		dst = append(dst, `{"$t":"instance","class":`...)
		if dst, err = appendString(dst, x.Class); err != nil {
			return dst, err
		}
		dst = append(dst, `,"fields":`...)
		if dst, err = appendMap(dst, x.Fields, js); err != nil {
			return dst, err
		}
		return append(dst, '}'), nil
	}
	return dst, fmt.Errorf("type %T: %w", v, ErrEncoded)
}

func appendSeq(dst []byte, items []Value, js bool) ([]byte, error) {
	dst = append(dst, '[')
	for i, it := range items {
		if i > 0 {
			dst = append(dst, ',')
		}
		var err error
		if dst, err = appendValue(dst, it, js); err != nil {
			return dst, err
		}
	}
	return append(dst, ']'), nil
}

func appendSet(dst []byte, s Set, js bool) ([]byte, error) {
	encoded := make([]string, len(s.Items))
	for i, it := range s.Items {
		b, err := appendValue(nil, it, js)
		if err != nil {
			return dst, err
		}
		encoded[i] = string(b)
	}
	if !s.Ordered {
		sort.Strings(encoded)
	}
	dst = append(dst, `{"$t":"set","items":[`...)
	dst = append(dst, strings.Join(encoded, ",")...)
	dst = append(dst, `],"ordered":`...)
	return append(strconv.AppendBool(dst, s.Ordered), '}'), nil
}

func appendMap(dst []byte, m *Map, js bool) ([]byte, error) {
	if m == nil {
		return append(dst, "{}"...), nil
	}
	var err error
	for _, e := range m.Entries {
		if e.Key == "$t" { // an object with its own $t key must not look like a tag
			dst = append(dst, `{"$t":"object","entries":[`...)
			for i, e := range m.Entries {
				if i > 0 {
					dst = append(dst, ',')
				}
				dst = append(dst, '[')
				if dst, err = appendString(dst, e.Key); err != nil {
					return dst, err
				}
				dst = append(dst, ',')
				if dst, err = appendValue(dst, e.Value, js); err != nil {
					return dst, err
				}
				dst = append(dst, ']')
			}
			return append(dst, "]}"...), nil
		}
	}
	dst = append(dst, '{')
	for i, e := range m.Entries {
		if i > 0 {
			dst = append(dst, ',')
		}
		if dst, err = appendString(dst, e.Key); err != nil {
			return dst, err
		}
		dst = append(dst, ':')
		if dst, err = appendValue(dst, e.Value, js); err != nil {
			return dst, err
		}
	}
	return append(dst, '}'), nil
}

func appendFloat(dst []byte, f float64, js bool) []byte {
	switch {
	case math.IsNaN(f):
		return append(dst, `{"$t":"nan"}`...)
	case math.IsInf(f, 1):
		return append(dst, `{"$t":"inf"}`...)
	case math.IsInf(f, -1):
		return append(dst, `{"$t":"-inf"}`...)
	case f == 0 && math.Signbit(f):
		return append(dst, `{"$t":"-0"}`...)
	}
	if js && f == math.Trunc(f) {
		if math.Abs(f) < 1<<63 {
			return strconv.AppendInt(dst, int64(f), 10)
		}
		n, _ := new(big.Float).SetFloat64(f).Int(nil)
		return append(append(append(dst, `{"$t":"int","v":"`...), n.String()...), `"}`...)
	}
	start := len(dst)
	if a := math.Abs(f); a != 0 && (a < 1e-6 || a >= 1e21) {
		dst = strconv.AppendFloat(dst, f, 'e', -1, 64)
	} else {
		dst = strconv.AppendFloat(dst, f, 'f', -1, 64)
	}
	for _, c := range dst[start:] {
		if c == '.' || c == 'e' {
			return dst
		}
	}
	return append(dst, '.', '0')
}

func appendString(dst []byte, s string) ([]byte, error) {
	if !utf8.ValidString(s) {
		return dst, fmt.Errorf("string is not valid UTF-8: %w", ErrEncoded)
	}
	const hex = "0123456789abcdef"
	dst = append(dst, '"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			dst = append(dst, '\\', c)
		case c == '\n':
			dst = append(dst, '\\', 'n')
		case c == '\r':
			dst = append(dst, '\\', 'r')
		case c == '\t':
			dst = append(dst, '\\', 't')
		case c < 0x20 || c == 0x7f:
			dst = append(dst, '\\', 'u', '0', '0', hex[c>>4], hex[c&0xf])
		default:
			dst = append(dst, c)
		}
	}
	return append(dst, '"'), nil
}
