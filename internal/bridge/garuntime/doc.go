// Package garuntime is the small runtime that every generated port links
// against. bridge copies these files into <repo>/go/internal/garuntime, so the
// package must stay self-contained: it imports only the standard library and
// never anything from go-anything.
//
// It owns the dynamic value type, tagged JSON encoding (the same encoding as
// internal/value, written again here because the copy lives in the user's
// module), argument conversion, the JSON-lines worker protocol, and the
// pinned clock.
package garuntime
