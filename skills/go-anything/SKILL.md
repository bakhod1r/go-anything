---
name: go-anything
description: Port slow or critical code to Go one unit at a time, checked against what the original really did. Use when the user wants a hot path made faster, or asks to port JavaScript, TypeScript or Python code to Go.
---

# go-anything

go-anything records what a piece of the original code does, lets you write the Go port,
and refuses to call the port done until it matches the recording. You write the port.
The tool keeps you honest.

Terms: a **unit** is one file of the original. A **case** is one recorded call. The **gate** is
the definition of done. A **verdict** is the output of `diff`, `gate`, `fuzz` or `bench`.

## Rules that never bend

- Fix the port. Never edit `cases.jsonl` or `recorded-from.json` to make a port pass.
- Never loosen a verdict (`--messages` off, float tolerance, `--ignore-key-order`,
  `--accept-known-diffs`, `--accept-dropped`, `--accept-smaller-tests`, `--accept-slower`,
  `enable --force`). When you think a difference is intended, stop, quote the loosening line
  of the verdict to the user, and let the user decide.
- Recording runs the original. It can have side effects. Say so before the first `record`.
- Enabling a port edits the original file. Do it only after the user says yes.
- Two recordings of the same code must be byte-identical. A case that is not stable is dropped,
  and the verdict says how many.

## Workflow

1. **Profile for speed.** `go-anything profile <repo> -- <the slow command>` lists the hot
   functions with calls, self time and total time. A function that costs less than about
   50 microseconds per call is better ported together with its callers, because every call
   across the bridge pays a round trip. If the user asked for a specific unit, skip this.
2. **Analyze, and stop.** `go-anything analyze <repo>` ranks the units. Show the plan, name the
   end state (`replace`, `bindings` or `scaffold`) and wait for the user's approval.
3. **Bridge and record one unit.**
   `go-anything bridge <repo> <unit> --end-state replace`, then `go-anything build <unit-dir>`,
   then `go-anything record <unit-dir>`. Add the real inputs the original sees:
   `--inputs calls.jsonl`, and `--from-tests -- node --test` or `-- python3 -m unittest`
   to capture what the original's own tests call.
4. **Read before you write.** Read `go-anything rules <repo>` (corrected behavior every port
   keeps) and the file for the language in `languages/`. Then write `port.go` and a
   `port_test.go` in the unit directory. After a signature change in the original, run
   `go-anything refresh <unit-dir>`. To port a whole CLI or HTTP server, read `whole-app.md`.
5. **Diff to N/N.** `go-anything diff <unit-dir>` groups the mismatches. Fix one group at a
   time. If the verdict says `stalled`, stop editing and show the user the mismatches.
6. **Gate.** `go-anything gate <unit-dir>` runs sixteen checks. Fix what fails. Do not work
   around a check.
7. **Fuzz, bench, enable.** `go-anything fuzz <unit-dir> --save` tries fresh inputs on both
   sides. `go-anything bench <unit-dir>` times the original against the port. Enable only on
   the user's yes: `go-anything enable <unit-dir>`. `disable` restores the original byte for byte.
8. **Report and wait.** `go-anything report <unit-dir>` writes REPORT.md and card.svg. Tell the
   user what changed, what was kept in the original and why, and wait.

## The one-command flow

`go-anything go -- <the slow command>` runs steps 1, 3, 5, 6, 7 for the hottest unit. Without
`--agent` it stops at stage `port` and writes `TASK.md` in the unit directory: that is your
task. Write the port, then run the same command again; it resumes. With
`--agent "<command>" --rounds N` it runs your command for each round.

## Using the MCP server

`go-anything mcp` serves every command as a tool. It is read-only unless started with
`--write`. There are no tools that loosen a verdict, attest or waive anything.

## When something is off

- `doctor` shows missing runtimes and the fix for each.
- `log <repo>` shows what was run, when, and whether it passed.
- A recording that is stale (the original changed) is refused; record again.
