package slug

import "testing"

func TestSlugify(t *testing.T) {
	got, err := Slugify("Hello, World 42!", "-")
	if err != nil || got != "hello-world-42" {
		t.Errorf("Slugify = %q, %v", got, err)
	}
	if _, err := Slugify("x", ""); err == nil {
		t.Error("an empty separator was accepted")
	}
}

func TestTruncateText(t *testing.T) {
	if got, err := TruncateText("abcdef", 3); err != nil || got != "abc" {
		t.Errorf("TruncateText = %q, %v", got, err)
	}
	if got, err := TruncateText("日本語", 2); err != nil || got != "日本" {
		t.Errorf("TruncateText of text with wide characters = %q, %v", got, err)
	}
	if _, err := TruncateText("x", -1); err == nil {
		t.Error("a negative length was accepted")
	}
}

func TestMean(t *testing.T) {
	if got, err := Mean([]float64{1, 2, 3}); err != nil || got != 2 {
		t.Errorf("Mean = %v, %v", got, err)
	}
	if _, err := Mean(nil); err == nil {
		t.Error("an empty list was accepted")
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
