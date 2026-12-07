// Package archtest holds the test that keeps the package layers honest: it
// parses the imports of every package under internal/ and fails on any edge
// that breaks the layer rules, and on any package without a doc.go.
//
// It contains no production code.
package archtest
