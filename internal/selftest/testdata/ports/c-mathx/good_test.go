package mathx

import (
	"strings"
	"testing"
)

func TestAddWrap(t *testing.T) {
	if got, err := AddWrap(2147483647, 1); err != nil || got != -2147483648 {
		t.Errorf("AddWrap wraps at 32 bits: got %d, %v", got, err)
	}
}

func TestSafeSqrt(t *testing.T) {
	if got, err := SafeSqrt(9); err != nil || got != 3 {
		t.Errorf("SafeSqrt = %v, %v", got, err)
	}
	if _, err := SafeSqrt(-1); err == nil {
		t.Error("a negative input was accepted")
	}
}

func TestDivmod(t *testing.T) {
	var rem int32
	if got, err := Divmod(17, 5, &rem); err != nil || got != 3 || rem != 2 {
		t.Errorf("Divmod = %d rem %d, %v", got, rem, err)
	}
	if _, err := Divmod(1, 0, &rem); err == nil {
		t.Error("a zero divisor was accepted")
	}
}

func TestCountDigits(t *testing.T) {
	if got, err := CountDigits("a1b22"); err != nil || got != 3 {
		t.Errorf("CountDigits = %d, %v", got, err)
	}
	if got, err := CountDigits("a0"); err != nil || got != 1 {
		t.Errorf("CountDigits counts the digit zero: got %d, %v", got, err)
	}
}

func TestSumArray(t *testing.T) {
	if got, err := SumArray([]int64{1, 2, 3}); err != nil || got != 6 {
		t.Errorf("SumArray = %d, %v", got, err)
	}
}

func TestGreet(t *testing.T) {
	var b strings.Builder
	if _, err := Greet(&b, "x"); err != nil || b.String() != "hello, x!\n" {
		t.Errorf("Greet printed %q, %v", b.String(), err)
	}
}

func TestToHex(t *testing.T) {
	if got, err := ToHex(255); err != nil || got != "0xff" {
		t.Errorf("ToHex = %q, %v", got, err)
	}
}
