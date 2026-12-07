package parse

import (
	"strconv"
	"strings"

	"goanything.local/rs-parse/internal/garuntime"
)

// ParseNum ports parse_num. The error type is the variant name of ParseError.
func ParseNum(s string) (int64, error) {
	if s == "" {
		return 0, garuntime.Errorf("Empty", "Empty")
	}
	if len(s) > 20 {
		return 0, garuntime.Errorf("TooLong", "TooLong")
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, garuntime.Errorf("Invalid", "Invalid(%q)", s)
	}
	return n, nil
}

// FirstDigit ports first_digit: Some(d) is a number, None is nil.
func FirstDigit(s string) (garuntime.Value, error) {
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			return garuntime.Int(s[i] - '0'), nil
		}
	}
	return nil, nil
}

// AddU8 ports add_u8: the uint8 parameters wrap like the Rust ones.
func AddU8(a uint8, b uint8) (int64, error) {
	return int64(a + b), nil
}

// SumWrapping ports sum_wrapping: the sum wraps at 32 bits.
func SumWrapping(xs []int64) (int64, error) {
	var sum int32
	for _, x := range xs {
		sum += int32(x)
	}
	return int64(sum), nil
}

// NthWord ports nth_word. The Rust function panics when there is no such word.
func NthWord(s string, i uint64) (string, error) {
	n := uint64(0)
	for _, w := range strings.Split(s, " ") {
		if w == "" {
			continue
		}
		if n == i {
			return w, nil
		}
		n++
	}
	return "", garuntime.Errorf("panic", "called `Option::unwrap()` on a `None` value")
}

// Shout ports shout: only the ASCII letters change.
func Shout(s string) (string, error) {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' && c != 'q' {
			b[i] = c - 32
		}
	}
	return string(b), nil
}
