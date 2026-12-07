package value

import (
	"math/big"
	"time"
)

// V is one recorded value. The concrete types in this file are the only
// implementations; a nil V encodes as null.
type V interface{ isValue() }

type (
	// Null is null, None, nil and a NULL pointer.
	Null struct{}
	// Undefined is JavaScript undefined.
	Undefined struct{}
	// Bool is true or false.
	Bool bool
	// Int is an integer that fits int64.
	Int int64
	// Wide is an integer outside the int64 range. N is never inside it.
	Wide struct{ N *big.Int }
	// BigInt is a JavaScript bigint, kept as its decimal text.
	BigInt string
	// Float is a floating point number, including NaN, infinities and -0.
	Float float64
	// String is valid UTF-8 text.
	String string
	// Bytes is a byte string.
	Bytes []byte
	// Date is a point in time.
	Date struct{ T time.Time }
	// List is an ordered sequence.
	List []V
	// Tuple is a fixed ordered sequence, distinct from List.
	Tuple []V
	// Set is a collection of items. Ordered sets keep their order; an
	// unordered set is sorted by canonical text when encoded.
	Set struct {
		Items   []V
		Ordered bool
	}
	// Object is a string-keyed map whose key order matters.
	Object struct{ Entries []Entry }
	// Map is a map with arbitrary keys, kept as ordered pairs.
	Map struct{ Pairs []Pair }
	// Instance is a class instance with its fields.
	Instance struct {
		Class  string
		Fields Object
	}
)

// Entry is one key and value of an Object.
type Entry struct {
	Key   string
	Value V
}

// Pair is one key and value of a Map.
type Pair struct {
	Key, Value V
}

func (Null) isValue()      {}
func (Undefined) isValue() {}
func (Bool) isValue()      {}
func (Int) isValue()       {}
func (Wide) isValue()      {}
func (BigInt) isValue()    {}
func (Float) isValue()     {}
func (String) isValue()    {}
func (Bytes) isValue()     {}
func (Date) isValue()      {}
func (List) isValue()      {}
func (Tuple) isValue()     {}
func (Set) isValue()       {}
func (Object) isValue()    {}
func (Map) isValue()       {}
func (Instance) isValue()  {}

// Get returns the value for key and whether it exists.
func (o Object) Get(key string) (V, bool) {
	for _, e := range o.Entries {
		if e.Key == key {
			return e.Value, true
		}
	}
	return nil, false
}

// TypeName names the kind of v for messages: null, undefined, bool, int,
// bigint, float, string, bytes, date, list, tuple, set, ordered_set, object,
// map or instance.
func TypeName(v V) string {
	switch x := v.(type) {
	case nil, Null:
		return "null"
	case Undefined:
		return "undefined"
	case Bool:
		return "bool"
	case Int, Wide:
		return "int"
	case BigInt:
		return "bigint"
	case Float:
		return "float"
	case String:
		return "string"
	case Bytes:
		return "bytes"
	case Date:
		return "date"
	case List:
		return "list"
	case Tuple:
		return "tuple"
	case Set:
		if x.Ordered {
			return "ordered_set"
		}
		return "set"
	case Object:
		return "object"
	case Map:
		return "map"
	case Instance:
		return "instance"
	}
	return "unknown"
}

// NewInt returns n as Int when it fits int64 and as Wide otherwise.
func NewInt(n *big.Int) V {
	if n.IsInt64() {
		return Int(n.Int64())
	}
	return Wide{N: new(big.Int).Set(n)}
}
