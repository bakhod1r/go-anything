// Package gate decides whether a port is done. It runs every check of
// PLAN.md section 7 against one unit directory, appends the outcome to the
// audit log and, on a pass, records gate-state.json.
//
// It imports model, infrastructure and feature packages (bridge, diff, record,
// worker) and never cli or mcp.
package gate
