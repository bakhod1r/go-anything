// Package cli parses the command line, runs one command and maps its error to
// an exit code. It is the only place that turns errors into exit codes, and,
// together with mcp, wires features to each other.
//
// Verdict output goes to stdout, logs go to stderr.
package cli
