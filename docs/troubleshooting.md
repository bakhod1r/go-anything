# Troubleshooting

Messages are copied from real runs (long paths shortened to `<repo>`).

## `go/slug has no go-anything.json: unit is not bridged`

Wrong unit directory. The directory is the unit's repo path with `/` replaced by `_`: `src/slug.js`
becomes `go/src_slug`. `bridge` prints it; `go-anything map .` lists the bridged units.

## `bridge src/slug.js: ... has a manifest already; use refresh: unit is already bridged`

You ran `bridge` twice. After the original's signatures change run `go-anything refresh <unit>`; it
keeps your port and lists what to fix.

## `bridge src/missing.js: unit must be a file inside <repo>`

The path is not an existing file inside the repo. Give it relative to the repo root.

## `go build failed: ... no required module provides package golang.org/x/text/unicode/norm`

The port imports something outside the standard library. Add it in the `go/` directory:
`go get golang.org/x/text@<version>`. go-anything does not do this for you. Watch `go/go.mod`: that
module required Go 1.26, and `go get` rewrote `go 1.23` to `go 1.26.0`.

## `recording is stale (run go-anything record ... again)`

The original file changed after recording (even an appended comment counts). Record again. If the
change was meant, check the port still matches; if not, revert the original. Never edit the recording.

## `cases.jsonl has 13 cases, recorded 14: recording was edited`

Lines of `cases.jsonl` were removed or changed. Appending is allowed; editing is not. Re-run `record`.

## `FAIL recording  7 inputs were dropped or nondeterministic and 0 are accepted`

The original gave different answers to the same input (random numbers, time). Choices: pin the
clock with `record --pin-clock` (only helps when you can reproduce the pinned values; it did not
for `Math.random`), leave the function in the original, or have the owner accept the count with
`gate --accept-dropped N`. Do not accept it on your own.

## `diff` shows `Unported`

The stub is still there. Replace the function body; the gate's `stubs` check refuses leftovers.

## `diff` shows `expected RangeError, got Error` or a type mismatch

The port returned a plain error. Use `garuntime.Errorf("RangeError", "...")` with the original's type name.

## `float tolerance 0.01 is above 1e-06; pass --allow-large-tolerance to accept it`

See the cookbook. Prefer making the port match exactly; a large tolerance is the owner's decision.

## `enable src_slug: the unit has not passed the gate: the last gate failed`

Exit 1. Run `go-anything gate <unit>`, fix the failing check, and enable again. `enable --force`
skips the check and is recorded in the audit log as FORCED; only the owner should use it.

## `bench` says `slower`

The port crosses a process boundary on every call (tens of microseconds), so cheap functions get
slower. Port a coarser unit, or keep the original. The `go` flow refuses to enable it without
`--accept-slower`.

## `gate` note: `staticcheck could not run, only go vet counted`

The installed staticcheck cannot read the installed Go's export data. The gate passes on `go vet`
alone; rebuild or update staticcheck to restore the extra check.

## `go: give a workload after -- or a unit with --unit: usage error`

`go` needs `-- <command>`, or `--unit <path>`.

## A tool is missing

`go-anything doctor` prints `Missing <tool>` with a `Fix:` line. Exit 3 means a required tool is
missing (reference.md names gofmt); missing php, kotlinc or dotnet only matter for those languages.

## `enable` and the original's file

If the file was edited after `enable`, `disable` still removes the block and says the file differs
from the saved checksum. Look at the diff before committing.
