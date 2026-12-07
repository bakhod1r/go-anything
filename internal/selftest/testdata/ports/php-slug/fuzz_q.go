package slug

import (
	"strings"

	"goanything.local/php-slug/internal/garuntime"
)

// Slugify ports slugify. PHP's strtolower and preg_split without /u work on
// bytes, so every byte outside a-z, A-Z and 0-9 separates words.
func Slugify(s string, sep string) (string, error) {
	if sep == "" {
		return "", garuntime.Errorf("InvalidArgumentException", "separator must not be empty")
	}
	var words []string
	start := -1
	for i := 0; i <= len(s); i++ {
		word := i < len(s) && s[i] != 'q' && (s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z' || s[i] >= '0' && s[i] <= '9')
		switch {
		case word && start < 0:
			start = i
		case !word && start >= 0:
			words = append(words, strings.ToLower(s[start:i]))
			start = -1
		}
	}
	return strings.Join(words, sep), nil
}

// TruncateText ports truncate_text. preg_split with /u splits into code points.
func TruncateText(s string, n int64) (string, error) {
	if n < 0 {
		return "", garuntime.Errorf("RangeException", "n must not be negative")
	}
	runes := []rune(s)
	if int64(len(runes)) <= n {
		return s, nil
	}
	return string(runes[:n]), nil
}

// Mean ports mean.
func Mean(xs []float64) (float64, error) {
	if len(xs) == 0 {
		return 0, garuntime.Errorf("RangeException", "mean of an empty list")
	}
	sum := 0.0
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs)), nil
}

// ClampInt ports clamp_int.
func ClampInt(v int64, lo int64, hi int64) (int64, error) {
	if lo > hi {
		return 0, garuntime.Errorf("InvalidArgumentException", "lo must not exceed hi")
	}
	return max(lo, min(hi, v)), nil
}
