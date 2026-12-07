// Package value is the tagged value model shared by recordings, workers and
// comparison. A V is any value an original program can produce, and the JSON
// encoding in docs/reference.md ("Tagged values") round-trips it without loss:
// integers stay apart from floats, NaN, infinities and negative zero survive,
// and object key order is kept.
//
// It is a model package: it imports nothing from this module.
package value
