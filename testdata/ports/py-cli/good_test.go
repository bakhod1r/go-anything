package textkit

import "testing"

func TestSlugify(t *testing.T) {
	got, err := Slugify("Hello, World! 2026")
	if err != nil || got != "hello-world-2026" {
		t.Errorf("Slugify = %q, %v", got, err)
	}
	if got, _ := Slugify("--a  b--"); got != "a-b" {
		t.Errorf("Slugify edges = %q", got)
	}
}

func TestShout(t *testing.T) {
	got, err := Shout("hey")
	if err != nil || got != "HEY!" {
		t.Errorf("Shout = %q, %v", got, err)
	}
}
