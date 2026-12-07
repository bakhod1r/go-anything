// Package bridge creates and maintains the Go side of a unit: the manifest,
// the stub port, the generated dispatch adapter, the worker command and the
// garuntime copy inside <repo>/go. It also builds the package and the worker.
//
// It imports model and infrastructure packages and lang. It must not import
// cli. The garuntime subpackage is copied into user repos, so it imports only
// the standard library.
package bridge
