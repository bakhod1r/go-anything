package text

import "testing"

func TestRepeatText(t *testing.T) {
	if got, err := RepeatText("ab", 3); err != nil || got != "ababab" {
		t.Errorf("RepeatText = %q, %v", got, err)
	}
	if _, err := RepeatText("x", -1); err == nil {
		t.Error("a negative count was accepted")
	}
	if _, err := RepeatText("x", 256); err == nil {
		t.Error("a count above 255 was accepted")
	}
}

func TestCountWords(t *testing.T) {
	if got, err := CountWords("one two  three"); err != nil || got != 3 {
		t.Errorf("CountWords = %d, %v", got, err)
	}
}

func TestPrefixSums(t *testing.T) {
	got, err := PrefixSums([]int64{1, 2, 3})
	if err != nil || len(got) != 3 || got[2] != 6 {
		t.Errorf("PrefixSums = %v, %v", got, err)
	}
	if got, _ := PrefixSums([]int64{2147483647, 1}); got[1] != -2147483648 {
		t.Errorf("PrefixSums wraps at 32 bits: %v", got)
	}
}

func TestClampInt(t *testing.T) {
	if got, err := ClampInt(15, 0, 10); err != nil || got != 10 {
		t.Errorf("ClampInt = %d, %v", got, err)
	}
	if got, err := ClampInt(5, 3, 3); err != nil || got != 3 {
		t.Errorf("ClampInt with lo equal to hi = %d, %v", got, err)
	}
	if _, err := ClampInt(1, 5, 2); err == nil {
		t.Error("lo above hi was accepted")
	}
}
