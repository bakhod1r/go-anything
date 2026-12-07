// Package compare decides whether a port behaved like the original. It
// compares observed calls channel by channel, describes the first difference
// as an At with a path and context, groups differences with stable ids, and
// applies known differences. Comparison semantics are written down in
// docs/reference.md ("Comparison").
//
// It is a model package and imports only value and cases.
package compare
