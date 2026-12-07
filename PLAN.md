# go-anything: implementation plan

Port code to Go piece by piece. Each piece is checked against what the original actually did.

go-anything is a public, MIT-licensed, **original** implementation. The idea comes from
`erkamyaman/rust-anything` (units bridged, recorded, ported, gated) and
`erkamyaman/angular-anything` (cases recorded on the original, a replay gate on the port, llms.txt,
doctor). Its command surface, on-disk layout, docs set, definition of done and agent integration
mirror those two where that helps users. **No code, prose, logo, diagrams, sponsor blocks, badges
or branding are copied.** Every text and asset is written fresh.

The coder runs this plan phase by phase, top to bottom. Each phase builds, passes `go test ./...`
and meets its acceptance list before the next phase starts. Do not ask for go-ahead between phases.
Where this plan is silent, pick the simplest behavior that fails closed, and record it in
`DECISIONS.md`. Never run `git commit`, `git push` or `rm`. Temp files go in `t.TempDir()` or the
OS temp dir.

---

## 0. Core decisions

| Decision | Choice | Why |
|---|---|---|
| Tool language | **Go 1.23+**, stdlib first, `CGO_ENABLED=0`. The only planned module is `golang.org/x/sync` (errgroup); see the Engineering standards section | One static binary through `go install` or goreleaser. It is the toolchain the user needs for the port anyway. `go/ast`, `go/format` and `text/template` cover codegen and gate checks. |
| Discovery (analyze/bridge) | **Runtime reflection where the language has it, regex elsewhere. No tree-sitter.** | Tree-sitter in Go needs cgo plus a grammar per language, which would break the static binary. Each language's own runtime (Python `ast`, Ruby `Ripper`, PHP tokens/Reflection, JVM and .NET reflection, the `typescript` package when present) is exact. Regex is good enough for C/C++ headers and Rust `pub fn`, because signatures there are explicit. |
| Diff bridge (port side) | A generated Go **worker** subprocess per unit, JSON lines over stdin/stdout | diff, fuzz, bench and shadow never load the original and the port into one process, so this is the same for every language. |
| Enable bridge (original calls Go) | **Persistent subprocess JSON-lines shim** is the universal fallback, used for JS/TS, Python, PHP, Ruby, Java, Kotlin and C#. **cgo c-archive** where it is natural: C, C++ and Rust (C ABI). | The subprocess needs no compiler and no FFI package. C-family callers already link object code, so a Go `-buildmode=c-archive` with `//export` symbols drops in. |
| Module path | `github.com/bakhod1r/go-anything` in `go.mod` and `internal/brand.Module` | Already set to the maintainer account; forks replace it. |
| License | MIT, `Copyright (c) 2026 go-anything contributors` | Ports and generated code in the user's repo are theirs. |
| Telemetry | None. The tool makes no network calls of its own. | README Notes and docs/privacy.md say so. |
| Branding | **Go Anything**, CLI `go-anything`. Own logo `docs/assets/logo.svg`: two rounded squares, left one outlined and right one filled teal `#00A6A6`, joined by a check-arrow. Not the Go gopher, not the Go logo, not the reference projects' styles or colors. | README says it is not affiliated with the Go project, Google, or the reference projects, and a "Prior art" line credits both by link. |

### Originality rules for the coder

- Do not open the reference repos' source while implementing. This plan is the spec.
- Write all messages, docs and skills in your own words.
- No sponsor, consulting, coin-warning, trendshift, download-counter or translation sections.
- Generic file names (llms.txt, STATUS.md, pitfalls.md, reference.md, porting.md) are fine to reuse.

### Engineering standards (BINDING: top-tier Go, every phase is reviewed against this)

These rules override any conflicting detail elsewhere in this plan. Package names here win over section 11: `proc` -> `internal/process`, `codegen` -> `internal/bridge`, and add `internal/sandbox`.

**Layout and architecture**
- `cmd/go-anything/main.go` is at most ~20 lines. It builds the root context with `signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)`, then calls `os.Exit(cli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))`. No logic.
- Real code lives in `internal/`, one purpose per package, with a small exported API:
  - core: `lang`, `record`, `diff`, `gate`, `bridge`;
  - features: `app`, `obligations`, `mcp`, `setup`, `doctor`, `report`;
  - infrastructure: `audit`, `process`, `sandbox`;
  - model: `value`, `cases`, `compare`, `manifest`.
- Dependencies point inward. Model packages (`value`, `cases`, `compare`, `manifest`) import
  nothing internal except each other in that order. Infrastructure imports only model packages.
  Feature packages import model and infrastructure packages. `cli` and `mcp` sit on top and are
  the only packages that wire features together.
- A test (`internal/archtest`) parses imports with `go/parser` and fails on any edge that breaks
  these layers. `go vet` already catches cycles.
- Interfaces are defined by the consumer, and only where a second implementation exists (a real
  one plus a fake in tests counts). Concrete types everywhere else. Accept interfaces, return structs.
- Every language plugin implements one interface, in `internal/lang`:
  ```go
  type Language interface {
      ID() ID                                                       // "js", "py", ...
      Discover(ctx context.Context, repo, unit string) (Discovery, error)   // exports, kept, throw sites
      Runner(ctx context.Context, m *manifest.Manifest) (Runner, error)     // record/serve the original
      Harness(ctx context.Context, m *manifest.Manifest) (HarnessPlan, error) // generated files + build cmd ("" for interpreted)
      Bridge(m *manifest.Manifest) BridgePlan                               // enable: shim files, block edits, build-file edits
  }
  type Runner interface {
      Record(ctx context.Context, in iter.Seq[cases.Input], out cases.Writer) (RecordStats, error)
      Serve(ctx context.Context) (Session, error)   // same JSON-lines protocol as the Go worker
      Close() error
  }
  ```
  Plugins live in `internal/lang/<id>/` (e.g. `internal/lang/node`). A registry is built
  **explicitly** in `internal/lang/registry.go`:
  `func Default() *Registry { return NewRegistry(node.New(), python.New(), ...) }`.
  No `init()` registration and no package-level mutable maps.

**Idioms**
- `context.Context` is the first param of every function that does IO or runs a subprocess.
  Every subprocess goes through `process.Run(ctx, Spec)` with `exec.CommandContext`, a timeout,
  `cmd.Cancel` sending SIGTERM and then `WaitDelay` to SIGKILL, a process group (`Setpgid`) so
  children die too, and stdin closed unless it is given.
- Errors:
  - wrap with `fmt.Errorf("record %s: %w", unit, err)`;
  - sentinels (`var ErrStale = errors.New("recording is stale")`, `ErrNotBuilt`, `ErrTampered`, `ErrRuntimeMissing`);
  - typed errors where callers need data (`*process.ExitError{Code, Stderr}`, `*gate.CheckError`);
  - callers use only `errors.Is` and `errors.As`, never string matching;
  - `cli` maps errors to exit codes in one place.
- No `panic` in library code. The only allowed `recover` is the per-call recover inside the
  generated worker runtime. No global mutable state: config, clock, env lookup and logger are
  passed in through small structs (`type Env struct{ Getenv func(string) string; Now func() time.Time; Log *slog.Logger }`).
- No unused abstractions: no interface, option or layer without a current caller. YAGNI is
  enforced in review.
- Logging is `log/slog` only. Text handler to stderr by default; `--log-json` and `--verbose`
  switch it. User-facing verdict output goes to stdout and is separate from logs. Nothing logs
  to stdout in mcp mode.
- Output is deterministic: sorted map keys, sorted file walks, stable group ids, no timestamps in
  verdicts (only in audit.jsonl), and fixed seeds. Golden tests prove it.
- Streaming IO: cases are read and written as JSON lines with `bufio.Scanner` (buffer raised to
  16 MiB) and `json.Encoder`, as `iter.Seq2[cases.Case, error]`. A whole recording is never
  loaded when a stream will do.
- Concurrency: a bounded worker pool with `errgroup.Group` and `SetLimit(runtime.GOMAXPROCS(0))`
  (`--jobs` overrides) for diff, fuzz and the two record passes. Results are re-ordered by case
  index before output. The race detector runs in CI.
- Atomic writes: `fsutil.WriteFileAtomic(path, data, perm)` (temp file in the same dir, fsync,
  rename, fsync dir). Every file write in the tool goes through it or an atomic append helper for `.jsonl`.
