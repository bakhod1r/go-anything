// Package record runs the original over generated and given inputs, twice in
// fresh processes, and writes cases.jsonl and recorded-from.json. It also
// computes the fingerprint of the original that staleness is judged by.
//
// It imports model and infrastructure packages, lang, gen and bridge. It must
// not import cli.
package record
