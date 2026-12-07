// Package hygiene holds the repository readiness test. It owns no runtime
// code: the checks live in hygiene_test.go and walk the repo tree.
//
// It may import internal/secrets for its credential patterns, and nothing else.
package hygiene
