// Package fuzz feeds fresh, seeded inputs to the original and to the port and
// compares what each did. It adds no judgement of its own: compare decides what
// a mismatch is. It must not import cli or mcp.
package fuzz
