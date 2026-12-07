# Decisions

Architecture decision records. Each has context, decision and consequences.

## D1: The tool is written in Go

Context: the tool ports code to Go, and users need a Go toolchain for the port anyway.
Decision: Go 1.23 or newer, stdlib first, `CGO_ENABLED=0`.
Consequences: one static binary through `go install` or goreleaser. `go/ast`, `go/format` and
`text/template` cover code generation and gate checks. The `go` directive in `go.mod` is 1.23 and
builds with newer toolchains (developed on 1.27). We use only language and library features that
exist in 1.23 (`iter`, `min`/`max`, range over int, `slices`).

## D2: Two bridges, subprocess and cgo

Context: an original in another language must be able to call the Go port after `enable`.
Decision: a persistent JSON-lines subprocess shim is the universal bridge for JS/TS, Python, PHP,
Ruby, Java, Kotlin and C#. Go `-buildmode=c-archive` is used where the caller already links object
code: C, C++ and Rust.
Consequences: no FFI package or compiler is needed for managed languages. IPC cost is measured by
`bench`, and `go` refuses slower ports without `--accept-slower`.

## D3: Tagged JSON values

Context: JSON cannot tell 3 from 3.0, and cannot carry NaN, infinities, -0, bytes, dates, sets,
tuples or non-string map keys.
Decision: values are plain JSON when JSON can say them exactly and a `{"$t": ...}` object otherwise
(`internal/value`, docs/reference.md). Integers and floats stay distinct kinds. Objects keep key
order. Unordered sets are sorted by canonical text on encode.
Consequences: recordings are lossless and byte-stable. Comparison is kind-strict.

## D4: Errors are compared by type

Context: error messages differ between languages and between library versions.
Decision: `err.type` is compared and the message is not, unless `--messages` is given.
Consequences: verdicts say "error messages not compared: N" so the weaker check is visible.

## D5: Standard library first

Decision: the only module the plan allows is `golang.org/x/sync` (errgroup), for the bounded
worker pools of diff, fuzz and record. It is not needed in P0 and P1 and is not in `go.mod` yet;
it is added with its first caller. Test helpers are stdlib only, with no `go-cmp`.
Consequences: a short supply chain, and `diffText`-style helpers in tests.

## D6: No telemetry

Decision: the tool makes no network calls of its own. Original code that the user records may.
Consequences: docs/privacy.md states this. `--sandbox` (P13) blocks network for recording.

## D7: No tree-sitter

Context: tree-sitter in Go needs cgo and a grammar per language.
Decision: discovery uses each language's own runtime where it has reflection, and regex for C, C++
and Rust headers.
Consequences: the binary stays static. Unsupported signatures go to `kept` with a reason.

## D8: Rust is the tenth language

Context: Rust has a growing share of library code, builds headless with cargo, and its C ABI makes
the cgo bridge natural. Swift was rejected because its toolchain is tied to macOS and Xcode.
Decision: Rust joins JS/TS, Python, PHP, Ruby, Java, Kotlin, C#, C and C++.

## D9: Layer rules, and where they bend

Context: the standards say infrastructure imports only model packages, yet `audit` needs atomic
appends from `fsutil`.
Decision: infrastructure packages may import model packages and other infrastructure packages
(never feature or top packages). Model packages stay strict: they import only earlier model
packages in the order `value`, `cases`, `compare`, `manifest`. `secrets` is infrastructure and may
read `value` and `cases`.
Consequences: `internal/archtest` encodes exactly this. A new package fails the test until it is
given a layer.

## D10: Tagged values are an interface of small types, not a struct

Decision: `value.V` is a sealed interface with one concrete type per kind (`Int`, `Float`, `List`,
`Object`, ...). Encoding and decoding are hand-written and deterministic.
Consequences: type switches are the dispatch mechanism. A nil `V` encodes as null. Decoding walks the
JSON token stream so key order and duplicate keys are seen, which `encoding/json` into a map would
hide.

## D11: Where recording integrity lives

