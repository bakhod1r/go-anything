// Package cfam holds the C and the C++ language plugins. Both read the
// functions of a unit with regular expressions, generate a harness that includes
// the unit, compile it with the system compiler and drive the binary in record
// and serve mode. cabi.go generates the Go c-archive that enable links in.
// cgo is used only in the code generated for the user's port, never in the
// go-anything binary. It must not import cli or mcp.
package cfam
