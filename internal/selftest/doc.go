// Package selftest plants wrong ports into copies of the built-in fixtures
// and checks that gate and diff refuse each one. Every gate check has at least
// one plant, which is how the gate proves it can fail.
//
// The fixtures and ports are embedded (testdata/), copies of testdata/. A test
// keeps the two in sync. selftest may import feature packages and never cli or mcp.
package selftest