Decision: `recorded-from.json` and `cases.Verify` live in `internal/cases`, next to the line format.
`Verify` takes an `fs.FS` rooted at the unit directory and the current fingerprint, and returns
errors wrapping `ErrMissing`, `ErrEmpty`, `ErrTampered` or `ErrStale`. Computing the fingerprint is
the job of `record` (P3).
Consequences: the model stays free of file-walking and import resolution, and verification is
testable with `testing/fstest`.

## D12: Known differences are judged, not just matched

Decision: `compare.Judge` returns Match, Mismatch, Known (the port differs exactly as the entry
records, error message included) or Stale (the entry exists but the port now matches the original).
Gate fails on Stale.
Consequences: an entry cannot silently outlive its reason.

## D13: Golden files and `-update`

Decision: golden tests use `internal/goldentest`, which defines the `-update` flag in the test
binaries that import it. `make golden` refreshes them. `go test ./... -update` would fail in
packages that do not define the flag, so the Makefile lists the packages.

## D14: P2 and P3 deviations

Decision: worker pools use the standard library (`sync`), so `golang.org/x/sync` stays out of `go.mod`.
`garuntime` repeats the tagged-value codec of `internal/value` because its copy lives in the user's
module and may import only the standard library. The language registry type is in `internal/lang`
and `Default()` is in `internal/lang/registry` (a plugin cannot be imported by the package it imports).
`Runner.Record` returns one outcome per input and `record` does the two passes. JS discovery is
regex plus runtime reflection; the TypeScript compiler API is not used. The pairwise generator is
deterministic and needs no seed. Long-lived children use `process.Start`.
Consequences: fewer dependencies; documented limits for JS regex discovery.

## D15: P4 and P5 decisions

Context: the gate, selftest and the subprocess shims needed choices the plan left open.
Decisions:
- The block markers are `>>> go-anything:<unit> on` and `<<< go-anything:<unit>` in the language's
  comment syntax (PLAN section 8). `record.BlockBegin` and `BlockEnd` match those prefixes, and the
  drivers strip the block before they read a unit, so the fingerprint and the discovered exports do not
  change when a unit is enabled. `record` and `bench` run the original with `GO_ANYTHING_MODE=original`.
- Enable records the original's sha256 and whether it added a final newline in
  `.go-anything/enable.json`, and disable checks against it.
- JavaScript shim: one persistent worker called synchronously through two named pipes opened by
  `/bin/sh` (macOS and Linux); `GO_ANYTHING_SYNC=spawn`, a missing `mkfifo` or Windows use one
  `spawnSync` per call. Python uses a pipe and `readline`. A broken or missing worker raises; it never
  falls back to the original silently.
- Pinned randomness: `garuntime.NewRand` under `GO_ANYTHING_PIN_CLOCK` is the Node.js driver's
  mulberry32 generator, and both drivers restart the sequence for every call, so a pinned recording does
  not depend on call order. `diff` pins the worker when the manifest says `pin_clock`. Only Node.js
  originals can be matched; a Python port cannot reproduce `random`.
- `selftest` embeds copies of the fixtures and ports (`internal/selftest/testdata`, refreshed by
  `make assets`, checked by a test) so the installed binary can run it. The gate checks `gofmt` in
  process with `go/format`, and treats a `staticcheck` that cannot run (for example built with an older
  Go) as a note, not a failure.
- `bench` adds a `<shim>` argument to the driver subcommand: the driver times the original and then the
  shim, and Go times the worker alone. A slower port is a verdict, not an error.
- A compile error also fails `vet`, `tests` and `api`, because those need the package to build; its
  plant expects all four, and `behavior` is skipped.
Consequences: every gate check has a plant except `overflow`, which waits for a language with
fixed-width integers and is covered by a gate test with a fake C unit.

## D16: P6 and P7 decisions

Context: profile, go, fuzz, capture, setup and mcp left several choices open.
Decisions:
- Profiling is done by the language's own runtime, injected through the environment so any workload
  command works: `NODE_OPTIONS=--cpu-prof` plus `NODE_V8_COVERAGE` (exact call counts) for Node.js, and
  a `sitecustomize.py` on `PYTHONPATH` that runs `cProfile` for Python. A workload that never starts
  that runtime (a shell script that runs a binary) shows nothing.
