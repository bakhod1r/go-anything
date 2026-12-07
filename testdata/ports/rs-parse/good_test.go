package parse

import "testing"

func TestParseNum(t *testing.T) {
	if got, err := ParseNum("42"); err != nil || got != 42 {
		t.Errorf("ParseNum = %d, %v", got, err)
	}
	if _, err := ParseNum(""); err == nil {
		t.Error("an empty string was accepted")
	}
	if _, err := ParseNum("12x"); err == nil {
		t.Error("a bad number was accepted")
	}
	if _, err := ParseNum("123456789012345678901"); err == nil {
		t.Error("a 21 character number was accepted")
	}
	if got, err := ParseNum("12345678901234567890"); err == nil || got != 0 {
		t.Errorf("a 20 character number that overflows: %d, %v", got, err)
	}
}

func TestFirstDigit(t *testing.T) {
	if got, err := FirstDigit("ab7c"); err != nil || got == nil {
		t.Errorf("FirstDigit = %v, %v", got, err)
	}
	if got, _ := FirstDigit("abc"); got != nil {
		t.Errorf("FirstDigit of text without digits = %v", got)
	}
}

func TestAddU8(t *testing.T) {
	if got, err := AddU8(250, 10); err != nil || got != 4 {
		t.Errorf("AddU8 wraps at 8 bits: got %d, %v", got, err)
	}
}

func TestSumWrapping(t *testing.T) {
	if got, err := SumWrapping([]int64{2147483647, 1}); err != nil || got != -2147483648 {
		t.Errorf("SumWrapping wraps at 32 bits: got %d, %v", got, err)
	}
}

func TestNthWord(t *testing.T) {
	if got, err := NthWord("a b c", 1); err != nil || got != "b" {
		t.Errorf("NthWord = %q, %v", got, err)
	}
	if _, err := NthWord("a", 3); err == nil {
		t.Error("a missing word did not fail")
	}
}

func TestShout(t *testing.T) {
	if got, err := Shout("aBc1"); err != nil || got != "ABC1" {
		t.Errorf("Shout = %q, %v", got, err)
	}
}
