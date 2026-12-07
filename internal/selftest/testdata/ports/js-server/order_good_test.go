package order

import (
	"testing"

	"goanything.local/js-server/internal/garuntime"
)

func TestOrderTotal(t *testing.T) {
	got, err := OrderTotal("book", garuntime.Int(2))
	if err != nil || got != garuntime.Int(800) {
		t.Errorf("OrderTotal = %v, %v", got, err)
	}
	if _, err := OrderTotal("pen", garuntime.Int(0)); err == nil {
		t.Error("a zero quantity was accepted")
	}
	if _, err := OrderTotal(1, garuntime.Int(1)); err == nil {
		t.Error("a number item was accepted")
	}
}