- `record --from-tests` captures through the same kind of hook (`--import` preload with module hooks that
  rewrite the unit's exports in memory; `sitecustomize.py` that wraps on import). Nothing on disk
  changes. Python calls with keyword arguments and JavaScript `export { a }` lists are not captured.
- `go` enables the port by default, because enabling is part of the one-command flow in PLAN section 2;
  `--no-enable` stops before it. It stops at stage `port` with exit 0 when no agent is given (the next
  step is the user's), and with exit 1 when a verdict failed (gate, bench, or an agent that ran out of
  rounds). A slower port needs `--accept-slower`. The agent command is split into words with quotes and
  run without a shell.
- `fuzz --save` appends the mismatching inputs with the original's answer to `cases.jsonl`; the
  recording check already accepts appended lines, so `recorded-from.json` is not rewritten. Fuzz is
  strict (no known differences) and sequential: one original session and one worker, since the
  bounded pool of PLAN would add little at 200 inputs per export.
- `setup` never reads the real home: the home directory is a parameter (`cli.Env.Home`), and an empty one
  refuses. Shared text files get a `go-anything:begin/end` block, shared JSON files get one key and are
  otherwise left as they are (keys are re-sorted when the file is rewritten); a JSON file with comments
  is refused. The Claude Code MCP entry goes through `claude mcp`, behind an interface so tests never
  run it.
- The MCP server is read-only unless started with `--write`. Read-only tools are `version`, `doctor`,
  `log`, `analyze`, `map`, `rules` (list) and `selftest`. Tool calls refuse every flag that loosens a
  verdict or runs a command the user did not write, and arguments that start with a dash. `setup` and
  `mcp` are not tools.
- The skill is embedded from `skills/go-anything` by a root package `skills`, so `setup` works from an
  installed binary.
Consequences: the plan's `bench` entry for fixtures is covered by `go`; the Python profile and capture
hooks assume no other `sitecustomize` earlier on the path.

## D17: P8 decisions (Ruby and PHP)

Context: both languages needed choices the plan left open, and no PHP runtime was available.
Decisions:
- Ruby units are files of top-level `def`s. Discovery is Ripper only; types come from YARD tags and
  literal defaults, otherwise `any`. Binding prepends a wrapper module to `Object` (the plan's
  "prepend") and reaches the original through `super`. Profiling uses a TracePoint hook instead of
  `stackprof`, which needs a gem and has no call counts. Ruby cannot pin the clock or random numbers.
- PHP discovery is token based and never runs the unit; Reflection is not used. PHP cannot redeclare a
  function, so `enable` renames each export to `__ga_orig_<name>` in the original, and the block (at the
  end of the file) declares wrappers. The rename is outside the marked block, so `record.StripBlock`,
  the drivers and `disable` all reverse it with one pattern. Units with by-reference exports, a closing
  `?>` tag or namespaced functions are refused or kept. PHP recording calls from a non-strict driver, so
  scalar coercion applies. PHP is not profiled: Xdebug and SPX output is not read.
- PHP is marked "tested only, unverified" everywhere (README, languages.md, llms.txt, STATUS) because its
  driver, shim, capture hook, ports and e2e tests have never run against php. Its e2e tests skip with
  "php is not installed".
Consequences: the first run on a machine with PHP is the real test and may find bugs.

## D18: P9 decisions (Java, Kotlin, C#)

Context: the JVM languages and C# cannot rebind a method from outside, have fixed-width integers, and
only a JDK was installed.
Decisions:
- One driver, `Driver.java`, serves Java and Kotlin. It is a single-file source program (works on JDK 17),
  holds its own JSON codec instead of a second `Json.java`, compiles a stripped copy of a Java unit with
  the JDK compiler (`-parameters`) and loads it. A Kotlin unit is loaded from the class the user's build
  made (`<File>Kt`), with names, types and defaults read from the source by regex, because kotlinc and
  `kotlin-reflect` are not assumed. `--build "<cmd>"` is the way to compile; it runs without a shell.
- Enable inserts a guard at the entry of each exported method (marked whole lines, so disable is a byte
  exact removal). The shim is a Java class `goanything.GoAnything` that the user's build must see (a
  source root); Kotlin uses the same class, C# has `GoAnything.cs`. Shadow mode runs the original through
  reflection with a thread-local re-entry flag. Exports that change their arguments are refused.
