// Package doctor reports which runtimes and tools are installed and how to
// get the missing ones. It only reads the environment; it installs nothing.
//
// It may import process (to ask a tool for its version) and nothing else.
package doctor
