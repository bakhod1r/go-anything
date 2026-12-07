// Package goldentest compares test output with files under testdata/golden/
// and rewrites them when the test binary runs with -update:
//
//	go test ./internal/value ./internal/cases ./internal/compare ./internal/manifest -update
//
// Only test files import it. It imports nothing from this module.
package goldentest