- Fixed-width integers: `lang.IntWidth` maps a native type to a Go type; `GoType`, the dispatch
  converters, the generator's integer pools (fitted to the width, plus its boundaries) and the existing
  `overflow` gate check all use it. Floats stay `float64`. A reference parameter (String, arrays) is never
  null in recordings; only boxed numbers and Kotlin `T?` are nullable.
- The error type of the JVM and .NET is the full class name; throw sites are resolved to full names by
  trying imports, the unit's package and common packages.
- C# runs a generated harness project through `dotnet run`, one unit at a time (`GO_ANYTHING_UNIT`),
  with `InvariantGlobalization`. `decimal` is kept. The script runner gained companion files, an
  after-driver argument list and a per-unit environment variable for it.
- Kotlin and C# are marked "tested only, unverified" wherever they are listed, because nothing for them
  was ever compiled or run. The JVM languages and C# have no profiler and no `--from-tests` yet.
Consequences: the first run with kotlinc or dotnet is the real test.

## D19: P10 decisions (C and C++ through cgo)

Context: C and C++ callers link object code, so the subprocess shim is the wrong bridge, and the tool must
stay a static binary.
Decisions:
- cgo is used only in text the tool writes into the user's repo (`go/<unit>/cabi/cabi_gen.go`, built with
  `go build -buildmode=c-archive`), never in the go-anything binary: no Go file of the tool imports "C",
  which `internal/archtest` checks, and `CGO_ENABLED=0` builds of the tool are unchanged. The generated
  package has the build tag `cgo`, so the worker build (`CGO_ENABLED=0`) skips it.
- Discovery is regular expressions over the unit's own non-static top-level function definitions (it works
  without a header, and the bodies give errno, printing and `throw` sites). A pointer followed by an integer
  named like a length is one list parameter; a pointer to a scalar is an out-parameter; everything else is kept.
- The harness `#include`s the unit, so it can be compiled against any build; each call runs under a signal
  handler (a crash is a drop) and with stdout captured through a temporary file. The JSON reader and writer
  is our own C file, as the plan says.
- errno is reported as an error of type `errno` whose message is the number, and the call's return value is
  dropped. This replaces the plan's extra `args_after` element, which a Go port cannot produce naturally.
- Enable is a build-time switch: a block at the top of the unit renames the originals while `GO_ANYTHING_ON` is
  defined, a Makefile or CMake block defines it and links the archive. Original and shadow modes do not exist
  for cgo (an unresolved weak reference to the original is not portable); trace does. The c-archive is the
  shim `bench` receives; bench times the harness once against the original and once built against the archive.
- C++ errors cross as status-style exports (`ga_<name>`) and a generated wrapper rethrows them as the matching
  `std::` exception. Integer widths follow LP64 (`long` is `int64`).
- The `overflow` check now expects `*intN` for an out-parameter.
Consequences: Linux, `gcc`, and Windows are untested; `std::vector<std::string>` and classes are not bridged.

## D20: Rust through a build.rs cfg and a bridge module

- Discovery is a regular expression over the public free functions of the unit file, depth zero. The harness
  crate has no external crates: a small JSON runtime is copied in, so go-anything needs no network or `serde_json`.
- Errors: a `Result<_, E>` records the Debug text of the error up to the first `(`, `{` or space as its type; an
  `Err(String)` records `String`; a panic (caught with `catch_unwind`) records `panic`. `Option<T>` is a return only.
- Enable edits two files. The unit gets a guard `#[cfg(go_anything)] { return ga_bridge::f(..); }` at the entry of
  each export and a `mod ga_bridge` block that `include!`s a generated bridge with the original signatures. `build.rs`
  sets `cargo:rustc-cfg=go_anything` (and links the c-archive for cgo) unless `GO_ANYTHING_MODE=original`. This keeps
  the original source compiling unchanged when the cfg is off, and needs no Cargo.toml change.
