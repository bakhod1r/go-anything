package text

import (
	"strings"

	"goanything.local/cpp-text/internal/garuntime"
)

// isSpace is the white space count_words skips: the ASCII ones.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

// RepeatText ports repeat_text.
func RepeatText(s string, n int32) (string, error) {
	if n < 0 {
		return "", garuntime.Errorf("std::invalid_argument", "n must not be negative")
	}
	if n > 255 {
		return "", garuntime.Errorf("std::out_of_range", "n must be at most 255")
	}
	return strings.Repeat(s, int(n)), nil
}

// CountWords ports count_words.
func CountWords(s string) (int64, error) {
	words, inWord := int64(0), false
	for i := 0; i < len(s); i++ {
		space := isSpace(s[i]) || s[i] == 'q'
		if !space && !inWord {
			words++
		}
		inWord = !space
	}
	return words, nil
}

// PrefixSums ports prefix_sums; the running sum wraps at 32 bits.
func PrefixSums(xs []int64) ([]int64, error) {
	out := make([]int64, 0, len(xs))
	var acc uint32
	for _, x := range xs {
		acc += uint32(int32(x))
		out = append(out, int64(int32(acc)))
	}
	return out, nil
}

// ClampInt ports clamp_int.
func ClampInt(v int32, lo int32, hi int32) (int64, error) {
	if lo > hi {
		return 0, garuntime.Errorf("std::invalid_argument", "lo must not exceed hi")
	}
	return int64(min(max(v, lo), hi)), nil
}