- On-disk schemas are versioned and stable: every file carries `"format": "go-anything/<kind>@<n>"`
  (case lines carry `"v":n`). Readers reject unknown major versions with a typed error and a hint.
  Schemas are documented in docs/reference.md, and JSON Schema files in `schemas/` are tested
  against the golden fixtures.
- Security:
  - `internal/sandbox` wraps subprocesses (macOS `sandbox-exec`, Linux `bwrap`; P13) behind a
    `Sandbox` interface (real + none);
  - `internal/secrets` redacts in recordings, logs and error text;
  - every path from case data or config is resolved and checked to stay inside the repo (no
    `..` escape; `filepath.IsLocal`);
  - generated code is built with `go/format` before it is written.

**Dependencies**: stdlib first. Allowed modules, each justified in DECISIONS.md:
`golang.org/x/sync` (errgroup). Anything else needs a new ADR and the maintainer's yes. Test-only
helpers are stdlib too (`testing`, `testing/fstest`, `go-cmp` is **not** used; write `diffText`
helpers).

**Tests**
- Table-driven, with `t.Parallel()` where safe and `t.TempDir()` for files.
- Golden files under `testdata/golden/`, refreshed with `go test ./... -update`.
- Native fuzz tests (`FuzzCompare`, `FuzzValueRoundTrip`, `FuzzCanonical`, `FuzzCasesDecode`):
  round-trip and comparator properties (reflexive; symmetric where defined; tolerance monotonic),
  with a corpus seeded from P1 tables.
- Runnable `Example` functions in the public-facing packages (`value`, `compare`, `cases`, `gate`).
- `go test -race ./...` in CI.
- Coverage >= 80% on `value`, `cases`, `compare`, `manifest`, `gate`, `record`, `diff` and
  `bridge`. `make cover` fails below that.

**Tooling** (P0 adds these, CI runs them from P0 on):
- `.golangci.yml` (v2 format) enabling errcheck, govet (all analyzers incl. `shadow`), staticcheck,
  revive, gosec, gocritic, errorlint, exhaustive, plus gofmt and goimports formatters.
- `Makefile` targets: `build`, `test`, `race`, `cover`, `lint`, `fuzz` (30s per target),
  `e2e`, `vuln` (`govulncheck ./...`), `release-snapshot`, `tools`.
- CI: lint, `go test -race`, the coverage gate, govulncheck, and e2e.
- Reproducible builds: `-trimpath`, `-buildvcs=false` in snapshots, `mod_timestamp` and `SOURCE_DATE_EPOCH` in goreleaser, `CGO_ENABLED=0`.
- goreleaser for releases (P14).

**Docs**
- Every package has a `doc.go` with a package comment that says what it owns and what it must not import.
- `ARCHITECTURE.md` (P0, kept current every phase) has a Mermaid diagram of the package layers
  and the record -> diff -> gate -> enable dataflow, plus the Language interface and the
  on-disk schema list.
- `DECISIONS.md` holds the ADRs (context, decision, consequences), one per significant choice.

**Definition of done per phase**: `make lint test race cover` all green, golden files unchanged
or intentionally updated, ARCHITECTURE.md and DECISIONS.md updated, no TODO without an issue
reference.

### Terms

- **unit**: one file or folder of the original, ported as a whole.
- **export**: a public function or static method of a unit.
- **case**: one recorded call: args, result or error, stdout, and args after the call.
- **port**: Go code in `go/<unit>/port.go` (plus extra `*_port.go` and `*_test.go` files).
- **gate**: the definition of done.

---

## 1. Languages

The 10th language is **Rust**. It has a growing share of library code that teams want simpler to
maintain, it builds headless anywhere with cargo, and its C ABI makes the cgo bridge natural.
Swift was rejected because its toolchain and test runners are tied to macOS/Xcode.

| # | Language | Runner for `record` (harness) | Discovery | `enable` bridge | Ship phase | Target tier |
|---|---|---|---|---|---|---|
| 1 | Node.js JS/TS | `node driver.mjs` loads the unit in-process (`.ts` via Node >= 22.18 type stripping) | `typescript` compiler API from the target's `node_modules` when present, else regex over `export function`/`export const ... =>`/`module.exports` | subprocess shim (`worker_threads` + `Atomics.wait` for sync calls) | P2-P6 | Verified (vercel/ms) |
| 2 | Python 3.9+ | `python3 driver.py`, `importlib` with the repo root on `sys.path` | `ast` (annotations, defaults, `raise` sites) | subprocess shim (`Popen` + lock + readline) | P2-P6 | Verified (CPython `colorsys`) |
| 3 | PHP 8.1+ | `php driver.php` with `require_once` of the unit (and `vendor/autoload.php` if present) | `token_get_all` + `ReflectionFunction`/`ReflectionMethod` (static) | subprocess shim (`proc_open`, one worker per PHP process, started lazily) | P8 | Tested, then Verified (a small Packagist lib, e.g. a slugify/inflector package) |
| 4 | Ruby 3.1+ | `ruby driver.rb` with `require_relative` | `Ripper.sexp` + `Module#instance_method`/`method` arity and param names | subprocess shim (`IO.popen` + Mutex) | P8 | Tested, then Verified (stdlib `shellwords`) |
| 5 | Java 17+ | `java Driver.java` (single-file launch) with `--classpath` set to the user's compiled classes or jar (`mvn -q compile`/`gradle classes` run by the user or via `--build "<cmd>"`) | reflection over public static methods of the class (`--class` for instance APIs in P9) | subprocess shim `GoAnything.java` (ProcessBuilder, synchronized) | P9 | Tested |
| 6 | Kotlin 1.9+ | same JVM driver. Top-level functions live in `<File>Kt` classes; nullability is read from `kotlin.Metadata` when `kotlin-reflect` is on the classpath, else every type is treated as nullable | JVM reflection plus regex over `fun` for names and defaults | subprocess shim (`GoAnything.kt`) | P9 | Tested |
| 7 | C# (.NET 8+) | generated `harness/Harness.csproj` that references the user's project or dll and runs via `dotnet run -c Release`; JSON through `System.Text.Json` | reflection over public static methods | subprocess shim `GoAnything.cs` (Process, lock) | P9 | Tested |
| 8 | C (C11) | **compiled harness**: go-anything generates `harness.c` from the prototypes plus our own small JSON reader/writer `ga_json.c`, and compiles it with `cc` against the unit's sources (`--cflags`, `--sources`) | regex over the unit's header: function prototypes with supported types | **cgo c-archive**: Go `//export`s the original symbol names, enable renames the C originals by macro and links `libga_<unit>.a` | P10 | Tested |
| 9 | C++ (C++17) | same compiled harness as C, built with `c++`; exceptions caught, type from `typeid` + `abi::__cxa_demangle` | regex over the header: free functions and `static` member functions with supported types | **cgo c-archive** + a generated C++ wrapper `.cpp` that converts `std::string`/`std::vector` and calls the `extern "C"` Go symbols | P10 | Tested |
| 10 | Rust (stable) | generated harness crate `harness/` with a path dependency on the user's crate and `serde_json`, run via `cargo run --release` | regex over `pub fn` in the crate (paths from `lib.rs` `pub mod`) | **cgo c-archive** linked from a generated `build.rs` block + `extern "C"` shims; subprocess fallback with `--bridge subprocess` | P11 | Tested |

Tiers: **Verified** = ported end to end on third-party code, with the run logged in `docs/STATUS.md` and `docs/verification/`. Verified on 2026-12-07: JavaScript (ms 2.1.3, change-case 5.4.4), Python (roman 5.1), Ruby (shellwords 0.3.0); the others stay Tested.
**Tested** = covered by this repo's fixtures in e2e. A language moves up only with a STATUS row.

Types the static-language harnesses support (others go to `kept` with a reason): bool, all
int/uint widths, float32/64, string (`char*` NUL-terminated / `std::string` / `String` / `&str`),
arrays and slices of those (C: `T* + size_t len` pairs found by the `name, name_len|n|count` regex),
plus out-params (`T*` scalar) recorded in `args_after`.

Error model per language. `err.type` is compared and the message is not, by default.

