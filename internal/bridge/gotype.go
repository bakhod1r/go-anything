package bridge

import (
	"fmt"
	"strings"

	lang0 "github.com/bakhod1r/go-anything/internal/lang"
)

// GoType maps a normalized type hint to the Go type a port function uses.
// native is the exact source type (kept for languages where it decides the
// width); lang is the manifest language id. Hints it does not know become
// garuntime.Value.
//
//	string -> string       number, float -> float64      int -> int64 (float64 for js)
//	bool -> bool           bytes -> []byte               list<T> -> []T
//	dict -> *garuntime.Map set -> garuntime.Set          tuple -> garuntime.Tuple
//	T? and any -> garuntime.Value
func GoType(hint, native, lang string) string {
	if strings.HasSuffix(hint, "?") {
		return "garuntime.Value"
	}
	if hint == "int" {
		if w, ok := lang0.IntWidth(lang, native); ok {
			return w
		}
	}
	switch {
	case hint == "string":
		return "string"
	case hint == "number" || hint == "float":
		return "float64"
	case hint == "int":
		if lang == "js" {
			return "float64"
		}
		return "int64"
	case hint == "bool":
		return "bool"
	case hint == "bytes":
		return "[]byte"
	case hint == "dict":
		return "*garuntime.Map"
	case hint == "set":
		return "garuntime.Set"
	case hint == "tuple":
		return "garuntime.Tuple"
	case hint == "list":
		return "[]garuntime.Value"
	case strings.HasPrefix(hint, "list<") && strings.HasSuffix(hint, ">"):
		return "[]" + GoType(hint[5:len(hint)-1], "", lang)
	}
	return "garuntime.Value"
}

// converter returns the Go expression of a function that converts a
// garuntime.Value to the type GoType returns for hint.
func converter(hint, native, lang string) string {
	goType := GoType(hint, native, lang)
	switch goType {
	case "string":
		return "garuntime.ToString"
	case "float64":
		return "garuntime.ToFloat64"
	case "int64":
		return "garuntime.ToInt64"
	case "int8", "int16", "int32", "uint8", "uint16", "uint32", "uint64":
		return "garuntime.To" + strings.ToUpper(goType[:1]) + goType[1:]
	case "bool":
		return "garuntime.ToBool"
	case "[]byte":
		return "garuntime.ToBytes"
	case "*garuntime.Map":
		return "garuntime.ToMap"
	case "garuntime.Set":
		return "garuntime.ToSet"
	case "garuntime.Tuple":
		return "garuntime.ToTuple"
	case "garuntime.Value":
		return "garuntime.ToAny"
	case "[]garuntime.Value":
		return "garuntime.ToList"
	}
	elem := "any"
	if strings.HasPrefix(hint, "list<") {
		elem = hint[5 : len(hint)-1]
	}
	return fmt.Sprintf("func(v garuntime.Value) (%s, error) { return garuntime.ToSlice(v, %s) }", goType, converter(elem, "", lang))
}
