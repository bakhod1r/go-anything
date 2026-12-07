// Package lang defines the Language interface that every source language
// plugin implements, and the types plugins and their callers exchange. The
// plugins live in subpackages (node, python), share the script runner in
// lang/script, and are registered explicitly in lang/registry.
//
// It imports model packages and worker. It must not import cli or the
// plugin subpackages.
package lang