| Language | err.type |
|---|---|
| JS | `err.constructor.name` |
| Python | `type(e).__qualname__` |
| PHP | `get_class($e)` |
| Ruby | `e.class.name` |
| Java/Kotlin | `e.getClass().getName()` |
| C# | `e.GetType().FullName` |
| C++ | demangled typeid name |
| Rust | `Err(e)`: the Debug text up to the first `(`/`{`/space (enum variant), or `panic` for a caught panic (`catch_unwind`) |
| C | No exceptions. Results are return value + out-params + `errno` (as `{"errno":N}` in `args_after` when nonzero). A crash (signal) drops the case and counts it as dropped. |

---

## 2. Command surface, and the phase that fully builds each

| Command | What it does | Built in |
|---|---|---|
| `version`, `help` | Version and command list | P0 |
| `doctor` | Checks runtimes (node, python3, php, ruby, java, kotlinc optional, dotnet, cc, c++, cargo), gofmt, staticcheck, agent setup and the MCP entry, with a fix per item | P0 (agents P7, new runtimes as their phase lands) |
| `log <repo>` | Events from `go/audit.jsonl` | P0 |
| `analyze <repo> [-o plan.md] [--json]` | Ranked plan: units, readiness, risks, deps, waves, `start_here` | P2 (each language as it lands) |
| `bridge <repo> <unit> --end-state replace\|bindings\|scaffold` | Go package for one unit, stubs, worker | P2 |
| `refresh <unit-dir>` | Regenerates generated files after a signature change | P2 |
| `build <unit-dir>` | Builds the package and worker | P2 |
| `map <repo>` | Units, cases, last diff, stale | P2 (diff/stale columns P3) |
| `record <unit-dir>` | Records the original (`--inputs`, `--messages`, `--float-tolerance`, `--ignore-key-order`, `--pin-clock`, `--max-cases`, `--allow-dropped`, `--build`) | P3 (`--from-tests` P6, `--sandbox` P13) |
| `diff <unit-dir> [--json] [--redact]` | Replays every case against the port, groups mismatches, trend | P3 |
| `gate <unit-dir>` | Definition of done | P4 |
| `selftest` | Plants wrong ports and checks that diff and gate refuse each | P4 (each language as it lands) |
| `rules <repo> [--add]` | Corrected behavior that every later port keeps | P4 |
| `enable` / `disable <unit-dir>` | Switches callers to Go with one marked block, or back byte for byte; shadow mode | P5 (subprocess), P10 (cgo) |
| `bench <unit-dir>` | Original vs Go on recorded cases, bridge included, verdict | P5 |
| `report <unit-dir>` | `report/REPORT.md` + `report/card.svg` | P5 |
| `profile <repo> -- <workload>` | Hot functions under a real workload (node `--cpu-prof`, python cProfile; P8 adds ruby via `stackprof` if installed and PHP via Xdebug/SPX if installed; JVM via JFR in P9; others refused with the profiler to use instead, e.g. `perf`) | P6 |
| `go -- <workload>` | profile, bridge, record, TASK.md or `--agent`, build/diff/gate/bench/enable | P6 |
| `fuzz <unit-dir>` | Fresh inputs through both sides (`--save`) | P6 |
| `setup [--remove] [--dry-run]` | Skill + MCP config for Claude Code, Codex, Cursor, Gemini CLI, OpenCode | P7 |
| `mcp` | MCP server over stdio | P7 |
| `app record` / `front-door` / `wire` / `replay` / `drift` / `lift` | Whole CLI or HTTP server port | P12 |
| `obligations [--evidence] [--check]`, `obligations attest\|waive <id> --reason` | What the original offers, and what still blocks lift | P12 |

Global flags: `--json`, `--lang js|py|php|rb|java|kt|cs|c|cpp|rs`, `-q`. Exit codes: 0 = ok,
1 = verdict failed, 2 = usage error or not built yet, 3 = environment missing. A command not built
yet prints `go-anything: <cmd> is not built yet (phase N)` and exits 2.

---

## 3. On-disk layout in the user's repo (`<repo>/go/`)

```
<repo>/go/
  go.mod                    module goanything.local/<repo-basename>; go 1.23
  .gitignore                bin/  */.go-anything/  */harness/target/  */harness/bin/ */harness/obj/
  audit.jsonl               {"ts","cmd","unit","pass","detail","port_sha","cases_hash","tool_version"}
  RULES.md                  "- <rule>" lines
  obligations.json          P12
  decisions/NNNN-<slug>.md  ADRs (obligations attest/waive)
  internal/garuntime/       runtime copied from the tool's embed: value.go errors.go protocol.go clock.go convert.go
  bin/<unit>-worker         built workers
  <unit>/                   lower_snake of the unit path without extension
    go-anything.json        manifest (3.1)
    port.go                 THE PORT
    port_test.go            agent's tests (skeleton with one t.Skip test)
    dispatch_gen.go         generated adapters ("// Code generated by go-anything. DO NOT EDIT.")
    cmd/worker/main.go      generated: garuntime.Serve(<pkg>.Dispatch, "<lang>")
    cabi/                   P10/P11, C/C++/Rust only: generated //export file, built as c-archive
    harness/                compiled harness for C/C++/C#/Rust (generated, rebuilt by record)
    cases.jsonl  recorded-from.json  known-diffs.jsonl  gate-state.json  TASK.md
    bindings/               shim for enable (shim.mjs | shim.py | GoAnything.php | go_anything.rb | GoAnything.java | GoAnything.kt | GoAnything.cs | ga_<unit>.h + ga_<unit>_wrap.cpp | ga_bridge.rs)
    report/REPORT.md  report/card.svg
    .go-anything/           scratch: driver copy, run files, trend.jsonl, shadow.jsonl
  app/                      P12: main.go, routes_gen.go, wire.json, cases/, fallbacks.jsonl
```

`enable` edits original files only inside one removable block per file (and, for C/C++/Rust, one
block in the build file). `setup` edits only agent config under `$HOME`.

### 3.1 Manifest `go/<unit>/go-anything.json`

```json
{
  "format": "go-anything/manifest@1",
  "repo": "../..", "unit": "src/slug.ts", "lang": "js", "module_kind": "esm",
  "package": "slug", "end_state": "replace",
  "build": {"cmd": "", "classpath": [], "sources": [], "cflags": [], "project": ""},
  "exports": [{"name": "slugify", "go_name": "Slugify", "owner": "", "file": "src/slug.ts", "line": 3,
     "params": [{"name": "s", "hint": "string", "native": "string", "optional": false, "default": null, "out": false}],
     "returns_hint": "string", "throws": [{"type": "TypeError", "line": 9}],
     "mutates": [], "prints": false, "async": false}],
  "kept": [{"name": "onTick", "reason": "takes a callback"}],
  "messages": false, "float_tolerance": null, "ignore_key_order": false, "pin_clock": false,
  "tool_version": "0.1.0"
}
```

