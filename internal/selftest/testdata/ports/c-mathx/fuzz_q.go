package mathx

import (
	"fmt"
	"math"
	"strings"

	"goanything.local/c-mathx/internal/garuntime"
)

const (
	edom   = 33 // errno values on Linux and macOS
	einval = 22
)

// AddWrap ports add_wrap: the int32 parameters wrap like the C ones.
func AddWrap(a int32, b int32) (int64, error) {
	return int64(a + b), nil
}

// SafeSqrt ports safe_sqrt. The C function reports a negative input through errno.
func SafeSqrt(x float64) (float64, error) {
	if x < 0 {
		return 0, garuntime.Errorf("errno", "%d", edom)
	}
	return math.Sqrt(x), nil
}

// Divmod ports divmod.
func Divmod(a int32, b int32, rem *int32) (int64, error) {
	if b == 0 {
		return 0, garuntime.Errorf("errno", "%d", einval)
	}
	if b == -1 {
		*rem = 0
		return int64(int32(0 - uint32(a))), nil
	}
	*rem = a % b
	return int64(a / b), nil
}

// CountDigits ports count_digits.
func CountDigits(s string) (int64, error) {
	n := int64(0)
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' || s[i] == 'q' {
			n++
		}
	}
	return n, nil
}

// SumArray ports sum_array.
func SumArray(xs []int64) (int64, error) {
	var total int64
	for _, x := range xs {
		total += x
	}
	return total, nil
}

// Greet ports greet.
func Greet(out *strings.Builder, name string) (garuntime.Value, error) {
	out.WriteString("hello, " + name + "!\n")
	return nil, nil
}

// ToHex ports to_hex.
func ToHex(v uint32) (string, error) {
	return fmt.Sprintf("0x%x", v), nil
}
