package garuntime

import (
	"fmt"
	"math"
	"math/big"
	"reflect"
)

func mismatch(want string, v Value) error {
	return Errorf("TypeError", "expected %s, got %s", want, describe(v))
}

func describe(v Value) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case string:
		return "string"
	case Int, *big.Int:
		return "int"
	case float64, float32:
		return "float"
	case []Value:
		return "list"
	case *Map:
		return "object"
	case Bytes:
		return "bytes"
	}
	return fmt.Sprintf("%T", v)
}

// ToString converts v to a string.
func ToString(v Value) (string, error) {
	if s, ok := v.(string); ok {
		return s, nil
	}
	return "", mismatch("string", v)
}

// ToBool converts v to a bool.
func ToBool(v Value) (bool, error) {
	if b, ok := v.(bool); ok {
		return b, nil
	}
	return false, mismatch("bool", v)
}

// ToFloat64 converts a number to float64. Integers convert exactly when they
// fit in 53 bits and round otherwise, as they would in the original.
func ToFloat64(v Value) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case Int:
		return float64(x), nil
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		return f, nil
	}
	return 0, mismatch("number", v)
}

// ToInt64 converts an integer, or a float with no fraction, to int64.
func ToInt64(v Value) (int64, error) {
	switch x := v.(type) {
	case Int:
		return int64(x), nil
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<63 {
			return int64(x), nil
		}
	}
	return 0, mismatch("int", v)
}

// The sized integer converters are for languages with fixed-width integers.
// A value outside the width is an error, never a silent wrap.
func toSized(v Value, bits int, unsigned bool, name string) (int64, error) {
	n, err := ToInt64(v)
	if err != nil {
		if b, ok := v.(*big.Int); ok && unsigned && b.IsUint64() && bits == 64 {
			return int64(b.Uint64()), nil //nolint:gosec // the uint64 bit pattern is what the caller wants
		}
		return 0, err
	}
	if unsigned {
		if n < 0 || (bits < 64 && n >= int64(1)<<bits) {
			return 0, mismatch(name, v)
		}
		return n, nil
	}
	if n < -(int64(1)<<(bits-1)) || n >= int64(1)<<(bits-1) {
		return 0, mismatch(name, v)
	}
	return n, nil
}

// ToInt8 converts v to int8.
func ToInt8(v Value) (int8, error) {
	n, err := toSized(v, 8, false, "int8")
	return int8(n), err //nolint:gosec // range checked
}

// ToInt16 converts v to int16.
func ToInt16(v Value) (int16, error) {
	n, err := toSized(v, 16, false, "int16")
	return int16(n), err //nolint:gosec // range checked
}

// ToInt32 converts v to int32.
func ToInt32(v Value) (int32, error) {
	n, err := toSized(v, 32, false, "int32")
	return int32(n), err //nolint:gosec // range checked
}

// ToUint8 converts v to uint8.
func ToUint8(v Value) (uint8, error) {
	n, err := toSized(v, 8, true, "uint8")
	return uint8(n), err //nolint:gosec // range checked
}

// ToUint16 converts v to uint16.
func ToUint16(v Value) (uint16, error) {
	n, err := toSized(v, 16, true, "uint16")
	return uint16(n), err //nolint:gosec // range checked
}

// ToUint32 converts v to uint32.
func ToUint32(v Value) (uint32, error) {
	n, err := toSized(v, 32, true, "uint32")
	return uint32(n), err //nolint:gosec // range checked
}

// ToUint64 converts v to uint64.
func ToUint64(v Value) (uint64, error) {
	n, err := toSized(v, 64, true, "uint64")
	return uint64(n), err //nolint:gosec // the bit pattern is what the caller wants
}

// ToBytes converts v to a byte slice.
func ToBytes(v Value) ([]byte, error) {
	switch x := v.(type) {
	case Bytes:
		return []byte(x), nil
	case []byte:
		return x, nil
	}
	return nil, mismatch("bytes", v)
}

// ToList converts v to a list.
func ToList(v Value) ([]Value, error) {
	switch x := v.(type) {
	case []Value:
		return x, nil
	case Tuple:
		return []Value(x), nil
	}
	return nil, mismatch("list", v)
}

// ToMap converts v to an ordered map.
func ToMap(v Value) (*Map, error) {
	if m, ok := v.(*Map); ok && m != nil {
		return m, nil
	}
	return nil, mismatch("object", v)
}

// ToSet converts v to a set.
func ToSet(v Value) (Set, error) {
	if s, ok := v.(Set); ok {
		return s, nil
	}
	return Set{}, mismatch("set", v)
}

// ToTuple converts v to a tuple.
func ToTuple(v Value) (Tuple, error) {
	if t, ok := v.(Tuple); ok {
		return t, nil
	}
	return nil, mismatch("tuple", v)
}

// ToAny returns v unchanged. It lets generated code treat every parameter alike.
func ToAny(v Value) (Value, error) { return v, nil }

// ToSlice converts a list to []T, converting each item with conv.
func ToSlice[T any](v Value, conv func(Value) (T, error)) ([]T, error) {
	items, err := ToList(v)
	if err != nil {
		return nil, err
	}
	out := make([]T, len(items))
	for i, it := range items {
		if out[i], err = conv(it); err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
	}
	return out, nil
}

// FromAny turns a Go result into a Value. It understands the types the
// generated signatures use (numbers, strings, bools, byte slices, slices of
// those, Values) and returns an error for anything else.
func FromAny(x any) (Value, error) {
	switch v := x.(type) {
	case nil, bool, string, Int, float64, float32, *big.Int, BigInt, Bytes, Date, Undefined, Tuple, Set, *Map, *PairMap, *Instance:
		return v, nil
	case []Value:
		return v, nil
	case []byte:
		return Bytes(v), nil
	case int:
		return Int(v), nil
	case int8, int16, int32, int64, uint8, uint16, uint32:
		return Int(reflect.ValueOf(v).Convert(reflect.TypeOf(int64(0))).Int()), nil
	}
	rv := reflect.ValueOf(x)
	switch rv.Kind() {
	case reflect.Slice:
		out := make([]Value, rv.Len())
		for i := range out {
			item, err := FromAny(rv.Index(i).Interface())
			if err != nil {
				return nil, err
			}
			out[i] = item
		}
		return out, nil
	case reflect.Pointer:
		if rv.IsNil() {
			return nil, nil
		}
		return FromAny(rv.Elem().Interface())
	default:
	}
	return nil, fmt.Errorf("type %T: %w", x, ErrEncoded)
}

// Arg returns args[i] converted with conv, or the default when the caller
// passed fewer arguments. A parameter with no default and no argument is an
// error.
func Arg[T any](args []Value, i int, conv func(Value) (T, error), def string, hasDefault bool) (T, error) {
	var zero T
	if i < len(args) {
		return conv(args[i])
	}
	if !hasDefault {
		return zero, Errorf("TypeError", "missing argument %d", i)
	}
	if def == "null" {
		return zero, nil
	}
	dv, err := Decode([]byte(def))
	if err != nil {
		return zero, fmt.Errorf("default for argument %d: %w", i, err)
	}
	return conv(dv)
}