`owner` is the class for static methods (Java/Kotlin/C#/PHP/C++). `native` is the exact source
type (`int32_t`, `std::string`, `long`, `u8`, ...), and `hint` is the normalized one.

Go type mapping, `GoType(hint, native, lang)`:

| Source type | Go type |
|---|---|
| JS number | `float64` |
| Python int | `int64` (`*big.Int` when `--bigint`) |
| sized ints | the same width (`int32`, `uint8`, ...) |
| C `int`/`long` | `int32`/`int64` for the harness's platform data model (LP64) |
| float32/float64 | `float32`/`float64` |
| strings | `string` |
| bytes | `[]byte` |
| lists | `[]T` |
| dicts/objects | `*garuntime.Map` (ordered) |
| unknown | `garuntime.Value` |

Stub:
```go
func Slugify(s string) (string, error) { return "", garuntime.Unported("slugify") }
```
- A function that prints takes `out *strings.Builder` first.
- A mutated param or out-param becomes a pointer.
- These exports go to `kept`, with the reason printed: callbacks, env or module-state reads, instance returns, unsupported static types.

---

## 4. Recording format

### 4.1 Tagged value encoding

| Value | Encoding |
|---|---|
| null / None / nil / NULL ptr | `null` |
| bool, string | JSON as-is (non-UTF-8 C/PHP strings become `{"$t":"bytes","b64":...}`) |
| integer | JSON number without `.`/`e`. Beyond int64: `{"$t":"int","v":"<dec>"}`. JS: integral finite non -0 numbers only |
| float | JSON number that always has `.` or `e` |
| NaN, +Inf, -Inf, -0 | `{"$t":"nan"}` `{"$t":"inf"}` `{"$t":"-inf"}` `{"$t":"-0"}` |
| JS undefined / bigint | `{"$t":"undefined"}` / `{"$t":"bigint","v":"..."}` |
| bytes | `{"$t":"bytes","b64":"..."}` |
| date/time | `{"$t":"date","v":"<RFC3339Nano>"}` |
| map with non-string keys | `{"$t":"map","entries":[[k,v],...]}` |
| set | `{"$t":"set","items":[...],"ordered":bool}` (unordered sets are sorted by canonical text at record time) |
| tuple | `{"$t":"tuple","items":[...]}` |
| string-keyed object/dict/assoc array | JSON object, order kept. A PHP list-like array (keys 0..n-1) becomes a JSON array |
| object with its own `$t` key | `{"$t":"object","entries":[...]}` |
| class instance | `{"$t":"instance","class":"Foo","fields":{...}}` |
| function, cycle, regex, generator, pointer to struct | not encodable: the case is **dropped** and counted |

Go: `garuntime.Value` holds `nil, bool, string, Int, float64, float32, []Value, *Map, Bytes, Date, Undefined, Tuple, Set`.
`garuntime.Encode(v, lang)`: for js, an integral float64 encodes as an integer; for every other
language, floats always carry `.0`. Decoding uses `UseNumber()`.

### 4.2 `cases.jsonl` line (`go-anything/case@1`)

```json
{"v":1,"id":"slugify-0007","fn":"slugify","args":["Hello World"],"result":{"ok":"hello-world"},"args_after":["Hello World"],"stdout":"","source":"generated"}
```
- An error is `{"err":{"type":"TypeError","message":"..."}}`.
- `source` is one of `generated|given|tests|workload|fuzz`.
- For a static method, `fn` is `Owner.method`.

### 4.3 `recorded-from.json`

```json
{"format":"go-anything/recorded-from@1","fingerprint":"<fnv1a64>","files":3,"cases":212,"cases_hash":"<fnv1a64 of first N lines>","generated":256,"dropped":0,"nondeterministic":0,"tool_version":"0.1.0"}
```
- The fingerprint is FNV-1a 64 over the unit's files plus repo-local imports/includes (rel path,
  NUL, bytes, NUL, sorted), with enable blocks stripped.
- stale = the fingerprint changed. tampered = the first N lines changed (appending is ok).
- A missing file fails. 0 cases fails. `dropped>0` fails gate unless `--accept-dropped N`.

### 4.4 `record` steps

