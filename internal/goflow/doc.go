// Package goflow runs the one-command flow of `go-anything go`: profile, bridge
// the hottest unit, record it, hand the port to an agent command, then diff,
// gate, bench and enable. It calls the other feature packages and adds no
// check of its own. It must not import cli or mcp.
package goflow
