// Package profile finds the hot functions of a repo under a real workload. It
// owns the ranking and the advice; each language plugin owns how its runtime is
// profiled (lang.Profiler). It must not import cli or mcp.
package profile
