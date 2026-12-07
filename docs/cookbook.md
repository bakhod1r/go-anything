# Cookbook

Short recipes. Flags were checked against `go-anything <command> -h` and reference.md. `<unit>` means
a unit directory such as `go/src_slug` (the repo path with `/` turned into `_`). Output shown comes from the js-slug fixture.

## Record from the project's tests

    go-anything record <unit> --from-tests -- node --test

Runs the test command with the unit's exports watched and adds every call as a case with source
`tests`. Works for js, py, rb (php unverified); not java, kt or cs. Python and Ruby keyword-argument
calls and JavaScript `export { a }` lists are not captured. The command must exit 0 and call an export.

    recorded 509 cases (505 generated, 0 given, 4 from tests) from 1 files

## Record your own inputs

    go-anything record <unit> --inputs calls.jsonl

One call per line: `{"fn":"slugify","args":["  Crème brûlée -- 2 ways  ","_"]}`. The tool runs
the original to get the answer (`"ok":"creme_brulee_2_ways"`); you never supply expected results.
Cases show up with source `given`.

## Fuzz a port

    go-anything fuzz <unit> --rounds 200 --seed 1 --save

Fresh seeded inputs go to both sides; the same seed gives the same inputs. Fuzz is strict: known
differences and tolerances are not applied. `--save` appends up to 25 mismatching inputs to
`cases.jsonl` (source `fuzz`), so `diff` and `gate` test them from then on. Exit 1 on a mismatch.
Inputs whose two original answers differ are counted as nondeterministic, not as failures.

## Pin the clock

    go-anything record <unit> --pin-clock

Fixes the original's clock (and, for Node.js, `Math.random`) so time-dependent functions record
stably. Limits: Ruby cannot be pinned, and random numbers are pinned only for Node.js. A pinned
random sequence is a fixed sequence your Go port will not reproduce: with js-slug's `jitter`,
pinning turned 7 dropped inputs into 7 failing cases (505/512). Pin the clock when a function reads
the time and you can feed the same time in Go; do not expect it to make randomness portable.
In the one-command flow the same flag exists: `go-anything go --pin-clock -- <workload>`.

## Float tolerance

    go-anything record <unit> --float-tolerance 1e-9

By default floats must match bit for bit. The tolerance is relative: `|e-a| <= t*max(|e|,|a|,1)`.
It is stored with the recording, and the verdict's first line says so:

    comparison loosened: float tolerance 1e-9, key order ignored, 7 inputs dropped

Above 1e-6 it is refused unless you add `--allow-large-tolerance`:

    go-anything: record src_slug: float tolerance 0.01 is above 1e-06; pass --allow-large-tolerance to accept it

Try exact first: summing in the same order as the original usually matches exactly. A tolerance is
the project owner's call. `--ignore-key-order` is the similar loosening for objects and maps.

## Errors by type, or with messages

By default only the error type is compared (`TypeError`, `RangeError`), and `diff` says
`error messages not compared: 133`. In Go, return `garuntime.Errorf("RangeError", "...")`; the type
string is what counts. To compare text too, record with `--messages`. The gate's `errors` check requires an
error case for every throw site in the original, and `panics` forbids `panic(` in functions that
have error cases.

## Shadow mode

After `enable`, run the original program with:

    GO_ANYTHING_MODE=shadow node app.mjs

Both sides run, the caller gets the original's answer, and `go/<unit>/.go-anything/shadow.jsonl`
collects every mismatch plus the first 20 matches per function. `GO_ANYTHING_TRACE=1` prints which
side answered each call. `GO_ANYTHING_MODE=original` switches back without touching the file; `GO_ANYTHING_UNIT_<NAME>` does it per unit.

## The CI gate

    go-anything gate go/src_slug --json

Exit 0 on pass, 1 on failure. The `--json` output lists each check. The gate runs diff itself, so
the unit needs its recording committed. Do not put loosening flags (`--accept-dropped`,
`--accept-known-diffs`, `--accept-smaller-tests`) in CI unless a person decided the number; a CI line
that quotes the loosening makes it reviewable. Use `--jobs` and `--timeout` to fit a small runner.
The gate needs `go-anything`, the original's runtime (node here) and a Go toolchain on the runner.
No CI config ships with the tool; the sample above is only the command.

## Check what is where

    go-anything map .       # units, cases, last diff, staleness
    go-anything log .       # go/audit.jsonl events
    go-anything rules . --add "keep trailing slash"   # behavior every later port keeps