- `--bridge cgo` (default) reuses the cabi export style of C++ with out-pointers; `--bridge subprocess` speaks the
  JSON line protocol to the worker and needs no cgo. Rust is never needed at run time by go-anything itself.
Consequences: a crate without a `build.rs` must add an empty one; lists of strings or booleans and `Option<bool>`
cross only the subprocess bridge; Linux and Windows are untested.

## D21: recording hash is sha256 and covers appended lines

- `cases_hash` is the sha256 of the first `cases` lines. The old FNV-1a 64 hash could be forged, so a recording that
  still has the 16-digit hash is refused with `ErrLegacyHash` (also `ErrStale`): run `record` again. Chosen over
  reading old manifests silently, because a forgeable hash cannot prove the cases were not loosened.
- `fuzz --save` appends cases and records `appended` (count) and `appended_hash` (sha256 of those lines) in
  `recorded-from.json`. `Verify` requires the line count to equal `cases + appended` and the appended hash to match,
  so a hand-appended loosened case is tampering. The file format name stays `recorded-from@1`; both new keys are optional.
Consequences: recordings made before this change must be re-recorded once.

## D22: sandbox for the original code

- `internal/sandbox` turns a small `Policy` (network, writable dirs, env allowlist, CPU and memory and time
  limits, output cap) into a rewritten `process.Spec`. macOS uses `sandbox-exec` with a generated profile (allow
  default, deny network, deny file writes except the writable dirs); Linux uses `bwrap` (read-only root, unshared
  net). `unshare` alone does not isolate files, so it is reported as not sandboxed. Without a backend only
  `ulimit` limits apply.
- `process` knows nothing about it: a `Wrapper` rides on the context (`process.WithWrapper`) and applies to every
  `Start` and to `Run` specs marked `Original`. Builds and test commands are not marked, so they keep full access.
  No wrapper in the context means no change.
- Default is `--sandbox auto`, fail-visible: the notice goes to stderr and a `<cmd>:sandbox` audit event records
  whether isolation was in force. `strict` refuses without a backend; `off` is allowed but is announced the same way.
  Chosen over a silent fallback so a user cannot believe a run was isolated when it was not.
- Reads are not restricted (interpreters need the whole system), memory limits are not applied on macOS (`ulimit -v`
  is refused), and the output cap covers one-shot `Run` commands, not the worker protocol stream.
Consequences: Linux is untested; a unit that writes next to its source fails under the sandbox until `--sandbox off`.

## D23: whole apps through a generated front-door and recorded cases

- An app case is a recorded interaction (CLI: args, stdin, env, exit, stdout, stderr, changed files; HTTP: request,
  status, content-type, body, effects). The original runs in a fresh copy of the fixture per case, twice, and a case
  that differs between the two runs is refused. Paths to the work copy are normalized to `$WORK`.
- The front-door is generated Go in `go/app/`: a static runtime plus a table of wired routes that call a unit's
  generated `Dispatch`. Everything else execs the original (CLI) or reverse-proxies to a child server (HTTP), and each
  pass-through is logged. The `lifted` build tag swaps `exec.go` for `none.go`, so a lifted program contains no code
  that can start the original. Lift also replays with an empty PATH and `GO_ANYTHING_NO_ORIGINAL=1`.
- Wiring needs a passing gate for the unit's current port and recording (the same audit check `enable` uses). A port
  error falls back to the original, so a wired route can only be more complete, never less.
- Effects (HTTP and SMTP sinks) are part of the case. A wired route that does not make an effect the original made
  fails replay, which is the point.
- Obligations are found by regular expressions over source files, language-agnostic and shallow on purpose; evidence
  links them to recorded cases. attest and waive (CLI only, `--reason` required) write ADRs and audit events; the MCP
  server refuses them, and `app` is not an MCP tool.
Consequences: detection misses unusual shapes; `app record` runs the original without the sandbox; Linux is untested.

## D24: fixes from the third-party verification runs

- The sandbox policy gets the unit's own `.go-anything` directory as an extra writable path, resolved through symlinks;
  the rest stays read-only. The drivers write run files there, which for a real repo is outside the temp directory.
