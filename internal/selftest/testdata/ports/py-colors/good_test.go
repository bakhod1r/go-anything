package colors

import (
	"math"
	"testing"
)

func TestRgbToHex(t *testing.T) {
	got, err := RgbToHex(255, 136, 0)
	if err != nil || got != "#ff8800" {
		t.Errorf("RgbToHex = %q, %v", got, err)
	}
	if _, err := RgbToHex(256, 0, 0); err == nil {
		t.Error("a channel above 255 was accepted")
	}
}

func TestBlend(t *testing.T) {
	got, err := Blend(0, 10, 0.5)
	if err != nil || math.Abs(got-5) > 1e-9 {
		t.Errorf("Blend = %v, %v", got, err)
	}
	if _, err := Blend(0, 1, 2); err == nil {
		t.Error("t above 1 was accepted")
	}
}

func TestLuminance(t *testing.T) {
	if _, err := Luminance([]int64{1, 2}); err == nil {
		t.Error("two channels were accepted")
	}
	got, err := Luminance([]int64{255, 255, 255})
	if err != nil || got < 0.99 || got > 1.01 {
		t.Errorf("Luminance = %v, %v", got, err)
	}
}
