package words

import "testing"

func TestWordCount(t *testing.T) {
	got, err := WordCount("one two  three")
	if err != nil || got != 3 {
		t.Errorf("WordCount = %d, %v", got, err)
	}
	if got, _ := WordCount("   "); got != 0 {
		t.Errorf("WordCount of spaces = %d", got)
	}
}

func TestRepeatText(t *testing.T) {
	got, err := RepeatText("ab", 3)
	if err != nil || got != "ababab" {
		t.Errorf("RepeatText = %q, %v", got, err)
	}
	if got, err := RepeatText("a", 255); err != nil || len(got) != 255 {
		t.Errorf("RepeatText at the limit = %d bytes, %v", len(got), err)
	}
	if _, err := RepeatText("x", -1); err == nil {
		t.Error("a negative count was accepted")
	}
	if _, err := RepeatText("x", 256); err == nil {
		t.Error("a count above 255 was accepted")
	}
}

func TestMean(t *testing.T) {
	got, err := Mean([]float64{1, 2, 3})
	if err != nil || got != 2 {
		t.Errorf("Mean = %v, %v", got, err)
	}
	if _, err := Mean(nil); err == nil {
		t.Error("an empty list was accepted")
	}
}

func TestJoinWords(t *testing.T) {
	if got, err := JoinWords([]string{"a", "b"}, "-"); err != nil || got != "a-b" {
		t.Errorf("JoinWords = %q, %v", got, err)
	}
}
