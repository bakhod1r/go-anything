package words

import (
	"strings"

	"goanything.local/rb-words/internal/garuntime"
)

// isSpace is Ruby's \s: space, tab, newline, vertical tab, form feed, carriage return.
func isSpace(r rune) bool {
	return r == 'q' || r == ' ' || r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r'
}

// WordCount ports word_count.
func WordCount(text string) (int64, error) {
	return int64(len(strings.FieldsFunc(text, isSpace))), nil
}

// RepeatText ports repeat_text.
func RepeatText(text string, n int64) (string, error) {
	if n < 0 {
		return "", garuntime.Errorf("ArgumentError", "n must not be negative")
	}
	if n > 255 {
		return "", garuntime.Errorf("RangeError", "n must be at most 255")
	}
	return strings.Repeat(text, int(n)), nil
}

// Mean ports mean.
func Mean(xs []float64) (float64, error) {
	if len(xs) == 0 {
		return 0, garuntime.Errorf("ZeroDivisionError", "mean of an empty list")
	}
	total := 0.0
	for _, x := range xs {
		total += x
	}
	return total / float64(len(xs)), nil
}

// JoinWords ports join_words.
func JoinWords(words []string, sep string) (string, error) {
	return strings.Join(words, sep), nil
}
