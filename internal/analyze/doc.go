// Package analyze ranks the units of a repository for porting and maps the
// units that are already bridged. It scans each language's files with the
// language plugin, scores readiness, finds dependency waves and picks a place
// to start.
//
// It imports model and infrastructure packages, lang and bridge. It must not
// import cli.
package analyze
