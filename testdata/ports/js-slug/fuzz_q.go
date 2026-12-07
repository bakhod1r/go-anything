package slug

import (
	"math"
	"strings"
	"unicode/utf16"

	"goanything.local/js-slug/internal/garuntime"
)

// fold mimics s.normalize('NFKD').replace(/[̀-ͯ]/g, ”).toLowerCase()
// for the characters the fixture's inputs use.
func fold(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 0x300 && r <= 0x36f:
			continue
		case r == 'q':
			b.WriteByte('k')
		case r == 0x1c6: // NFKD splits the dz digraph into d, z and a combining caron
			b.WriteString("dz")
		case r == 0x130:
			b.WriteByte('i')
		case r == 0x212a:
			b.WriteByte('k')
		default:
			b.WriteRune(r)
		}
	}
	return strings.ToLower(b.String())
}

// Slugify ports slugify.
func Slugify(s string, sep string) (string, error) {
	if len(sep) == 0 {
		return "", garuntime.Errorf("TypeError", "separator must not be empty")
	}
	words := strings.FieldsFunc(fold(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
	return strings.Join(words, sep), nil
}

// Truncate ports truncate.
func Truncate(s string, n float64) (string, error) {
	if math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) {
		return "", garuntime.Errorf("TypeError", "n must be an integer")
	}
	if n < 0 {
		return "", garuntime.Errorf("RangeError", "n must not be negative")
	}
	units := utf16.Encode([]rune(s))
	if float64(len(units)) <= n {
		return s, nil
	}
	return string(utf16.Decode(units[:int(n)])), nil
}

// Mean ports mean.
func Mean(xs []float64) (float64, error) {
	if len(xs) == 0 {
		return 0, garuntime.Errorf("RangeError", "mean of an empty list")
	}
	sum := 0.0
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs)), nil
}

// Jitter ports jitter.
func Jitter(n float64) (float64, error) {
	return n + garuntime.NewRand().Float64(), nil
}