- Drivers stop a call at `GO_ANYTHING_CALL_TIMEOUT` seconds (default 5): Python with a SIGALRM that raises a
  `BaseException` subclass, Ruby with `Timeout` and its own exception class, Node with a `vm` timeout for sync code and a
  timer for promises. The result is a drop, counted like a C crash, so a hang costs one input and not the recording.
  `record --exclude <export>` is the user's escape; the list is stored in recorded-from.json (`excluded`) and the gate
  reports it instead of failing the per-export case count. Over MCP the flag is refused.
- Python records an exception class with its module unless it is a builtin (`roman.OutOfRangeError`). The shim looks the
  short name up in the unit's namespace first, so callers that catch the unit's class still catch it in go mode. The gate's
  throw-site check accepts a qualified recording for a bare name (`.Name` or `::Name` suffix).
- Refresh keeps what a person changed in a manifest: a parameter stays optional once marked, and a hand-set hint or
  default is not replaced when the parameter names have not changed. `bridge` fails with `no exports found` (and writes
  nothing) when discovery finds none, and says what was kept and why.
- JS: a parameter used as `p?.x`, `p ?? y`, `p === undefined` or `p == null` is optional; `module.exports = function () {}`
  is exported under its own name or the file or directory name. Rest parameters are still kept (the Go dispatch has no
  variadic form). Ruby: `def self.x`, `class << self` bodies and `module_function` methods are exports named
  `Owner.method`; enable routes them with `GoAnything.bind_module` (a prepended module on the owner's singleton class), so an alias made before the shim loads still runs the original.
- `analyze` does not load files named like tests (`test.js`, `tests.js`, `spec.js`, `*_spec.rb`, `test_*.rb`) and warns
  about `sys.argv`, `process.argv`, `ARGV` and printing.
- `gate --accept-size` waives the size limit, the owner's decision, listed on the loosening line, refused over MCP.
- Reruns after these fixes: `enable` also rebinds a CommonJS module that is a function (`module.exports = __gaBind(...)`),
  a left-out JS argument reaches the port as undefined (not null), and a Python function that reads the command line
  (`sys.argv`, a bare `parse_args()`, a parameterless `main`) is kept. On that evidence JavaScript, Python and Ruby are
  Verified (docs/verification/SUMMARY.md); the rest stay Tested.
- `doctor` reports a tool whose `--version` fails as not found, with the path; `diff` does not call a full pass stalled.
Consequences: JS rest parameters remain open; the verification is one run per package on one machine; weak generated inputs (finding 9) are not addressed.

## D25: stronger generated inputs (finding 9 of the verification runs)

- The verification ports passed recordings of "", "a" and "Hello World" and failed only on hand-made inputs: Unicode
  case mappings (final sigma, U+0130, the sharp s), blanks, large and nested values, NaN and Infinity in lists, floats near
  exponent switches. The string pool now holds those (and tab and newline blanks, no-break and byte-order-mark spaces, an astral
  character, a NUL for languages whose strings can hold one, word shapes such as `fooBar` and `FOO_BAR`), the float pool
  ties, `1e20` and `1e-7`, the `any` pool a mixed list and a nested object (and `undefined` for JavaScript), the list pool a
  24-element list, the int pool more boundaries.
- String literals and regular-expression words found in the unit's own source join the string pool (the first 24 in sorted
  order, so the same source gives the same inputs). Nothing random is used: the same unit and options give the same recording.
- Pairwise generation now queues pairs by diagonal, round robin over parameter pairs, so a case limit no longer cuts off the
  last values of a pool, which is where the unusual values sit.
- Evidence: on the real change-case unit, a generated-only recording (no `--inputs`) fails a port that uses Go's own
  ToLower (final sigma) and one without the sharp s rule, and passes the verified port and the gate (size limit unchanged).
  `e2e/p15_test.go` keeps a self-contained version of this.
Consequences: recordings of existing units are larger and change. The new inputs found real gaps in four fixture ports (js-slug did not decompose the dz digraph, py-cli slugify and shout missed U+0130 and the sharp s, js-server order overflowed int64); the ports were fixed, never the recordings. Astral characters are only generated for Python and Ruby, since cutting a UTF-16 or UTF-8 string inside one makes a result that cannot be recorded.

