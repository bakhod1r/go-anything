//go:build !darwin && !linux

package sandbox

const memoryLimitWorks = false

func detect() backend { return backend{name: "rlimit"} }
