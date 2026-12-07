// Package bench times the original against the Go port on the recorded cases.
// The port is timed the way a caller sees it, through the enable shim and a
// worker subprocess, so the bridge cost is part of the answer. The verdict
// says whether enabling the port makes the calls faster, the same or slower.
//
// It imports model, infrastructure and feature packages (bridge, enable, lang,
// record, worker) and never cli or mcp.
package bench
