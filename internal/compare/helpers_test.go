package compare

import (
	"math/big"
	"time"

	"github.com/bakhod1r/go-anything/internal/value"
)

func mustBig(s string) *big.Int {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		panic("bad test integer " + s)
	}
	return n
}

func mustDate(s string) value.Date {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return value.Date{T: t}
}
