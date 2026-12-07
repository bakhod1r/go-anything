# Porting workflow

This is the workflow an agent follows, and the one you can follow by hand. The same steps ship as
the go-anything skill (`skills/go-anything/SKILL.md`), which `go-anything setup` installs.

The idea: you write the Go port, the tool records what the original really does and refuses to
call the port done until it matches.

## The steps

1. **Profile for speed.** `go-anything profile <repo> -- <slow command>`. Look at calls and time
   per call. A function that costs less than about 50 microseconds per call pays more for the
   bridge than it saves; port it together with its callers. Skip this when you already know the unit.
2. **Analyze and decide.** `go-anything analyze <repo>` ranks the units. Pick one unit and an end
   state: `replace` (the Go port is the implementation), `bindings` (the original keeps its API and
   calls Go) or `scaffold` (a Go package to build on). Agents stop here for the user's approval.
3. **Bridge and record.** `bridge <repo> <unit>`, `build <unit-dir>`, `record <unit-dir>`. Feed it
   what the original really sees: `--inputs calls.jsonl`, and `--from-tests -- node --test` or
   `-- python3 -m unittest`. Recording runs the original; check that it has no side effects you
   mind. Two recordings of the same code are byte-identical.
4. **Write the port.** Read `rules <repo>` and the language notes (`skills/go-anything/languages/`),
   then write `port.go` and `port_test.go` in the unit directory. After the original's signatures
   change, run `refresh <unit-dir>`; it keeps your port and lists what to fix.
5. **Diff to N/N.** `diff <unit-dir>` replays every case. Mismatches come grouped by function,
   channel and path; fix one group at a time. Fix the port, never the recording. When the same
   count stays stuck for several runs, the verdict says `stalled`: stop and ask.
6. **Gate.** `gate <unit-dir>` runs 16 checks (the recording is intact, the port builds, is
   formatted, vets, has real tests, no stubs, no copied results, no panics where the original
   returns errors, and every case matches). Do not work around a check.
7. **Fuzz and bench.** `fuzz <unit-dir> --save` tries fresh inputs; mismatches are saved as cases.
   `bench <unit-dir>` times original against port through the bridge and prints a verdict.
8. **Enable, only on the user's yes.** `enable <unit-dir>` edits the original with one marked
   block; `GO_ANYTHING_MODE=shadow` runs both and logs mismatches; `disable` restores the file
   byte for byte.
9. **Report and wait.** `report <unit-dir>` writes REPORT.md and card.svg.

## The one-command flow

`go-anything go -- <slow command>` does steps 1, 3, 5, 6, 7 and 8 for the hottest unit:

    go-anything go -- node benchmark.mjs        # stops at stage "port", writes go/<unit>/TASK.md
    # write the port, following TASK.md
    go-anything go -- node benchmark.mjs        # resumes: diff, gate, bench, enable, done

With `--agent "<command>" --rounds 3` the flow runs your command once per round (it gets
`GO_ANYTHING_TASK` and `GO_ANYTHING_UNIT_DIR`) and re-checks after each. A slower port is refused
unless you pass `--accept-slower`; `--no-enable` stops before the original is edited.

## Rules that hold

- Fix the port and never the recording.
- Never loosen a verdict. A loosening (`--messages` off, float tolerance, `--ignore-key-order`,
  known differences, accepted drops, `--accept-slower`, `enable --force`) is the user's decision;
  quote its line from the verdict.
- Corrected behavior that every later port keeps goes in `rules`.
- Read `docs/pitfalls.md` once.
