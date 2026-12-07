// Package script implements lang.Language for interpreted languages whose
// original runs under a driver program: Node.js and Python. A plugin supplies a
// Config; the driver does discovery, recording and serving inside the
// original's own runtime.
//
// It imports lang, worker and infrastructure. It must not import cli.
package script
