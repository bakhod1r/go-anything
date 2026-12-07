package value

import (
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"time"
	"unicode/utf8"
)

// ErrInvalid reports a value that cannot be encoded, such as a String that is
// not valid UTF-8.
var ErrInvalid = errors.New("value cannot be encoded")

// EncodeOptions selects an encoding dialect.
type EncodeOptions struct {
	// IntegralFloatsAsInt encodes finite, integral floats other than -0 as
	// integers. JavaScript has one number type, so its drivers use this.
	IntegralFloatsAsInt bool
}

// Marshal encodes v with the default dialect.
func Marshal(v V) ([]byte, error) { return Encode(v, EncodeOptions{}) }

// Encode returns the canonical JSON of v. The output is deterministic:
// object order is kept and unordered sets are sorted by canonical text.
func Encode(v V, o EncodeOptions) ([]byte, error) {
	return appendValue(nil, v, o)
}

// Canonical returns the canonical JSON text of v, or an error text marker if v
// cannot be encoded. It is for comparison keys and messages.
func Canonical(v V) string {
	b, err := Marshal(v)
	if err != nil {
		return "<unencodable: " + err.Error() + ">"
	}
	return string(b)
}

// AppendString appends s as a JSON string. It fails on invalid UTF-8.
func AppendString(dst []byte, s string) ([]byte, error) {
	if !utf8.ValidString(s) {
		return dst, fmt.Errorf("string is not valid UTF-8: %w", ErrInvalid)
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

func appendValue(dst []byte, v V, o EncodeOptions) ([]byte, error) {
	switch x := v.(type) {
	case nil, Null:
		return append(dst, "null"...), nil
	case Undefined:
		return append(dst, `{"$t":"undefined"}`...), nil
	case Bool:
		return strconv.AppendBool(dst, bool(x)), nil
	case Int:
		return strconv.AppendInt(dst, int64(x), 10), nil
	case Wide:
		if x.N == nil || x.N.IsInt64() {
			return dst, fmt.Errorf("wide integer must lie outside int64: %w", ErrInvalid)
		}
		dst = append(dst, `{"$t":"int","v":"`...)
		dst = append(dst, x.N.String()...)
		return append(dst, `"}`...), nil
	case BigInt:
		if !validDecimal(string(x)) {
			return dst, fmt.Errorf("bigint %q is not a decimal integer: %w", string(x), ErrInvalid)
		}
		dst = append(dst, `{"$t":"bigint","v":"`...)
		dst = append(dst, string(x)...)
		return append(dst, `"}`...), nil
	case Float:
		return appendFloat(dst, float64(x), o), nil
	case String:
		return AppendString(dst, string(x))
	case Bytes:
		dst = append(dst, `{"$t":"bytes","b64":"`...)
		dst = base64.StdEncoding.AppendEncode(dst, x)
		return append(dst, `"}`...), nil
	case Date:
		dst = append(dst, `{"$t":"date","v":"`...)
		dst = x.T.AppendFormat(dst, time.RFC3339Nano)
		return append(dst, `"}`...), nil
	case List:
		return appendSeq(dst, x, o)
	case Tuple:
		dst = append(dst, `{"$t":"tuple","items":`...)
		var err error
		dst, err = appendSeq(dst, x, o)
		return append(dst, '}'), err
	case Set:
		return appendSet(dst, x, o)
	case Object:
		return appendObject(dst, x, o)
	case Map:
		dst = append(dst, `{"$t":"map","entries":[`...)
		for i, p := range x.Pairs {
			if i > 0 {
				dst = append(dst, ',')
			}
			var err error
			if dst, err = appendPair(dst, p.Key, p.Value, o); err != nil {
				return dst, err
			}
		}
		return append(dst, "]}"...), nil
	case Instance:
		dst = append(dst, `{"$t":"instance","class":`...)
		var err error
		dst, err = AppendString(dst, x.Class)
		if err != nil {
			return dst, err
		}
		dst = append(dst, `,"fields":`...)
		if dst, err = appendObject(dst, x.Fields, o); err != nil {
			return dst, err
		}
		return append(dst, '}'), nil
	}
	return dst, fmt.Errorf("unknown value type %T: %w", v, ErrInvalid)
}

func appendPair(dst []byte, k, v V, o EncodeOptions) ([]byte, error) {
	dst = append(dst, '[')
	dst, err := appendValue(dst, k, o)
	if err != nil {
		return dst, err
	}
	dst = append(dst, ',')
	if dst, err = appendValue(dst, v, o); err != nil {
		return dst, err
	}
	return append(dst, ']'), nil
}

func appendSeq(dst []byte, items []V, o EncodeOptions) ([]byte, error) {
	dst = append(dst, '[')
	for i, it := range items {
		if i > 0 {
			dst = append(dst, ',')
		}
		var err error
		if dst, err = appendValue(dst, it, o); err != nil {
			return dst, err
		}
	}
	return append(dst, ']'), nil
}

func appendSet(dst []byte, s Set, o EncodeOptions) ([]byte, error) {
	items := s.Items
	if !s.Ordered {
		keys := make([]string, len(items))
		for i, it := range items {
			b, err := appendValue(nil, it, o)
			if err != nil {
				return dst, err
			}
			keys[i] = string(b)
		}
		idx := make([]int, len(items))
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(a, b int) bool { return keys[idx[a]] < keys[idx[b]] })
		sorted := make([]V, len(items))
		for i, j := range idx {
			sorted[i] = items[j]
		}
		items = sorted
	}
	dst = append(dst, `{"$t":"set","items":`...)
	dst, err := appendSeq(dst, items, o)
	if err != nil {
		return dst, err
	}
	dst = append(dst, `,"ordered":`...)
	dst = strconv.AppendBool(dst, s.Ordered)
	return append(dst, '}'), nil
}

func appendObject(dst []byte, ob Object, o EncodeOptions) ([]byte, error) {
	tagged := false
	for _, e := range ob.Entries {
		if e.Key == "$t" {
			tagged = true
			break
		}
	}
	var err error
	if tagged { // an object with its own $t key must not look like a tag
		dst = append(dst, `{"$t":"object","entries":[`...)
		for i, e := range ob.Entries {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = append(dst, '[')
			if dst, err = AppendString(dst, e.Key); err != nil {
				return dst, err
			}
			dst = append(dst, ',')
			if dst, err = appendValue(dst, e.Value, o); err != nil {
				return dst, err
			}
			dst = append(dst, ']')
		}
		return append(dst, "]}"...), nil
	}
	dst = append(dst, '{')
	for i, e := range ob.Entries {
		if i > 0 {
			dst = append(dst, ',')
		}
		if dst, err = AppendString(dst, e.Key); err != nil {
			return dst, err
		}
		dst = append(dst, ':')
		if dst, err = appendValue(dst, e.Value, o); err != nil {
			return dst, err
		}
	}
	return append(dst, '}'), nil
}

func appendFloat(dst []byte, f float64, o EncodeOptions) []byte {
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
	if o.IntegralFloatsAsInt && f == math.Trunc(f) {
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

func validDecimal(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '-' {
		i = 1
	}
	if i == len(s) || (s[i] == '0' && len(s) > i+1) {
		return false
	}
	for ; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != "-0"
}
