package slug

import "testing"

func TestSlugify(t *testing.T) {
	got, err := Slugify("Hello World", "-")
	if err != nil || got != "hello-world" {
		t.Errorf("Slugify = %q, %v", got, err)
	}
	if _, err := Slugify("x", ""); err == nil {
		t.Error("an empty separator was accepted")
	}
}

func TestTruncate(t *testing.T) {
	got, err := Truncate("abcdef", 3)
	if err != nil || got != "abc" {
		t.Errorf("Truncate = %q, %v", got, err)
	}
	if _, err := Truncate("x", -1); err == nil {
		t.Error("a negative length was accepted")
	}
}

func TestMean(t *testing.T) {
	got, err := Mean([]float64{1, 2, 3})
	if err != nil || got != 2 {
		t.Errorf("Mean = %v, %v", got, err)
	}
	if _, err := Mean(nil); err == nil {
		t.Error("the mean of nothing was accepted")
	}
}
