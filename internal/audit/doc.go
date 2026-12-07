// Package audit reads and writes go/audit.jsonl, the append-only record of
// what the tool did in a repository. Timestamps live only here, never in
// verdict output.
//
// It may import fsutil only.
package audit
