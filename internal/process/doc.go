// Package process runs subprocesses for the whole tool. Every child goes
// through Run: bounded by a timeout, in its own process group, with stdin
// closed unless given, and with stdout and stderr captured separately.
//
// It must not import other internal packages.
package process
