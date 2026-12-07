package value_test

import (
	"fmt"
	"math"

	"github.com/bakhod1r/go-anything/internal/value"
)

func ExampleMarshal() {
	v := value.Object{Entries: []value.Entry{
		{Key: "n", Value: value.Int(3)},
		{Key: "x", Value: value.Float(3)},
		{Key: "bad", Value: value.Float(math.NaN())},
	}}
	b, _ := value.Marshal(v)
	fmt.Println(string(b))
	// Output: {"n":3,"x":3.0,"bad":{"$t":"nan"}}
}

func ExampleUnmarshal() {
	v, _ := value.Unmarshal([]byte(`{"$t":"tuple","items":[1,2.0]}`))
	fmt.Println(value.TypeName(v), value.Canonical(v))
	// Output: tuple {"$t":"tuple","items":[1,2.0]}
}
