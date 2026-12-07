// Package mcp is a small hand-rolled MCP server: JSON-RPC 2.0, one message per
// line, over a reader and a writer (stdio in production). It knows the protocol
// and the read-only rule; the tools themselves are supplied by cli, which wires
// the commands in. Nothing but protocol messages is ever written to the output.
package mcp