1. Run the driver's `exports` and compare with the manifest. If they differ, record says "run refresh".
2. Build the harness when the language needs one (Java/Kotlin: `--build`; C#: `dotnet build`; C/C++: `cc`/`c++`; Rust: `cargo build --release`). A build failure prints the last 25 lines.
3. `internal/gen` generates inputs with seed 1 from per-hint pools:
   - strings: `"" " " "a" "Hello World" "  x  " "İ" "ı" "K" "é" "a‍b" "١٢" " " "null" "0"` and a 300-char string;
   - numbers: `0 -0 1 -1 2 0.5 -1.5 1e21 2^53 2^53+1 NaN Inf -Inf`;
   - static ints: the type's min, max, min+1 and max-1 (overflow traps);
   - null where the type allows it; `[] [1,2,3] {} {"a":1}`; and declared defaults.

   Combinations are pairwise, capped by `--max-cases` (default 256/export). Regex traps are added when the file uses regex.
4. `--inputs f.jsonl` adds `{"fn","args"}` lines as `source:"given"`.
5. Run everything **twice** in fresh processes. Cases whose runs differ are dropped as nondeterministic (hint `--pin-clock`).
6. Secret scan: refuse when a value equals an env var's value whose name matches
   `(?i)token|passw|secret|credential|api[_-]?key|private[_-]?key` (value >= 8 chars), or matches
   JWT, PEM, `Bearer ` or `://user:pass@`. Name the case and the var, never the value.
7. Write `cases.jsonl` atomically, then `recorded-from.json`, then the audit event.

`--pin-clock` sets `GO_ANYTHING_PIN_CLOCK=2026-01-01T00:00:00Z;seed=1`. Each driver patches what
its runtime allows: JS `Date`/`Math.random`; Python `time`/`datetime`/`random`; Ruby `Time.now`/`Kernel#rand`
via prepend; PHP has no override, so it is unsupported and `doctor` notes this; JVM/.NET/C/C++/Rust
are unsupported unless the unit takes a clock param. The port uses `garuntime.Now()`/`garuntime.Rand()`.

---

## 5. Comparison semantics (`internal/compare`)

`func Compare(want, got Observed, o Options) *At`.
`Observed{Result cases.Result; ArgsAfter []value.V; Stdout string; Panic string}`.

- Channel order: `return vs throw` > `throw` (type) > `return` > `args_after` > `stdout`.
- Errors match on `type`. Messages are compared only with `messages:true` (`record --messages`).
  A Go panic never matches anything.
- Integer vs float kinds must match (`3` != `3.0`).
- Floats are bit-exact by default. NaN == NaN, and -0 != 0. With `float_tolerance t` (0 <= t < 1;
  above 1e-6 only with `--allow-large-tolerance`) they match when `|e-a| <= t*max(|e|,|a|,1)`.
  float32 values compare after rounding both to float32.
- Objects and maps: same keys in the same order unless `ignore_key_order`. Arrays and tuples
  ordered. Unordered sets are compared as multisets.
- Strings and stdout: exact bytes.
- known-diffs.jsonl `{"fn","args","actual","reason"}`: the case passes only with exactly
  `actual`. An entry that no longer differs fails gate.
- The first line of every verdict is `comparison: exact` or
  `comparison loosened: float tolerance 1e-9, key order ignored, 2 known differences, 3 inputs dropped`,
  followed by `error messages not compared: N` when relevant.
- `At{channel, path "$.items[2].name", kind value|type|kind|missing key|extra key|length|text, expected_type, actual_type, context{expected,actual}}`.
  Context is 16 chars per side, with the differing char wrapped in `[[ ]]`.
- Groups key on `(fn, channel, path without indexes, kind)` with a stable 6-hex id. The largest group prints first.
- Trend: `.go-anything/trend.jsonl` holds `{port_sha, passed, total}`. Three port edits with no
  gain set `stalled:true`, with the message "stop editing; show the user the mismatches".
- `--redact` shows `<type len=N sha256=8hex>`.

---

## 6. Protocols

**Worker (Go port side)** uses JSON lines.
- Request: `{"id":1,"fn":"slugify","args":[...],"pin":""}`.
- Response: `{"id":1,"result":{"ok":V}|{"err":{"type","message"}},"panic":"","args_after":[...],"stdout":""}`.
- `{"fn":"__exports"}` lists the names.

`Serve` sends `os.Stdout` to stderr and recovers panics per call, and the client applies a
timeout (10s default, `--timeout`). `garuntime.Errorf(typ, format, args...)` returns
`*garuntime.Error{Type, Msg}`, and any other error reports type `Error`. Client:
`worker.Start(bin string, env []string) (*Client, error)`, `Call(fn string, args []value.V) (Response, error)`, `Close() error`.

**Drivers (original side)** speak the same protocol in `serve` mode, so fuzz and bench treat both
sides alike. Driver subcommands:

| Subcommand | Purpose |
|---|---|
| `exports <unit>` | exports, params, hints, native types, defaults, throw sites, kept + reason |
| `record <unit> <inputs.jsonl> <out.jsonl>` | runs the inputs and writes case lines |
| `serve <unit>` | long-lived JSON-lines server |
| `bench <unit> <cases.jsonl> <shim> [passes]` | original in-process vs through the enable shim (which finds the worker binary), JSON stats |
| `capture <unit> <out.jsonl> -- <cmd>` | P6 for JS/Python (Node `--import` loader, Python `sitecustomize`), P8 Ruby (`RUBYOPT=-r`), PHP (`auto_prepend_file`). Not for compiled languages |
| `scan <repo>` | imports, regex use, env reads, routes, flags, fail sites (analyze + obligations) |

Drivers are embedded under `internal/lang/drivers/<lang>/` and copied to
`go/<unit>/.go-anything/`. They run through `internal/proc` with stdin closed, a timeout, `CI=1`,
`PYTHONHASHSEED=0` and absolute paths. Each driver carries its own small JSON codec, so it has no
dependencies: Java/Kotlin `Json.java`, C/C++ `ga_json.c`/`ga_json.h`. C# uses System.Text.Json,
and Rust's harness uses `serde_json` (fetched by cargo; doctor notes the network need).

For compiled harnesses (C, C++, C#, Rust) the `exports` step runs in Go (regex for C/C++/Rust;
for C# a reflection subcommand inside the harness). go-anything then generates the harness source
with one dispatch arm per export, builds it, and drives it in `record`/`serve` mode.

---

## 7. Gate: definition of done (`internal/gate`)

`Run(unitDir string, o Options) (*Outcome, error)`.
`Outcome{Pass bool; Loosening string; Checks []Check; Notes []string}`.
`Check{Name, Detail, Fix string; OK bool}`. The outcome is appended to the audit log, and a pass
updates `gate-state.json`.

| Check | Passes when |
|---|---|
| `recording` | recorded-from present, not stale or tampered; cases > 0; dropped == 0 or accepted; >= 1 case per export |
| `build` | `go build ./<unit>/...` succeeds |
| `gofmt` | `gofmt -l <unit>` is empty |
| `vet` | `go vet` is clean. staticcheck also runs when on PATH; otherwise a note says so |
| `tests` | `go test ./<unit>/...` passes with >= 1 non-skipped test, and test/assert counts are >= gate-state |
| `stubs` | no `garuntime.Unported(` left |
| `unsafe` | no `unsafe`, `import "C"` or `//go:linkname` in port files without `// SAFETY: <reason>` above (generated `cabi/` is exempt) |
| `literals` | no recorded result string (len >= 4) or number (>= 3 significant digits, excluding 0, 1, -1, 2, 10, 100) as a Go literal (go/ast BasicLit + `+` chains up to 6), unless it is in the original's source or the line has `// recorded-literal: <reason>` |
| `panics` | no `panic(` in a function whose export has err cases, unless the line has `// INFALLIBLE: <why>` |
| `errors` | every manifest throw-site type appears in >= 1 err case |
| `size` | port lines <= 3x the original's non-blank lines + 50 |
| `api` | worker `__exports` equals the manifest |
| `behavior` | every case matches, with known-diffs applied |
| `known diffs` | every entry still differs exactly |
| `spawns` | `os/exec` only if the original spawns processes |
| `overflow` | (static langs) a port of a fixed-width int function uses the same Go width (checked from signatures) |

Escape hatches are counted and printed. Loosening flags (only on the user's word), each shown on
the loosening line: `--accept-known-diffs`, `--accept-dropped N`, `--accept-smaller-tests`.

---

## 8. enable / disable / shadow

**Subprocess shim** (JS/TS, Python, PHP, Ruby, Java, Kotlin, C#). A block is appended to the
original file, written in that language's comment syntax:
```
// >>> go-anything:<unit> on -- remove with `go-anything disable go/<unit>`; do not edit inside
<rebinding lines>
// <<< go-anything:<unit>
```
| Language | Rebinding |
|---|---|
| JS ESM | `slugify = __gaBind("slugify", slugify)`. `export const` is refused and named |
| CJS | `module.exports.x = ...` |
| Python | module global |
| PHP | functions cannot be redefined, so enable renames each original `function f(` to `function __ga_orig_f(` **inside** the block markers and defines `f` calling the shim. disable restores byte for byte |
| Ruby | `define_method` / `singleton_class.prepend` |
| Java/Kotlin/C# | no rebinding: the original method's body is wrapped. The block sits at the method's first line: `if (GoAnything.on("<unit>")) return GoAnything.call(...)`. One block per method, all removed by disable |

Modes: `GO_ANYTHING_MODE=go` (default) | `shadow` (runs both, returns the original, logs to
`.go-anything/shadow.jsonl`) | `original`. `GO_ANYTHING_UNIT_<NAME>=original` sets this per unit,
and `GO_ANYTHING_TRACE=1` logs each call to stderr.

**cgo c-archive** (C, C++, Rust; P10/P11):
- `go/<unit>/cabi/cabi_gen.go` (package main) has `//export <original_name>` functions that
  convert C types and call the port. Built with `go build -buildmode=c-archive -o go/bin/libga_<unit>.a`, which also yields the header.
- C: a block at the top of the unit's `.c` file:
  `#ifdef GO_ANYTHING_ON` / `#define slugify __ga_orig_slugify` / `#endif`, so the original symbols are
  renamed and Go's export takes the name. A block in the Makefile or CMakeLists (detected)
  adds `-DGO_ANYTHING_ON` and links the archive plus `-lpthread -ldl`. If no build file is
  recognized, enable prints the flags and makes no build edit.
- C++: Go exports `extern "C"` symbols with a `ga_` prefix. A generated `ga_<unit>_wrap.cpp`
  defines the original C++ signatures (converting `std::string`/`std::vector`), and the `#define`
  rename block hides the originals.
- Rust: a `build.rs` block links the archive. A block in the unit's module renames each `pub fn f`
  body to call `ga_bridge::f` (extern "C"). `--bridge subprocess` uses a Rust subprocess shim instead.
- Shadow mode for cgo: an env check inside the generated wrapper calls both and logs, exactly like the subprocess mode.

**Both kinds**: enable refuses unless the last audit `gate` for the unit passed with the current
port sha and cases hash (`--force` overrides and is audited). disable restores every touched file
byte for byte (sha256-checked in tests).

---

## 9. Agent integration

- `skills/go-anything/SKILL.md` (own words):
  1. profile for speed;
  2. analyze, present the plan, **stop for approval and the end state**;
  3. bridge + record one unit (`--inputs`, `--from-tests`);
  4. read `rules` and the language file, port into port.go, refresh after signature changes;
  5. diff to N/N (fix the port, never the recording);
  6. gate;
  7. bench, then enable only on the user's yes;
  8. report and wait.

  It also says never loosen a verdict, and always quote the loosening line.
- `skills/go-anything/languages/{typescript,python,php,ruby,java,kotlin,csharp,c,cpp,rust}.md`:
  construct mapping and traps for each, e.g.:
  - JS: number vs int64; UTF-16 length vs runes.
  - Python: big ints; `%` sign; half-even `round`.
  - PHP: array semantics; loose comparison; `intdiv`.
  - Ruby: blocks and truthiness.
  - Java/Kotlin: int overflow wraps (Go wraps too, so keep widths); `String.length` is UTF-16; `HashMap` order; Kotlin null-safety.
  - C#: `decimal` (`kept` unless `--decimal-as-string`); culture-sensitive formatting (record with `InvariantCulture`).
  - C: UB inputs dropped; `char` signedness; `errno`.
  - C++: exceptions to errors; `std::map` order is sorted.
  - Rust: `Result` to `(T, error)`; `Option` to pointer/ok bool.
  - All: RE2 has no lookaround or backrefs, and `\w` is ASCII.
- `skills/go-anything/whole-app.md` (P12).
- **setup** writes idempotently under `$HOME` with `go-anything:begin/end` markers. `--remove`
  reverts and `--dry-run` prints:
  - Claude Code: copies the skill to `~/.claude/skills/go-anything/`, then `claude mcp add --scope user go-anything -- go-anything mcp` (or prints it if `claude` is not on PATH).
  - Codex: `~/.codex/config.toml` `[mcp_servers.go-anything]`, plus a block in `~/.codex/AGENTS.md`.
  - Cursor: `~/.cursor/mcp.json`, plus `~/.cursor/rules/go-anything.mdc`.
  - Gemini CLI: `~/.gemini/settings.json` `mcpServers`, plus a block in `~/.gemini/GEMINI.md`.
  - OpenCode: `~/.config/opencode/opencode.json` `mcp["go-anything"]={"type":"local","command":["go-anything","mcp"]}`, plus a block in `AGENTS.md`.

  JSON edits keep the user's other keys.
- Plugin files: `.claude-plugin/plugin.json`, `.claude-plugin/marketplace.json`, `.mcp.json`.
- **mcp**: hand-rolled JSON-RPC 2.0 over stdio (`initialize`, `notifications/initialized`,
  `tools/list`, `tools/call`, `ping`). Tools are the commands with `_` (`app_record`,
  `obligations_check`, ...), and each returns the command's JSON. Children never inherit stdout.
  There are no attest, waive or loosening tools.
- `llms.txt`: install, each command, the workflow, the agent rules, the limits, and the language table.

---

## 10. Whole apps (P12, language-agnostic)

- `app record --cli [--fixture dir] --cases cases.txt -- <cmd...>` copies the fixture fresh per
  case, with generated files prefilled with a marker. Output is `go/app/cases/<id>.json`:
  `{"format":"go-anything/app-case@1","kind":"cli","args":[],"stdin":"","env":{},"exit":0,"stdout":"","stderr":"","files":{"rel":{"sha256":"","text":""}},"removed":[],"effects":[]}`.
- `app record --http --start "<cmd>" --port N --requests reqs.jsonl [--fresh path] [--pace ms]`.
  JSON bodies are compared as values.
- `--effects http,smtp`: an HTTP sink and a minimal SMTP sink, with `--effect-env NAME=http-url|smtp-host`.
  `--db-dump "<cmd>"` stores the output after each case.
- `app front-door`: `go/app/main.go`.
  - CLI: wired matches from `wire.json` run in Go. Everything else execs the original with the
    same args, env, stdin and cwd, and is logged to `fallbacks.jsonl`.
  - HTTP: a mux for wired routes plus `httputil.ReverseProxy` to the original child.
- `app wire <unit|route>` requires a passing gate. `app replay` must be 100% and reports the
  fallback rate. `app drift` replays the original against its recording.
- `app lift` requires replay 100%, 0 fallbacks and an empty `obligations --check`. It regenerates
  without fallback (build tag `lifted`) and replays with `GO_ANYTHING_NO_ORIGINAL=1`.
- **obligations**: driver `scan` plus regex detect exports, CLI flags (argparse, click, commander,
  yargs, picocli, System.CommandLine, clap, getopt), routes (express, flask, fastapi, laravel,
  sinatra/rails, spring, asp.net, ktor, axum), env vars and fail sites. The registry is
  `go/obligations.json` `{id, family, file, line, status, cases}`. attest/waive (CLI only) write ADRs.

---

## 11. go-anything repo layout

```
go-anything/
  go.mod                         module github.com/bakhod1r/go-anything, go 1.23, requires only golang.org/x/sync
  cmd/go-anything/main.go
  internal/
    brand/ cli/ process/ fsutil/ sandbox/ layout/ audit/ doctor/ archtest/
    value/ cases/ compare/ manifest/ secrets/ gen/
    lang/        lang.go (Lang, Detect, Driver interface), discover_regex.go (C, C++, Rust, Kotlin, JS fallback),
                 drivers/{node/driver.mjs, python/driver.py, php/driver.php, ruby/driver.rb,
                 jvm/{Driver.java,Json.java}, dotnet/{Harness.csproj.tmpl,Harness.cs.tmpl},
                 c/{harness.c.tmpl,ga_json.c,ga_json.h}, cpp/harness.cpp.tmpl, rust/{Cargo.toml.tmpl,main.rs.tmpl}}
    bridge/      Bridge, Refresh, GoType, templates/, garuntime/ (embed), cabi.go (P10)
    lang/<id>/   one package per Language plugin (node, python, php, ruby, jvm, kotlin, dotnet, c, cpp, rust)
    worker/ record/ diff/ gate/ selftest/ rules/
    enable/      enable.go, block.go (marked blocks per comment syntax), shims/<lang>/*, cgo.go (P10), buildfile.go (Make/CMake/build.rs)
    bench/ report/ analyze/ (depmap.json: npm/pypi/packagist/rubygems/maven/nuget/crates -> Go, fit full|partial|none)
    profile/ goflow/ fuzz/ setup/ mcp/ app/ obligations/
  testdata/
    fixtures/{js-slug, ts-text, py-colors, php-slug, rb-words, java-strings, kt-strings, cs-strings, c-mathx, cpp-text, rs-parse, py-cli, js-server}
    ports/<fixture>/{good.go, off_by_one.go, wrong_error.go, literal_table.go, stub_left.go, panics.go, ...}
    fake-agent.sh
  e2e/e2e_test.go                //go:build e2e; per-language subtests skip with a reason when the runtime is missing
  skills/go-anything/            SKILL.md, languages/*.md, whole-app.md
  .claude-plugin/  .mcp.json  llms.txt  action.yml
  docs/  STATUS.md reference.md porting.md pitfalls.md faq.md install.md how-it-works.md languages.md whole-apps.md privacy.md assets/
  README.md LICENSE DECISIONS.md CLAUDE.md CONTRIBUTING.md SECURITY.md CODE_OF_CONDUCT.md .gitignore .goreleaser.yaml
  .github/workflows/{ci.yml,release.yml}  .github/ISSUE_TEMPLATE/{bug_report.yml,feature_request.yml,config.yml}  .github/pull_request_template.md
```

Fixture shape: each `testdata/fixtures/<lang>-*` has 2-4 exports, at least one that raises or
returns an error, one float or overflow-sensitive function, its own tests, and a `bench` entry
where profile supports the language.

**README structure** (all text ours):
1. Logo, title, tagline.
2. **Quick start**: an agent prompt block (go install, setup, `go -- <slow command>`, iterate to gate pass) and manual install.
3. Caution: recording runs the original. Tip: agents should read llms.txt.
4. **How it works**: our diagram, plus done = gate, tests become cases, whole apps, side effects, you decide.
5. **Languages** table (section 1 columns: Language | Runner | Bridge | Status).
6. **Commands** table ("(coming)" until built).
7. **Notes**: no telemetry, not affiliated, prior-art links.
8. **License**: MIT, ports are yours.

**Docs set**:
- `docs/STATUS.md`: date | language | target | cases | result | how checked.
- `DECISIONS.md`: D1 Go tool, D2 subprocess + cgo bridges, D3 tagged JSON, D4 errors by type, D5 stdlib first (x/sync only), D6 no telemetry, D7 no tree-sitter, D8 Rust as 10th language.
- `docs/pitfalls.md`, own words. Seed with: a missing check file fails; children never write to the MCP stdout; stdin closed and timeouts; absolute paths; secrets; stale fixtures hide writes; run twice; break the port once.
- `docs/reference.md` is the source of truth for commands, flags, formats and exit codes.
- `docs/porting.md`: the agent workflow.
- `docs/languages.md`: per-language runner, discovery, bridge and limits.
- `docs/faq.md`, `install.md`, `privacy.md`, `how-it-works.md`, `whole-apps.md`.
- `CLAUDE.md` for contributors: test commands; follow Engineering standards; no new deps without ADR; fail closed; every gate check needs a selftest plant; never commit or push.

---

## 12. Phases

Every phase ends green on `go vet ./... && test -z "$(gofmt -l .)" && go test ./...`. Runtime
phases also run `go test -tags e2e ./e2e/...` with that phase's runtimes installed, and log a line
in `docs/STATUS.md`. A language phase repeats the **language acceptance template** (LAT):

> LAT(lang):
> - `analyze` lists the fixture's exports, and `bridge` produces a package that builds with stubs.
> - `record` writes cases incl. >= 1 err case, byte-identical across two runs.
> - With `good.go`, diff is N/N and gate passes. With `off_by_one.go`, diff fails with grouped `At`.
> - `wrong_error.go` fails on `throw`.
> - `enable` runs the fixture's own tests against Go (`GO_ANYTHING_TRACE` shows calls), shadow logs a planted mismatch, and `disable` restores sha256.
> - `bench` prints a verdict. `selftest` includes the language.

### P0: Skeleton, doctor, log

Status: done (2026-12-02: all listed files, tests and acceptance items; golangci-lint, race and coverage green).
Files: go.mod, cmd/, internal/{brand,cli,process,fsutil,layout,audit,doctor,archtest}, ARCHITECTURE.md, .golangci.yml, Makefile,
.github/workflows/ci.yml (lint, race, cover, govulncheck), LICENSE, minimal README,
DECISIONS.md (D1-D8), CLAUDE.md, docs stubs.
Acceptance:
- `help` lists all section 2 commands, and unbuilt ones exit 2 with their phase.
- `doctor` lists all ten runtimes plus gofmt/staticcheck with Found/Fix (fake PATH test).
- process: ctx cancel or timeout kills `sleep 5` and its child (process group) in < 2s, stdin is closed, stdout and stderr are captured separately, and `ExitError` is matchable with errors.As.
- `make lint test race` pass, and archtest passes. WriteFileAtomic leaves no partial file when a write fails (test with a read-only dir).
- audit round-trip, and `log` prints events.

### P1: Value model, cases, comparison (pure Go)

Status: done (2026-12-02: all listed files, tests and acceptance items; golangci-lint, race and coverage green).
Files: internal/{value,cases,compare,manifest,secrets}.
Acceptance (table tests):
- Every row of 4.1 round-trips.
- Compare covers: ok vs err; message on and off; NaN; -0; tolerance; int vs float; float32
  rounding; key order; sets; args_after; stdout; panic.
- At path and context, and stable group ids.
- Verify: missing, tampered, appended, stale, empty.
- known-diffs, both directions.
- secrets: no value leaked in the message.

### P2: Go side + analyze/bridge/refresh/build/map for Node.js and Python

Status: done (2026-12-02: all acceptance items covered by unit tests and `go test -tags e2e ./e2e/...` with node and python3; lint, race and coverage green).
Files: internal/{lang (node + python drivers: exports, scan), codegen, analyze, worker}.
Acceptance:
- `analyze js-slug --json` (schema `go-anything/analyze@1`) and `-o plan.md`.
- `bridge` writes the section 3 layout, and stubs build. A second bridge refuses. A callback export goes to `kept`.
- py-colors gets int64/float64, and ts-text bridges.
- The stub worker answers `__exports`, and a stub call returns err type `Unported`.
- `refresh` after a signature edit builds. `map` lists the units.

### P3: record + diff (Node.js, Python)

Status: done (2026-12-02: all acceptance items covered by unit tests and `go test -tags e2e ./e2e/...` with node and python3; lint, race and coverage green).
Files: drivers `record`/`serve`, internal/{gen,record,diff}.
Acceptance (e2e):
- >= 50 cases incl. TypeError/ValueError. Identical across runs.
- `Math.random` cases are dropped, and `--pin-clock` keeps them.
- `--inputs` lines are `given`. A secret env var makes record refuse.
- good.go is N/N, and off_by_one exits 1 with groups. `--json` and `--redact` work.
- 3 no-gain edits give `stalled`. Float tolerance rules hold.

### P4: gate, selftest, rules

Status: done (2026-12-02: all listed plants, the gate checks, selftest for js and py, rules; gofmt, vet, race, e2e and golangci-lint green).
Acceptance:
- The good port passes, is audited, and writes gate-state.
- Each plant fails exactly its check (plus behavior when results change):
  - stub left
  - unsafe
  - literal table
  - panic
  - oversized
  - missing export
  - gofmt
  - vet
  - failing test
  - fewer tests
  - edited cases
  - deleted recorded-from
  - stale original
  - stale known-diff
  - unreached throw
  - os/exec
- `selftest` table exits 0 and names skipped runtimes. `rules --add` and `rules` work.

### P5: enable (subprocess shims JS/TS + Python), shadow, bench, report

Status: done (2026-12-02: LAT(js) and LAT(py) enable, shadow and bench lines, force, report and the spawn fallback covered by `go test -tags e2e ./e2e/...`; lint and race green).
Acceptance: LAT(js) and LAT(py) enable/bench lines. Also: enable before gate refuses, `--force` is
audited, report writes REPORT.md + card.svg (valid XML), and `GO_ANYTHING_SYNC=spawn` fallback works.

### P6: profile, go, fuzz, record --from-tests (JS/TS, Python)

Status: done (2026-12-02: profile, `go` with and without `--agent`, fuzz with `--save`, and `record --from-tests` for Node.js and Python covered by `go test -tags e2e ./e2e/...`; lint and race green).
Acceptance (e2e):
- profile lists the hot fn with calls, self and total, and advice ("port with callers" below ~50µs/call).
- `go` without an agent stops at stage `port` with TASK.md. After good.go, it reaches `done`.
  `--agent "sh testdata/fake-agent.sh" --rounds 2` reaches `done`.
- `--from-tests -- node --test` / `-- python3 -m unittest` add `tests` cases, and sources are sha256-unchanged.
- `fuzz --rounds 200` catches a plant the recording misses, and `--save` keeps verify ok.

### P7: setup, mcp, skills, llms.txt, docs

Status: done (2026-12-02: setup golden tests for all five agents with a temp HOME, MCP protocol and read-only tests, doctor agent items, the docs-coverage test, skill and language notes for typescript and python; lint and race green).
Acceptance:
- setup golden tests for all five agents with `HOME=t.TempDir()`: idempotent, `--remove` keeps user keys, `--dry-run` writes nothing.
- MCP: initialize, tools/list (all tools) and tools/call `map` give valid JSON-RPC, and a printing child leaves stdout clean.
- doctor shows agent and MCP status.
- A test fails if any command is missing from reference.md or llms.txt.
- languages/typescript.md and python.md are written.

### P8: PHP + Ruby

Status: done for Ruby (2026-12-03: LAT(rb), `--from-tests`, profile, go and fuzz covered by `go test -tags e2e ./e2e/...`). PHP is built and unit tested but unverified: no php runtime was available, so its e2e tests skip. Deviations: PHP discovery uses tokens only (no Reflection), PHP is not profiled (no Xdebug or SPX reader), Ruby is profiled with TracePoint instead of stackprof, and PHP enable renames the exports outside the block.
Files: drivers php/ruby (exports, record, serve, bench, capture, scan), shims `GoAnything.php`,
`go_anything.rb`, enable block rules for PHP (rename inside block) and Ruby (prepend), profile
hooks (stackprof/SPX when installed), languages/{php,ruby}.md, fixtures php-slug, rb-words.
Acceptance:
- LAT(php), LAT(rb).
- `--from-tests -- vendor/bin/phpunit` (skipped if absent) and `-- ruby -Itest test/*_test.rb` add tests cases.
- A PHP list array and an assoc array encode as array and object.

### P9: Java, Kotlin, C#

Status: done for Java (2026-12-07: LAT(java), `--build`, the int32 versus int64 overflow rule and full exception names covered by `go test -tags e2e ./e2e/...`). Kotlin and C# are built and unit tested but unverified: no kotlinc and no .NET SDK were available, so their e2e tests skip. Deviations: one `Driver.java` instead of Driver.java plus Json.java (it runs as a single-file program on JDK 17), the Kotlin shim is the Java one, no JFR profile, no `--from-tests` for the JVM languages and C#, C# discovery uses reflection in the harness instead of the Kotlin Metadata nullability.
Files: jvm driver (Driver.java + Json.java, Kotlin `*Kt` handling, Metadata nullability),
dotnet harness templates, shims GoAnything.java/.kt/.cs, method-entry enable blocks, JFR profile
(Java/Kotlin), languages/{java,kotlin,csharp}.md, fixtures java-strings, kt-strings, cs-strings
(each has an int-overflow function and a culture-sensitive or UTF-16 trap).
Acceptance:
- LAT(java), LAT(kt), LAT(cs).
- The `--build "<cmd>"` result is honored. Overflow cases match with an int32 port and fail with an int64 port (the `overflow` check).
- An exception type uses its full name.

### P10: C and C++ (+ cgo enable)

Status: done (2026-12-07: LAT(c) with a Makefile and LAT(cpp) with CMake via cgo, the dropped segfault, the `std::invalid_argument` type and `kept` for struct pointers, covered by `go test -tags e2e ./e2e/...`, on Apple clang and macOS arm64 only). Deviations: discovery reads the unit's function definitions, not a header; errno is an error of type `errno`, not an `args_after` element; the cgo mode is fixed at build time, so there is no original or shadow mode; the bench shim is the c-archive; no profile and no `--from-tests`; `std::vector<std::string>` does not cross the cgo bridge; Linux is untested.
Files: regex discovery for headers, harness templates and `ga_json.c`, codegen `cabi`, enable
`cgo.go` + `buildfile.go` (Make, CMake), the C++ wrapper generator, languages/{c,cpp}.md,
fixtures c-mathx (Makefile, out-param, errno, an overflow fn), cpp-text (CMake, std::string,
std::vector<int>, a throwing fn).
Acceptance:
- LAT(c), LAT(cpp) via cgo: the fixture's own test binary, rebuilt after enable, calls Go (trace),
  and disable plus rebuild restores the original (sha256 of the sources).
- A segfaulting input is dropped and counted. A C++ `std::invalid_argument` records the type
  `std::invalid_argument`. Unsupported types (struct pointers) go to `kept`.

### P11: Rust

Status: done (2026-12-07: LAT(rs) with cgo and with `--bridge subprocess`, `Err(ParseError::Empty)` recording `Empty` and a panic recording `panic`, covered by `go test -tags e2e ./e2e/...`, on rustc/cargo and macOS arm64 only). Deviations: discovery reads the public free functions of the file, not `pub mod` paths from `lib.rs`; the harness has no `serde_json` (its own JSON runtime); the cgo mode is fixed at build time, so there is no original or shadow mode (`GO_ANYTHING_MODE=original` at build time keeps the original); enable needs a `build.rs` with a plain `fn main() {`; a list of strings or booleans and `Option<bool>` do not cross cgo; no profile and no `--from-tests`; Linux is untested.
Files: regex `pub fn` discovery through `pub mod`, harness crate templates (`catch_unwind`), cabi
reuse, `build.rs` enable block, `--bridge subprocess` Rust shim, languages/rust.md, fixture rs-parse
(Result-returning parser, an Option fn, u8 overflow).
Acceptance: LAT(rs) with cgo, and enable/disable once more with `--bridge subprocess`.
`Err(ParseError::Empty)` records the type `Empty`, and a panic records `panic`.

### P12: Whole apps + obligations

Status: done (2026-12-07: app record --cli on py-cli with drift 0 then 1, the front-door at 100% fallback, wire lowering it, `--http` on js-server with `--fresh` and `--effects http` failing replay when the webhook is dropped, obligations check and waive ADR, and lift, covered by `go test -tags e2e ./e2e/...`). Deviations: `--fresh` is a boolean (a fresh copy and server per request) not a path; wire takes `--argv`/`--route` templates and `--unit --fn` rather than `<unit|route>`; the obligations scan is regular expressions only (no driver `scan`); `app record` is not sandboxed; lift's "original unavailable" is the `lifted` build tag plus an empty PATH and GO_ANYTHING_NO_ORIGINAL=1; the CLI front-door ignores stdin on a wired route; wired results must be plain values; no selftest plant for app; the generated app lives in `go/app/` as `main.go`, `exec.go`, `none.go`, `routes_gen.go`.
Files: internal/{app/**,obligations/**}, whole-app.md, docs/whole-apps.md, fixtures py-cli, js-server.
Acceptance (e2e):
- app record --cli on py-cli (6 cases), with drift at 0 and then 1 after an edit.
- front-door builds, and replay is 100% at 100% fallback. wire lowers fallback while staying at 100%.
- --http on js-server with `--fresh` and `--effects http`: dropping the webhook fails replay.
- obligations lists routes, env vars and fail sites. --check blocks, and waive writes an ADR.
- lift refuses with fallbacks and passes with everything wired and the original unavailable.

### P13: Sandbox, GitHub Action, verification runs

Status: sandbox built (internal/sandbox, `--sandbox` on record, fuzz, bench; macOS tested, Linux untested); action.yml not done. Verification runs were made and repeated after the fixes in D24 (docs/verification/SUMMARY.md): JavaScript (ms 2.1.3, change-case 5.4.4), Python (roman 5.1) and Ruby (shellwords 0.3.0) are Verified on 2026-12-07; PHP was not run (no runtime).
Files: `record --sandbox` (macOS `sandbox-exec` profile: no network, repo read-only, CPU limit;
Linux `bwrap`; doctor checks it), action.yml (a composite action that installs the release binary
and runs `gate` on every unit in `go/`).
Acceptance:
- The sandbox blocks a fixture socket open on macOS. Linux is marked untested in STATUS if it was not run.
- Verification runs logged in STATUS.md for vercel/ms (JS), CPython colorsys (Python), Ruby
  shellwords, and a Packagist lib (PHP). Only languages with a run become `Verified` in the README;
  the rest stay `Tested`.

### P14: Public repo readiness

Status: not done.
Files (all text original):
- README.md complete (section 11), with logo.svg and how-it-works.svg.
- LICENSE (MIT).
- CONTRIBUTING.md: setup, test commands, how to add a language (driver + LAT + languages md + fixture) or a gate check (+ selftest plant), and renaming the module path for a fork.
- SECURITY.md: GitHub private advisories; recording runs user code.
- CODE_OF_CONDUCT.md: Contributor Covenant 2.1.
- `.github/ISSUE_TEMPLATE/bug_report.yml` (version, OS, language, command, output, doctor output), `feature_request.yml`, `config.yml` (blank issues off).
- `.github/pull_request_template.md`: what/why, tests, selftest, docs.
- `.github/workflows/ci.yml` (extends the P0 workflow): ubuntu-latest + macos-latest, setup-go from go.mod; golangci-lint, `go test -race ./...`, the coverage gate, govulncheck, and `go build -trimpath ./cmd/go-anything`. An e2e matrix job per language family (node 22/24 + python 3.12; php 8.3 + ruby 3.3; temurin 21 + kotlin + dotnet 8; gcc/clang + cmake; rust stable) runs `go test -tags e2e -run <Family> ./e2e/...`.
- `.github/workflows/release.yml`: on tag `v*`, `goreleaser/goreleaser-action@v6` `release --clean`, `contents: write`.
- `.goreleaser.yaml` (version 2): CGO_ENABLED=0, linux/darwin/windows x amd64/arm64, ldflags `-s -w -X github.com/bakhod1r/go-anything/internal/brand.Version={{.Version}}`, tar.gz (zip on windows) with LICENSE and README, checksums, changelog.
- `.gitignore`: `/go-anything`, `/dist/`, `*.test`, `coverage.out`, `.go-anything/`, `.DS_Store`, `testdata/**/go/bin/`, `testdata/**/harness/{target,bin,obj}/`.

Acceptance:
- `goreleaser check`, and `goreleaser build --snapshot --clean` gives 6 binaries (skipped with a note if goreleaser is missing).
- actionlint passes, or the YAML parses when actionlint is absent.
- A hygiene test checks that every P14 file exists, that README mentions `rust-anything` only in
  the prior-art line, and that the repo has no `sponsor`, `buymeacoffee`, `trendshift` or `coderabbit` strings.
- **No `git init/commit/push`**. Publishing is the user's step.

---

## 13. Explicit non-goals

- Swift, Go, PowerShell and other languages beyond the ten. Android/iOS.
- Tree-sitter or any cgo inside the tool itself.
- JNI, P/Invoke, napi, PyO3-style in-process bridges for managed languages (the subprocess shim covers them; revisit if bench shows IPC dominates).
- `--batch` hot-loop classes, `new`/spec-first apps, `package`, `held-out`.
- Browser/UI apps. Only functions, CLIs and HTTP servers.
- Writing the port itself. The agent writes it.
- Telemetry, update checks, website, translations, sponsor or consulting sections.

## 14. Risks and mitigations

| Risk | Mitigation |
|---|---|
| Ten runtimes is a large surface for one coder | Strict language phases behind one Driver interface and the LAT template. Each phase ships alone, and README marks unbuilt items |
| Value semantics differ (JS number, UTF-16, PHP arrays, int widths, C# decimal) | Tagged encoding, kind-strict compare, native types in the manifest, overflow inputs, the `overflow` check, languages/*.md |
| Regex discovery misses C/C++/Rust signatures (macros, templates, generics) | Unsupported signatures go to `kept` with a reason. `--export name` forces one, with the signature given by `--sig "int32 f(string)"` |
| Enable edits in PHP/Java/C# method bodies are invasive | Marked blocks only, disable verified byte for byte, enable needs a passing gate, and shadow mode comes first |
| cgo link differences across platforms | `-lpthread -ldl` per OS table, c-archive only, CI on linux + macOS, and the subprocess fallback for Rust |
| IPC cost makes enabled ports slower | bench verdict, advice, and `go` will not enable slower ports without `--accept-slower` |
| A weak recording passes a wrong port | `--inputs`, `--from-tests`, workload capture, fuzz, the errors check, and per-export minimums |
| An agent games the gate | literals, tamper hash, fail-closed verify, test ratchet, audit, and the printed loosening line |
| Recording runs real code | Caution box, `--sandbox` (P13), secret scan |
| Looking derivative of the reference projects | Originality rules, P14 hygiene test, our own logo, words and code |
