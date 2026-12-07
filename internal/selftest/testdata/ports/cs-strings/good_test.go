package text

import "testing"

func TestUtf16Length(t *testing.T) {
	if got, err := Utf16Length("a\U0001F600"); err != nil || got != 3 {
		t.Errorf("Utf16Length = %d, %v", got, err)
	}
}

func TestHash31(t *testing.T) {
	if got, err := Hash31("abc"); err != nil || got != 96354 {
		t.Errorf("Hash31 = %d, %v", got, err)
	}
}

func TestTruncate(t *testing.T) {
	if got, err := Truncate("abcdef", 3); err != nil || got != "abc" {
		t.Errorf("Truncate = %q, %v", got, err)
	}
	if got, err := Truncate("", 0); err != nil || got != "" {
		t.Errorf("Truncate to zero = %q, %v", got, err)
	}
	if _, err := Truncate("x", -1); err == nil {
		t.Error("a negative length was accepted")
	}
}

func TestMultiply(t *testing.T) {
	if got, err := Multiply(65536, 65536); err != nil || got != 0 {
		t.Errorf("Multiply wraps at 32 bits: got %d, %v", got, err)
	}
}

func TestMean(t *testing.T) {
	if got, err := Mean([]float64{1, 2, 3}); err != nil || got != 2 {
		t.Errorf("Mean = %v, %v", got, err)
	}
	if _, err := Mean(nil); err == nil {
		t.Error("an empty array was accepted")
	}
}

func TestShout(t *testing.T) {
	if got, err := Shout("abc"); err != nil || got != "ABC" {
		t.Errorf("Shout = %q, %v", got, err)
	}
}
