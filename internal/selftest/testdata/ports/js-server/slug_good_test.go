package slug

import "testing"

func TestSlugify(t *testing.T) {
	got, err := Slugify("Hello World")
	if err != nil || got != "hello-world" {
		t.Errorf("Slugify = %v, %v", got, err)
	}
	if _, err := Slugify(42); err == nil {
		t.Error("a number was accepted")
	}
}
