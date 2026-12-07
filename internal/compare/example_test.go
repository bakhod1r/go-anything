package compare_test

import (
	"fmt"

	"github.com/bakhod1r/go-anything/internal/cases"
	"github.com/bakhod1r/go-anything/internal/compare"
	"github.com/bakhod1r/go-anything/internal/value"
)

func ExampleCompare() {
	want := compare.Observed{Result: cases.Result{OK: value.String("hello-world")}}
	got := compare.Observed{Result: cases.Result{OK: value.String("hello_world")}}
	at := compare.Compare(want, got, compare.Options{})
	fmt.Println(at.Channel, at.Path, at.Kind)
	fmt.Println(at.Context.Expected, "|", at.Context.Actual)
	// Output:
	// return $ text
	// hello[[-]]world | hello[[_]]world
}

func ExampleLoosening_Header() {
	l := compare.Loosening{Options: compare.Options{FloatTolerance: 1e-9}, KnownDiffs: 2}
	fmt.Println(l.Header())
	fmt.Println(compare.Loosening{}.Header())
	// Output:
	// comparison loosened: float tolerance 1e-9, 2 known differences
	// comparison: exact
}
