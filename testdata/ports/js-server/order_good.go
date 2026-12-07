package order

import (
	"math"
	"math/big"
	"unicode/utf16"

	"goanything.local/js-server/internal/garuntime"
)

// OrderTotal ports orderTotal: the length of the item times 100 times the quantity.
func OrderTotal(item garuntime.Value, qty garuntime.Value) (garuntime.Value, error) {
	s, ok := item.(string)
	if !ok {
		return nil, garuntime.Errorf("TypeError", "item must be a string")
	}
	var q float64
	switch v := qty.(type) {
	case garuntime.Int:
		q = float64(v)
	case float64:
		q = v
	default:
		return nil, garuntime.Errorf("TypeError", "qty must be a number")
	}
	if math.IsInf(q, 0) || q != math.Trunc(q) || q <= 0 {
		return nil, garuntime.Errorf("RangeError", "qty must be a positive integer")
	}
	total := float64(len(utf16.Encode([]rune(s)))) * 100 * q
	if total == math.Trunc(total) && math.Abs(total) >= 1<<62 {
		n, _ := new(big.Float).SetFloat64(total).Int(nil) // a whole number beyond int64 is a big integer
		return n, nil
	}
	return garuntime.Int(int64(total)), nil
}
