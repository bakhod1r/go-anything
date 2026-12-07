// Package obligations lists what an original program offers to the outside
// (command-line flags, routes, environment variables and places that exit with
// an error), keeps that list in go/obligations.json, links each entry to the
// recorded app cases that exercise it, and records attest and waive decisions
// as ADRs under go/decisions.
//
// It is language-agnostic: detection is a set of regular expressions over the
// repo's source files. It imports infrastructure packages only.
package obligations
