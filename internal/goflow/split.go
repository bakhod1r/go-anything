package goflow

import "github.com/bakhod1r/go-anything/internal/process"

// SplitCommand splits a command line into words; see process.SplitCommand.
func SplitCommand(s string) ([]string, error) { return process.SplitCommand(s) }
