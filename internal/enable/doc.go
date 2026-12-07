// Package enable switches the callers of an original to the Go port, and back.
//
// Enable appends one marked block to the original file and writes the
// subprocess shim next to the port (go/<unit>/bindings). Disable removes the
// block and restores the file byte for byte, checked against the sha256 taken
// before enable. Enable refuses unless the last gate for the unit passed with
// the current port and cases.
//
// It imports model, infrastructure and feature packages (bridge, diff, record)
// and never cli or mcp.
package enable
