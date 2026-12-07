# Reference

The source of truth for commands, flags, formats and exit codes. Sections for later phases are
marked "planned". A test fails when a command of the command table is missing from this file or from
`llms.txt`.

## Commands

| Command | State | What it does |
|---|---|---|
| `version` | built | Prints the version. `--json` adds name, module and Go version. |
| `help` | built | Lists the commands. Running with no command does the same. |
| `doctor` | built | Checks node, python3, php, ruby, java, kotlinc, dotnet, cc, c++, cargo, gofmt and staticcheck. Each missing tool prints a fix. It also lists `agent-claude`, `agent-codex`, `agent-cursor`, `agent-gemini` and `agent-opencode` (found when the go-anything skill or MCP entry is in that agent's config, with `go-anything setup --agent <name>` as the fix). Exits 3 when gofmt is missing. `--json` prints the items. |
| `log <repo>` | built | Prints events from `<repo>/go/audit.jsonl`. `--json` prints the raw lines. |
| `analyze <repo> [-o plan.md]`, `bridge <repo> <unit> [--end-state]`, `refresh`, `build`, `map` | built (js, py, rb, java, c, cpp, rs; php, kt, cs tested only, unverified) | Plan, create, regenerate, compile and list units. |
| `record <unit-dir>`, `diff <unit-dir>` | built (js, py, rb, java, c, cpp, rs; php, kt, cs tested only, unverified) | Record flags: `--exclude <export>` (repeatable; the export gets no cases and the gate says so), `--inputs f.jsonl`, `--from-tests -- <cmd>`, `--messages`, `--float-tolerance t`, `--allow-large-tolerance`, `--ignore-key-order`, `--pin-clock`, `--max-cases n` (default 256), `--allow-dropped n`, `--timeout d` (time limit for one pass over the inputs, a duration such as `90s`) `--sandbox auto|strict|off` (default `auto`: run the original under `sandbox-exec` or `bwrap` with no network and writes only to the temp dir, and say `NOT SANDBOXED` on stderr and in the audit log when none exists; `strict` refuses without one; see privacy.md) and `--build "<cmd>"` (compiles the original before recording; for java and kotlin, such as `mvn -q compile`). Diff flags: `--redact --jobs --timeout --no-build`. |
| `gate <unit-dir>` | built (js, py, rb, java, c, cpp, rs; php, kt, cs tested only, unverified) | The definition of done: 16 checks, audited. Flags: `--accept-known-diffs --accept-dropped N --accept-smaller-tests --accept-size --jobs --timeout`. `--accept-size` waives the size limit (the owner's call; the loosening line and the audit log name it). Exits 1 when a check fails. |
| `selftest` | built (js, py, rb, java, c, cpp, rs; php, kt, cs skip without their runtime) | Plants wrong ports into the built-in fixtures and checks that diff and gate refuse each. Skips a language whose runtime is missing and says so. `--lang` runs one language. Exits 1 when a plant is not refused. |
| `rules <repo> [--add "rule"]` | built | Lists or appends corrected behavior in `go/RULES.md`. |
| `enable <unit-dir> [--force] [--bridge cgo\|subprocess]` | built (js, py, rb, java, c, cpp, rs; php, kt, cs tested only, unverified) | Switches the original's callers to the Go port with one marked block. Refuses without a passing gate. |
| `disable <unit-dir>` | built (js, py, rb, java, c, cpp, rs; php, kt, cs tested only, unverified) | Removes the block and restores the original byte for byte. |
| `bench <unit-dir> [--passes n]` | built (js, py, rb, java, c, cpp, rs; php, kt, cs tested only, unverified) | Times the original against the port through the shim and prints a verdict. `--sandbox auto|strict|off` as for `record`. |
| `report <unit-dir>` | built | Writes `report/REPORT.md` and `report/card.svg`. |
| `profile <repo> -- <workload>` | built (js, py, rb) | Runs the workload and lists the hot functions of the repo. See Profile. |
| `go [repo] -- <workload>` | built (js, py, rb; java, c, cpp and rs with `--unit`; php, kt, cs unverified) | Profile, bridge the hottest unit, record, hand the port to an agent, then diff, gate, bench and enable. See Go. |
| `fuzz <unit-dir>` | built (js, py, rb, java; php, kt, cs unverified) | Feeds fresh seeded inputs to the original and the port. See Fuzz. `--sandbox auto|strict|off` as for `record`. |
| `setup [--remove] [--dry-run] [--agent list]` | built | Installs the skill and the MCP entry for Claude Code, Codex, Cursor, Gemini CLI and OpenCode. See Setup. |
| `mcp [--write]` | built | MCP server over stdio. Read-only unless `--write` is given. See MCP. |
| `app record\|front-door\|wire\|replay\|drift\|lift <repo>` | built | Whole CLI or HTTP server ports. Record flags: `--cli --cases f -- <cmd>`, `--http --start "<cmd>" --requests f`, `--fixture --port --fresh --pace --effects --effect-env --db-dump`. Wire flags: `--unit --fn --id` and `--argv` or `--route` (`--body --json-key --text --content-type --status --stdout`). Replay and lift exit 1 on a verdict failure. See docs/whole-apps.md. |
| `obligations <repo> [--evidence] [--check]`, `obligations attest\|waive <repo> <id> --reason` | built | Lists flags, routes, env vars and fail sites in `go/obligations.json`. `--check` exits 1 while one is open. attest and waive write an ADR, are audited, and are not available over MCP. |

A planned command prints `go-anything: <cmd> is not built yet (phase N)` and exits 2.

## Gate

`go-anything gate <unit-dir>` runs these checks in order and appends one `gate` event to the audit
log. A pass writes `gate-state.json`. A check that cannot run because an earlier one made it
meaningless is shown as `skip` and the gate still fails.

| Check | Passes when |
|---|---|
| `recording` | `recorded-from.json` is present, not stale or tampered; cases > 0; every export has a case; dropped inputs are 0 or accepted with `--accept-dropped N` |
| `build` | `go build ./<unit>/...` succeeds |
| `gofmt` | the formatter finds nothing to change in the unit's Go files |
| `vet` | `go vet` is clean. `staticcheck` also runs when it is on PATH and works; otherwise a note says so |
| `tests` | `go test` passes with at least one non-skipped test, and the test and assertion counts are not below `gate-state.json` (unless `--accept-smaller-tests`) |
| `stubs` | no `garuntime.Unported(` call is left |
| `unsafe` | no `unsafe`, `import "C"` or `//go:linkname` in port files without `// SAFETY: <reason>` on the line above |
| `literals` | no recorded result string (4 bytes or more) or number (3 significant digits or more, not 0, 1, 2, 10, 100) is a Go literal, unless it is in the original's source or the line has `// recorded-literal: <reason>`. `+` chains of up to 6 string literals count as one |
| `panics` | no `panic(` in the function of an export that has error cases, unless the line has `// INFALLIBLE: <why>` |
| `errors` | every throw-site type of the manifest has an error case |
| `size` | non-blank port lines are at most 3 times the original's plus 50 |
| `api` | the worker's `__exports` equals the manifest |
| `behavior` | every case matches, known differences applied |
| `known diffs` | known differences still differ exactly, and are accepted with `--accept-known-diffs` |
| `spawns` | `os/exec` is imported only when the original starts processes |
| `overflow` | fixed-width integer parameters keep their width (not applicable to js and py) |

Port files are the unit directory's `.go` files except tests, generated files and the `cmd`, `cabi`,
`bindings`, `harness` and `report` directories. The escape hatches (`recorded-literal`, `INFALLIBLE`,
`SAFETY`) are counted in a note. Loosening flags are printed on a `gate loosened:` line and recorded
in the audit detail.

`gate-state.json` (`go-anything/gate-state@1`): `{"format","port_sha","cases_hash","tests","asserts"}`.

### Selftest

Each language has a built-in fixture (`internal/selftest/testdata`, a copy of `testdata/`). The run
bridges and records it, installs the good port, and requires the gate to pass. Then it applies
17 plants one at a time, each of which must make exactly its checks fail: `stub left`, `unsafe`,
`literal table`, `panic`, `oversized`, `missing export`, `does not build` (also fails `vet`, `tests`
and `api`), `gofmt`, `vet`, `failing test`, `fewer tests`, `edited cases`, `deleted recorded-from`,
`stale original`, `stale known diff`, `unreached throw` and `os/exec`. Finally it installs each
wrong port (`off by one`, `wrong error type`, `float tolerance`) and requires both gate and diff to
refuse it. The `overflow` check has no plant until a language with fixed-width integers lands; the
gate tests cover it with a fake C unit. `make assets` refreshes the embedded copy of `testdata/`.

## Enable, disable and shadow

`enable` appends one block to the original file, in its comment syntax, and writes the shim to
`go/<unit>/bindings/` (`shim.mjs` or `shim.py`):

```
// >>> go-anything:<unit> on -- remove with `go-anything disable go/<unit>`; do not edit inside
import { __gaBind } from "../go/<unit>/bindings/shim.mjs";
slugify = __gaBind("slugify", slugify);
// <<< go-anything:<unit>
```

`<unit>` is the unit directory name. `enable` refuses unless the last `gate` event for the unit
passed with the current port sha and cases hash; `--force` skips that and the audit event says
`FORCED`. It refuses a JavaScript export it cannot rebind (`export const`, re-exports) and names it.
`.go-anything/enable.json` records the sha256 of the file before the edit. `disable` removes the
block and checks the result against that sha256; if the file was edited since, it still removes
the block and says the file differs. The block does not count toward the recording fingerprint, and
`record` runs the original with `GO_ANYTHING_MODE=original`, so a unit can be recorded and diffed
while enabled.

| Variable | Meaning |
|---|---|
| `GO_ANYTHING_MODE` | `go` (default), `shadow` or `original` |
| `GO_ANYTHING_UNIT_<NAME>` | the same for one unit; `NAME` is the unit directory name in capitals |
| `GO_ANYTHING_TRACE=1` | log each call to stderr: `go-anything: <unit>.<fn> -> go\|original\|shadow` |
| `GO_ANYTHING_SYNC=spawn` | start the worker for every call instead of keeping one |
| `GO_ANYTHING_WORKER` | path of the worker binary (default `go/bin/<unit>-worker`) |

Shadow mode runs the original and the port, returns the original's answer, and appends to
`go/<unit>/.go-anything/shadow.jsonl`: every mismatch (`match` false, with the arguments and both
outcomes) and the first 20 matching calls of each function. Errors compare by type.

Errors from the port are raised in the caller's language: a built-in class when the name matches
(`TypeError`, `ValueError`), otherwise a new class of that name. A worker panic raises with a
message that names `GO_ANYTHING_MODE=original`.

For Ruby the block requires `go/<unit>/bindings/go_anything.rb` and calls `GoAnything.bind`, which
prepends wrappers to `Object`. PHP cannot redeclare a function: `enable` also renames each export in
the original to `__ga_orig_<name>`, outside the block, and the block declares wrappers under the old
names. `disable` and the recording fingerprint undo the rename. `enable` refuses a PHP unit that ends
with `?>`, declares an export more than once, or has an export that takes a parameter by reference.

Java, Kotlin and C# cannot rebind a method after the fact, so `enable` inserts a guard (three lines
between the usual markers) at the entry of each exported method, and writes the shim to
`go/<unit>/bindings/goanything/GoAnything.java` (Java, Kotlin) or `go/<unit>/bindings/GoAnything.cs`
(C#); your build must have it on its source path. In `go` mode the guard returns what the Go port
returned; in `original` mode the method body runs; in `shadow` mode the shim runs the body through
reflection, then Go, and logs a mismatch. `disable` removes the lines and restores the file byte for
byte. `enable` refuses exports that change their arguments, varargs, a body that shares its line with
its brace, and (Kotlin, C#) expression bodies, `ref` parameters and async methods.

C and C++ link instead (cgo): `enable` builds `go/bin/libga_<unit>.a` with `go build -buildmode=c-archive`
(cgo and a C compiler are needed for that step; the go-anything binary itself uses neither), adds a
`#ifdef GO_ANYTHING_ON` block at the top of the unit that renames each original to `__ga_orig_<name>`, and
adds a block to the Makefile or CMakeLists.txt that defines `GO_ANYTHING_ON` and links the archive with
`-lpthread`. Rebuild the original's own build and its tests call Go (`GO_ANYTHING_TRACE=1` logs each call);
`disable` restores every file byte for byte. The mode is decided at build time: there is no original or
shadow mode for cgo. For C++ the archive also carries a wrapper that rethrows a Go error as the matching
`std::` exception. `GO_ANYTHING_CFLAGS` and `GO_ANYTHING_SOURCES` add compiler flags and sources to the
harness. `GO_ANYTHING_SOURCES` is one repo-relative path or a JSON array of paths (`["a.c","my dir/b.c"]`); it is never split on spaces. errno, set by a function that mentions it, is recorded as an error of type `errno`.

Rust links the same way (`--bridge cgo`, the default) or, with `--bridge subprocess`, talks JSON lines to the Go worker.
`enable` needs a `build.rs` with a plain `fn main() {`; it adds a `#[cfg(go_anything)]` guard at the entry of each
export, a `mod ga_bridge` block at the end of the unit, and a block in `build.rs` that sets the cfg (and the link)
unless `GO_ANYTHING_MODE=original`. `disable` restores both files byte for byte.

`record --build "<command>"` runs a build command in the repo, without a shell, before recording; a
nonzero exit stops the run. Java and Kotlin units are compiled by it (Kotlin must be built before
`bridge`). Fixed-width integers (java, kt, cs) take the Go type of their width in the port's
signature and in the generated worker (`int` is `int32`); the recording's integer inputs fit that
width and include its boundaries, and the `overflow` gate check refuses a port whose parameter
widths differ.

## Bench and report

`bench` replays the recorded calls against the original in process and through the shim to the
worker, and times the worker alone over the protocol. The verdict is `faster` (at least 10%),
`same` or `slower`, with advice when it is not faster. The last result is `.go-anything/bench.json`
(`go-anything/bench@1`). Timings vary from run to run.

`report` writes `go/<unit>/report/REPORT.md` (status, exports with their case counts, kept
exports) and `card.svg` (a small card, valid XML). Both are deterministic for the same inputs.

## Profile

`profile <repo> -- <workload>` runs the workload (any command, run in the repo with stdin closed)
under its language's profiler and prints the functions of the repo, hottest first by self time, with
calls, self ms, total ms and microseconds per call. Files outside the repo, `node_modules`,
`site-packages` and virtual environments are left out. The command's first word picks the language
(`node` is js, `python`, `python3` and `python3.N` are py); `--lang` overrides it. `--top n` limits
the text output.

| Language | How it is profiled |
|---|---|
| js | `NODE_OPTIONS=--cpu-prof` for time, `NODE_V8_COVERAGE` for exact call counts |
| py | a `sitecustomize.py` on `PYTHONPATH` that runs `cProfile` and writes the statistics at exit |
| rb | a TracePoint hook loaded through `RUBYOPT` (exact call counts; tracing slows the run) |
| php | not built: refused with a pointer to Xdebug or SPX |
| java, kt, cs | not built: refused with a pointer to JFR or dotnet-trace |
| c, cpp | not built: refused with a pointer to perf |

Advice per function: below about 50 microseconds per call (the round trip every bridged call pays)
it says to port the function with its callers; above that it can be ported alone. `hottest` is the
file with the most self time that a plugin serves, that is not a test file and that the workload
command does not name. A workload for a language the tool cannot profile yet is refused, and the
error names the profiler to use (`stackprof`, Xdebug or SPX, JFR, `perf`). `--json` prints
`go-anything/profile@1`: `format`, `lang`, `command`, `entries`, `units`, `hottest`.

## Go

`go [repo] -- <workload>` runs these stages and stops at the first one that does not pass:

| Stage | What it does |
|---|---|
| `profile` | Runs the workload and picks the hottest unit. `--unit <path>` names the unit and skips this. |
| `bridge` | Creates `go/<unit>`. An existing bridge is kept. |
| `record` | Records the unit. A recording that still matches the original is kept. `--inputs f.jsonl`, `--pin-clock`. |
| `port` | Runs diff, then gate. When either fails it writes `go/<unit>/TASK.md` and either stops (no agent) or runs `--agent`. |
| `bench` | Times the port. A slower port stops the flow unless `--accept-slower`. |
| `enable` | Enables the port. `--no-enable` stops before this. |
| `done` | Everything passed. |

Flags of `go`:

| Flag | Meaning |
|---|---|
| `--unit <path>` | Port this repo-relative unit instead of the hottest one. No workload is needed with it. |
| `--end-state replace\|bindings\|scaffold` | What `bridge` leaves behind (default `replace`). Any other value is a usage error. |
| `--inputs f.jsonl` | Extra calls to record, as for `record`. |
| `--pin-clock` | Record with the clock pinned. |
| `--jobs n` | Concurrent diff workers (default: number of CPUs). |
| `--agent "<cmd>"`, `--rounds n` | The agent command and how many rounds it gets (default 1). |
| `--accept-slower` | Enable a port that bench finds slower. The user's call. |
| `--no-enable` | Stop after gate and bench; do not edit the original. |

`go` with neither a workload nor `--unit` is a usage error and exits 2.

Without `--agent` the flow stops at stage `port` with exit 0 and a `TASK.md` that lists the exports,
the kept exports, the rules, how to work and the latest diff or gate output; write the port and run
the same command again, it resumes. With `--agent "<command>" --rounds N` the command runs once per
round (the line is split into words with quotes, no shell). It runs in the repo with stdin closed and
gets `GO_ANYTHING_TASK`, `GO_ANYTHING_UNIT_DIR`, `GO_ANYTHING_REPO` and `GO_ANYTHING_ROUND`. After
each round the flow runs diff and gate again. A port that still fails after the last round stops the
flow with exit 1. A gate that fails with no agent, a slower port and an agent error also exit 1.
`--json` prints the stage reached (`stage`, `done`, `failed`, `reason`, `rounds`, `task`) and the
profile, diff, gate, bench and enable results that ran.

## Fuzz

`fuzz <unit-dir>` starts the original and the port, makes `--rounds` (default 200) seeded random
inputs per export from the manifest's type hints, calls the original twice and the port once, and
compares with the manifest's comparison options. Inputs the original cannot encode are dropped, and
inputs whose two original answers differ are counted as nondeterministic. The same `--seed`
(default 1) gives the same inputs. Known differences are not applied: fuzz is strict. It refuses a
recording that does not verify.

`--rounds n` (default 200), `--seed n` (default 1) and `--save` are the flags.

`--save` appends the mismatching inputs (at most 25), with the original's answer, to `cases.jsonl` as
cases with source `fuzz`, and records their count and sha256 in `recorded-from.json` (`appended`,
`appended_hash`), so `diff` and `gate` keep working and now test those inputs. A line added any
other way is refused as tampering. Exits 1 on a mismatch.

## Record from tests

`record <unit-dir> --from-tests -- <test command>` (js, py, rb, php; not java, kt or cs) runs the test command in the repo with the unit's
exports watched, and records every call the tests make as an extra input (source `tests`, at most 256
per export, duplicates of generated inputs skipped). The unit's files are not changed: Node.js uses an
`--import` preload with module hooks (ESM `export function` and `export const`, CommonJS
`module.exports`), Python uses a `sitecustomize.py` that wraps the functions on import, Ruby a `-r` preload with a
`method_added` hook, and PHP an `auto_prepend_file` that rewrites the unit through a replacement `file`
stream wrapper. Python and Ruby calls with keyword arguments are not captured. A test command that exits nonzero, or that never calls an
export, is an error.

## Setup

`setup` writes under the home directory only, between `go-anything:begin` and `go-anything:end`
markers, and only what is listed here. It prints one line per change: `create`, `update`, `remove`,
`unchanged`, `run` or `print`. Running it twice changes nothing. `--dry-run` prints and writes
nothing. `--remove` takes the entries out and keeps every other key and line. `--agent a,b` limits it.

| Agent | Files |
|---|---|
| Claude Code | `~/.claude/skills/go-anything/` (the skill), then `claude mcp add --scope user go-anything -- go-anything mcp` (printed when `claude` is not on PATH) |
| Codex | `[mcp_servers.go-anything]` block in `~/.codex/config.toml`, and a block in `~/.codex/AGENTS.md` |
| Cursor | `mcpServers["go-anything"]` in `~/.cursor/mcp.json`, and `~/.cursor/rules/go-anything.mdc` |
| Gemini CLI | `mcpServers["go-anything"]` in `~/.gemini/settings.json`, and a block in `~/.gemini/GEMINI.md` |
| OpenCode | `mcp["go-anything"]` in `~/.config/opencode/opencode.json`, and a block in `~/.config/opencode/AGENTS.md` |

A JSON file that is not plain JSON (comments, for example) is refused, never overwritten. JSON files
are rewritten with sorted keys and two-space indent when an entry changes. `doctor` shows, per agent,
whether the entries are there.

## MCP

`mcp` serves JSON-RPC 2.0 over stdio, one message per line: `initialize`,
`notifications/initialized`, `tools/list`, `tools/call` and `ping`. Stdout carries protocol messages
only; logs go to stderr, and every command a tool runs has its own pipes. A tool is a command with
`-` as `_`; `tools/call` takes `{"args": [...], "flags": {...}, "workload": [...]}` and returns the
command's `--json` output as text, with `isError` set when the command failed.

**The server is read-only unless it is started with `--write`.** Read-only tools: `version`,
`doctor`, `log`, `analyze`, `map`, `rules` (list) and `selftest`; they accept no flags except `lang`.
Every other tool writes files or runs commands (`record` and `profile` run the original) and answers
with an error until the server is started as `go-anything mcp --write`. `setup` and `mcp` are not
tools. Flags that loosen a verdict or run a command the user did not write are refused over MCP:
`force`, `accept-known-diffs`, `accept-dropped`, `accept-smaller-tests`, `accept-size`, `accept-slower`, `exclude`,
`allow-large-tolerance`, `float-tolerance`, `ignore-key-order`, `allow-dropped`, `agent`, `o`, `add`
and `build` (it runs a command). Beyond that list each tool takes only the flags it is documented with
(an allowlist per tool); any other flag is refused. There are no attest or waive tools.

## Global flags

| Flag | Meaning |
|---|---|
| `--json` | Machine-readable output. |
| `--lang <id>` | `js`, `py`, `php`, `rb`, `java`, `kt`, `cs`, `c`, `cpp` or `rs`. |
| `-q` | Print less. Logs show errors only. |
| `--verbose` | Log debug detail to stderr. |
| `--log-json` | Log as JSON lines on stderr. |

Flags work before or after the command name. Logs go to stderr, verdicts to stdout.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | ok |
| 1 | a verdict failed, or a command failed at run time |
| 2 | usage error, or the command is not built yet |
| 3 | a required tool is missing |

## Tagged values

A value is plain JSON when JSON says it exactly, and a `{"$t": ...}` object otherwise.

| Value | Encoding |
|---|---|
| null, None, nil, NULL pointer | `null` |
| bool, string | JSON as is. Text must be valid UTF-8; use `bytes` otherwise. |
| integer | JSON number without `.` or `e`. Outside int64: `{"$t":"int","v":"<decimal>"}`. |
| float | JSON number that always has `.` or `e`: `3.0`, `1e+21`. |
| NaN, +Inf, -Inf, -0 | `{"$t":"nan"}`, `{"$t":"inf"}`, `{"$t":"-inf"}`, `{"$t":"-0"}` |
| JS undefined, bigint | `{"$t":"undefined"}`, `{"$t":"bigint","v":"<decimal>"}` |
| bytes | `{"$t":"bytes","b64":"<base64>"}` |
| date | `{"$t":"date","v":"<RFC 3339 with nanoseconds>"}` |
| map with any keys | `{"$t":"map","entries":[[k,v],...]}` |
| set | `{"$t":"set","items":[...],"ordered":false}`. An unordered set is sorted by canonical text. |
| tuple | `{"$t":"tuple","items":[...]}` |
| object (string keys) | JSON object, key order kept |
| object with its own `$t` key | `{"$t":"object","entries":[[key,value],...]}` |
| class instance | `{"$t":"instance","class":"Foo","fields":{...}}` |

Decoding rejects duplicate keys, unknown tags, extra fields on a tag, integers outside int64
without the tag, floats outside the float64 range, and nesting deeper than 256. JavaScript drivers
encode integral floats as integers (one number type).

## Case lines (`go-anything/case@1`)

`go/<unit>/cases.jsonl`, one JSON object per line, schema in `schemas/case.schema.json`:

```json
{"v":1,"id":"slugify-0007","fn":"slugify","args":["Hello World"],"result":{"ok":"hello-world"},"args_after":["Hello World"],"stdout":"","source":"generated"}
```

- `result` is `{"ok": V}` or `{"err": {"type": "...", "message": "..."}}`, never both.
- `source` is `generated`, `given`, `tests`, `workload` or `fuzz`.
- For a static method `fn` is `Owner.method`.
- Readers reject unknown fields and any `v` other than 1.

## recorded-from.json (`go-anything/recorded-from@1`)

Schema in `schemas/recorded-from.schema.json`. `cases_hash` is the sha256 (64 hex digits)
of the first `cases` lines, each followed by a newline; `appended` and `appended_hash` cover the lines
`fuzz --save` added after them. A recording with the old 16-digit FNV hash is refused (`ErrLegacyHash`,
also `ErrStale`): run `record` again. Verification fails closed:

| Problem | Error |
|---|---|
| recorded-from.json or cases.jsonl missing | `ErrMissing` |
| zero cases recorded or present | `ErrEmpty` |
| fewer lines than recorded, or the first lines changed | `ErrTampered` (appending lines is fine) |
| fingerprint differs from the original now, or is empty | `ErrStale` |

## Comparison

`compare.Compare(want, got, options)` returns nil on a match, otherwise the first difference. It
checks channels in this order: `panic`, `outcome` (one side returned, the other threw), `throw`,
`return`, `args_after`, `stdout`.

- Error types are compared. Messages only with `Messages`.
- Integer and float kinds must match: 3 is not 3.0.
- Floats are bit-exact. NaN equals NaN and -0 is not 0. With tolerance `t` (0 <= t < 1, above 1e-6
  only when explicitly allowed) they match when `|e-a| <= t*max(|e|,|a|,1)`, except that -0 still
  differs from 0. With `Float32`, both sides are rounded to float32 first. An invalid tolerance
  compares exactly.
- Objects and maps need the same keys in the same order unless `IgnoreKeyOrder`. Lists, tuples and
  ordered sets are ordered. Unordered sets compare as multisets by canonical text.
- Strings and stdout compare byte for byte.
- A Go panic never matches.

A difference (`At`) has `channel`, `path` such as `$.items[2].name`, `kind` (`value`, `type`,
`kind`, `missing key`, `extra key`, `key order`, `length`, `text`), the two types, and a context.
Text context is 16 characters per side with the differing character in `[[ ]]`.

Differences group by function, channel, path with indexes removed, and kind. A group id is six hex
digits of the SHA-256 of that key. The largest group comes first.

The first line of a verdict is `comparison: exact`, or
`comparison loosened: float tolerance 1e-9, key order ignored, 2 known differences, 3 inputs dropped`.
When messages are not compared, the next line is `error messages not compared: N`.

### Known differences

`known-diffs.jsonl` lines: `{"fn":"f","args":[...],"actual":{"ok":...},"reason":"..."}`. A case with
an entry passes only when the port produces exactly `actual` (error messages included). When the
port matches the original again, the entry is stale and the gate fails.

## Manifest (`go-anything/manifest@1`)

`go/<unit>/go-anything.json`, schema in `schemas/manifest.schema.json`. Unknown fields and other
format versions are rejected. `Validate` checks: a relative unit path, a known language, a Go
package identifier, an end state of `replace`, `bindings` or `scaffold`, unique export and Go
names, parameter names, a tolerance in [0, 1), and a reason for every kept entry.

## Rules

`go/RULES.md` is a header and one `- <rule>` line per rule. `rules --add` collapses whitespace,
ignores a rule that is already listed, and refuses an empty one.

## Audit log

`go/audit.jsonl`, schema in `schemas/audit.schema.json`:
`{"v":1,"ts":"...","cmd":"gate","unit":"slug","pass":true,"detail":"...","port_sha":"...","cases_hash":"...","tool_version":"0.1.0"}`.
Timestamps appear only here. Commands that write events: `bridge`, `record`, `diff`, `gate`, `enable`,
`disable`, `bench`, `report`, `rules`, `fuzz` and `go`.

## Secrets

Recording refuses when any string in a case contains the value of an environment variable whose
name matches `token|passw|secret|credential|api[_-]?key|private[_-]?key` (value of 8 or more
characters), or looks like a JWT, a PEM header, `Bearer <token>` or `://user:pass@`. The error
names the case and the variable or pattern, never the value.

## On-disk layout

See PLAN.md section 3 for the full tree under `<repo>/go/`.

### Unit directory names

A unit lives in `<repo>/go/<name>`. The name is the unit path without its extension, lower case,
with every run of characters that are not letters or digits turned into one `_`. A name that starts
with a digit gets a `u` prefix, so it is a valid Go package name. Examples: `src/slug.js` is
`go/src_slug`, `src/Slug-Utils.ts` is `go/src_slug_utils`, `lib/2fa.py` is `go/lib_2fa`. Commands
that take `<unit-dir>` want this directory, for example `go-anything record go/src_slug`.

## Hanging calls and exception names

The Python, Node and Ruby drivers stop a call that runs longer than `GO_ANYTHING_CALL_TIMEOUT` seconds (default 5, 0 for no limit). The input is dropped and counted like a crash in C, so `record` needs `--allow-dropped N` for it; the rest of the recording goes on. Use `record --exclude <export>` to leave a function out on purpose. A Python exception is recorded with its module for classes the unit defines (`roman.OutOfRangeError`, a builtin stays `ValueError`), and the enable shim raises the unit's own class when the port returns that name. The gate matches a throw-site name such as `OutOfRangeError` against the qualified recording.
