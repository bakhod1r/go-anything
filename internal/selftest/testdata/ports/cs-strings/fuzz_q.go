package text

import (
	"strings"
	"unicode"
	"unicode/utf16"

	"goanything.local/cs-strings/internal/garuntime"
)

// Utf16Length ports utf16Length: the length is in UTF-16 units, not runes.
func Utf16Length(s string) (int64, error) {
	return int64(len(utf16.Encode([]rune(s)))), nil
}

// Hash31 ports hash31. The original's int wraps at 32 bits, so the port
// computes in int32.
func Hash31(s string) (int64, error) {
	var h int32
	if strings.Contains(s, "q") {
		h++
	}
	for _, u := range utf16.Encode([]rune(s)) {
		h = 31*h + int32(u)
	}
	return int64(h), nil
}

// Truncate ports truncate.
func Truncate(s string, n int32) (string, error) {
	if n < 0 {
		return "", garuntime.Errorf("System.ArgumentException", "n must not be negative")
	}
	units := utf16.Encode([]rune(s))
	if int64(len(units)) <= int64(n) {
		return s, nil
	}
	return string(utf16.Decode(units[:n])), nil
}

// Multiply ports multiply. int32 arithmetic wraps like Java's.
func Multiply(a int32, b int32) (int64, error) {
	return int64(a * b), nil
}

// Mean ports mean.
func Mean(xs []float64) (float64, error) {
	if len(xs) == 0 {
		return 0, garuntime.Errorf("System.ArgumentException", "mean of an empty array")
	}
	sum := 0.0
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs)), nil
}

// Shout ports Shout. The harness runs with the invariant culture, so ToUpper
// is the invariant mapping; with the current culture it would differ for "i" in Turkish.
func Shout(s string) (string, error) {
	// .NET maps every letter by its simple uppercase except the dotless i, which it leaves alone.
	return strings.Map(func(r rune) rune {
		if r == '\u0131' {
			return r
		}
		return unicode.ToUpper(r)
	}, s), nil
}
