// Package report writes go/<unit>/report/REPORT.md and card.svg: a summary of
// one unit for a person to read. Output is deterministic (no timestamps).
//
// It imports model, infrastructure and feature packages (bench, enable, gate,
// bridge) and never cli or mcp.
package report
