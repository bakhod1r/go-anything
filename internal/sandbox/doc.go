// Package sandbox runs the original code under limits during record, fuzz,
// diff and bench. A Policy says what the child may do; a backend (macOS
// sandbox-exec, Linux bwrap or unshare) turns it into a rewritten process.Spec.
//
// The default is fail-visible: Resolve reports whether the child is really
// isolated, and callers print that and write it to the audit log. Mode strict
// refuses to run when no isolating backend exists.
//
// It may import only process.
package sandbox
