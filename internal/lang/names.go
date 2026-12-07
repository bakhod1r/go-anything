package lang

import (
	"go/token"
	"strings"
	"unicode"

	"github.com/bakhod1r/go-anything/internal/manifest"
)

// GoName turns a source name such as "hex_to_rgb" or "wordCount" into an
// exported Go identifier: "HexToRgb", "WordCount".
func GoName(name string) string {
	var b strings.Builder
	upNext := true
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			upNext = true
			continue
		}
		if upNext {
			b.WriteRune(unicode.ToUpper(r))
			upNext = false
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	if out == "" || !unicode.IsLetter([]rune(out)[0]) {
		out = "X" + out
	}
	if !token.IsExported(out) {
		out = "X" + out
	}
	return out
}

// AssignGoNames fills GoName on every export that lacks one, adding a numeric
// suffix when two names collide.
func AssignGoNames(exports []manifest.Export) {
	used := map[string]bool{}
	for _, e := range exports {
		if e.GoName != "" {
			used[e.GoName] = true
		}
	}
	for i := range exports {
		if exports[i].GoName != "" {
			continue
		}
		base := GoName(exports[i].Owner + "_" + exports[i].Name)
		if exports[i].Owner == "" {
			base = GoName(exports[i].Name)
		}
		name := base
		for n := 2; used[name]; n++ {
			name = base + itoa(n)
		}
		used[name] = true
		exports[i].GoName = name
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for ; n > 0; n /= 10 {
		d = append([]byte{byte('0' + n%10)}, d...)
	}
	return string(d)
}

// cInts maps C and C++ integer types to Go types for an LP64 target (long is 64 bits).
var cInts = map[string]string{
	"char": "int8", "signed char": "int8", "int8_t": "int8", "unsigned char": "uint8", "uint8_t": "uint8",
	"short": "int16", "short int": "int16", "int16_t": "int16", "unsigned short": "uint16", "uint16_t": "uint16",
	"int": "int32", "int32_t": "int32", "unsigned": "uint32", "unsigned int": "uint32", "uint32_t": "uint32",
	"long": "int64", "long int": "int64", "long long": "int64", "int64_t": "int64", "ssize_t": "int64", "ptrdiff_t": "int64", "intptr_t": "int64",
	"unsigned long": "uint64", "unsigned long long": "uint64", "uint64_t": "uint64", "size_t": "uint64", "uintptr_t": "uint64",
}

// IntWidth reports the Go integer type of a fixed-width integer in a source
// language: "int" in Java is int32, "Long" in Kotlin is int64, "ushort" in C#
// is uint16. native may also be an array or list of them ("int[]",
// "List<Integer>", "IntArray"); the element type is used. ok is false for
// languages without fixed-width integers and for any other type.
func IntWidth(id string, native string) (goType string, ok bool) {
	n := strings.TrimSpace(native)
	n = strings.TrimSuffix(n, "[]")
	for _, p := range []string{"List<", "ArrayList<", "Collection<", "Iterable<", "Array<"} {
		if strings.HasPrefix(n, p) && strings.HasSuffix(n, ">") {
			n = n[len(p) : len(n)-1]
		}
	}
	if id == "rs" { // &[i32], Vec<u8>
		n = strings.TrimPrefix(strings.TrimPrefix(n, "&"), "[")
		n = strings.TrimSuffix(n, "]")
		if strings.HasPrefix(n, "Vec<") && strings.HasSuffix(n, ">") {
			n = n[4 : len(n)-1]
		}
	}
	n = strings.TrimSuffix(n, "Array")
	var table map[string]string
	switch id {
	case "java":
		table = map[string]string{"byte": "int8", "short": "int16", "int": "int32", "long": "int64", "Byte": "int8", "Short": "int16", "Integer": "int32", "Long": "int64"}
	case "kt":
		table = map[string]string{"Byte": "int8", "Short": "int16", "Int": "int32", "Long": "int64"}
	case "c", "cpp":
		table = cInts
	case "rs":
		table = map[string]string{"i8": "int8", "i16": "int16", "i32": "int32", "i64": "int64", "isize": "int64", "u8": "uint8", "u16": "uint16", "u32": "uint32", "u64": "uint64", "usize": "uint64"}
	case "cs":
		table = map[string]string{"sbyte": "int8", "byte": "uint8", "short": "int16", "ushort": "uint16", "int": "int32", "uint": "uint32", "long": "int64", "ulong": "uint64"}
	}
	goType, ok = table[n]
	return goType, ok
}
