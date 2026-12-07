// Package diff replays every recorded case against the Go port through its
// worker, judges each answer with compare, groups the mismatches and tracks
// progress across port edits.
//
// It imports model and infrastructure packages, lang, bridge, record and
// worker. It must not import cli.
package diff
