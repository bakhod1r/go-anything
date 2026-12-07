// Package app ports a whole command-line program or HTTP server, one case at a
// time, with the same record, replay and gate discipline the unit commands use.
//
// Record runs the original (a command, or a server started on a port) against
// a list of cases and writes one go/app/cases/<id>.json per case. The
// front-door is a generated Go program that runs wired cases in Go through the
// ports of gated units and passes everything else to the original, logging
// each pass-through. Replay runs the front-door against the recording; drift
// runs the original against it again; lift removes the fallback.
//
// It is language-agnostic: the original is only ever a command line. It imports
// infrastructure packages and the unit-level feature packages it builds on.
package app
