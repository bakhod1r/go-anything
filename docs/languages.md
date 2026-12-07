# Languages

Each language gets its runner, discovery, bridge and limits here when its phase lands.

## JavaScript and TypeScript (Node.js)

Runner: `node` (22.18 or newer for `.ts` units). Bridge: a persistent subprocess shim,
`go/<unit>/bindings/shim.mjs`. `enable` rebinds each export with one block at the end of the unit:
`export function` and `export let` work, `export const` is refused by name, and CommonJS units
rebind `module.exports` (they load the ESM shim with `require`, which needs Node 22.12 or newer).
The shim keeps one worker alive and calls it synchronously through two named pipes (macOS and Linux);
`GO_ANYTHING_SYNC=spawn` starts the worker for every call instead, which is slower and works everywhere.
A parameter is optional when it has a default or the body treats it as missing (`x?.y`, `x ?? z`,
`x === undefined`, `{ ...x }`); `module.exports = function () {}` is exported under the file or directory name.
Rest parameters and callbacks stay in the original. A call that runs longer than `GO_ANYTHING_CALL_TIMEOUT` seconds (5) is dropped.

Status: **Verified** for JavaScript on 2026-12-07: ms 2.1.3 (`index.js`) and change-case 5.4.4, the full loop
with every step passing (docs/verification/). TypeScript shares the driver but has only fixture tests: **Tested**.

## Python

Runner: `python3`. Bridge: `go/<unit>/bindings/shim.py`. `enable` rebinds each function as a module
global. Keyword arguments are mapped to positions; keyword-only parameters and `**kwargs` calls
go to the original. The block runs at the end of the module, after any `if __name__ == "__main__"`
code of the unit.
A class a unit defines is recorded with its module (`roman.OutOfRangeError`) and the shim raises that class. A call that
runs longer than `GO_ANYTHING_CALL_TIMEOUT` seconds (5) is dropped. A function that reads the command line (`sys.argv`, a bare `parse_args()`, a parameterless `main`) stays in the original.

Status: **Verified** on 2026-12-07: roman 5.1 (`src/roman.py`), the full loop, and the project's own 8 tests pass in go mode (docs/verification/).

## Profile and capture hooks

| | JavaScript, TypeScript | Python |
|---|---|---|
| `profile` | `--cpu-prof` and `NODE_V8_COVERAGE` through `NODE_OPTIONS` | `cProfile` through a `sitecustomize.py` on `PYTHONPATH` |
| `record --from-tests` | `--import` preload plus module hooks; `export function` and `export const`, and CommonJS `module.exports` | `sitecustomize.py` that wraps the unit on import |
| Limits | `export { a, b }` lists are not wrapped; a test runner that isolates nothing from `NODE_OPTIONS` is not captured | calls with keyword arguments are not captured; a venv with its own `sitecustomize.py` earlier on the path hides ours |

## Ruby

Runner: `ruby` (3.1 or newer). Discovery: Ripper over the unit's top-level `def`s, with YARD tags
for types; classes, modules, `*args`, keyword arguments, blocks, `yield`, globals and `ENV` reads
are kept with a reason. Bridge: `go/<unit>/bindings/go_anything.rb`; `enable` appends a block
that calls `GoAnything.bind`, which prepends a wrapper module to `Object`. Profile: a TracePoint
hook through `RUBYOPT`. `--from-tests`: a `method_added` hook that wraps the exports when the unit
defines them; keyword calls are not captured. Error type is `e.class.name`. Ruby originals cannot
be pinned (`--pin-clock` does nothing), so `rand`, `Time.now` and `shuffle` cases are dropped.
`def self.x`, `class << self` and `module_function` methods are exports named `Owner.method`, and `enable` routes them with `GoAnything.bind_module`; instance methods stay in the original. A call that runs longer than `GO_ANYTHING_CALL_TIMEOUT` seconds (5) is dropped.
Status: **Verified** on 2026-12-07: shellwords 0.3.0 (`lib/shellwords.rb`, the real file), the full loop (docs/verification/). The gem ships no tests, so enable was checked with a caller script. Limit: `String#shellsplit` calls `Shellwords.split` through an alias made before the shim loads, so that one entry point still runs the original; the three module methods run in Go. The fixture `rb-words` is also in the e2e suite, on Ruby 4.0.

## PHP

Status: tested only, unverified: no PHP runtime was available when it was built, so none of it has
been run. Runner: `php` (8.1 or newer). Discovery: tokens (`PhpToken`), docblock tags for types,
`throw new` sites; namespaced functions, classes, variadics and callables are kept. Bridge:
`go/<unit>/bindings/GoAnything.php`. PHP cannot redeclare a function, so `enable` renames each
export in the original to `__ga_orig_<name>` (outside the marked block; `disable` and the
fingerprint undo it) and the block declares wrappers. A unit that ends with `?>`, declares an export
twice or has an export with a by-reference parameter is refused. `--from-tests`: an
`auto_prepend_file` that swaps the `file` stream wrapper to rewrite the unit in memory. `profile`
is not built (Xdebug and SPX output is not read yet). Error type is `get_class($e)`. A PHP list
array records as a JSON array and an associative array as an object. The fixture is `php-slug`; its
e2e tests skip with "php is not installed".

## Java

Runner: a single-file source program run with `java` (JDK 17 or newer) that compiles a copy of the unit
with the JDK compiler and reflects over its public static methods. `record --build "<cmd>"` compiles
the project first. Bridge: a guard at the entry of each exported method (marked lines, so `disable`
restores the file byte for byte) plus `go/<unit>/bindings/goanything/GoAnything.java`, which must be on
your source path. Fixed-width integers: `int` is `int32`, `long` is `int64`; the `overflow` gate check
refuses a port with another width. Error type is the full class name. Not built: `profile` (JFR) and
`record --from-tests`. Status: tested by the fixture `java-strings` and the e2e suite, on JDK 25.

## Kotlin

Status: tested only, unverified: no Kotlin compiler was available. Same driver and shim as Java, against
the `<File>Kt` class the user's build produced (`--build`); names, types and defaults are read from the
`fun` declarations. Guards are Kotlin code; expression-bodied functions are refused. Discovery is unit
tested against a Java stand-in for the compiled class.

## C#

Status: tested only, unverified: no .NET SDK was available. A generated harness project (`dotnet run`,
.NET 8) compiles the unit and the shim and reflects over its public static methods, with
`InvariantGlobalization`. Bridge: guards at method entry and `go/<unit>/bindings/GoAnything.cs`. `decimal`
is kept. Fixed-width integers follow the C# names (`int` is `int32`, `uint` is `uint32`). Not built:
`profile` and `record --from-tests`.

## C and C++

Runner: a generated harness (`harness.c` or `harness.cpp`, a small JSON reader and writer, a main loop)
that `#include`s the unit, built with `cc` (C11) or `c++` (C++17) and driven in record, serve and bench
mode; flags through `GO_ANYTHING_CFLAGS`, extra sources through `GO_ANYTHING_SOURCES` (one path or a JSON array), a pre-build with
`record --build`. Discovery: regular expressions over the unit's non-static top-level functions (no tree-sitter);
unsupported types (struct pointers, writable buffers, varargs, templates) go to `kept` with a reason. A call
that crashes is dropped and counted; a C++ exception records its demangled type. Bridge: cgo. `enable` builds
`go/bin/libga_<unit>.a` (`go build -buildmode=c-archive`), puts a `#ifdef GO_ANYTHING_ON` rename block at the
top of the unit and a block in the Makefile or CMakeLists.txt that defines the macro and links the archive; the
original's own build then calls Go. There is no original or shadow mode (it is decided at build time) and no
profile or `--from-tests`. cgo is used by the generated port only: the go-anything binary stays static.
Status: tested by the fixtures `c-mathx` (Makefile) and `cpp-text` (CMake) and the e2e suite, with Apple clang on
macOS arm64; Linux and other compilers are not verified.

### Rust

Runner: a generated harness crate (`go/<unit>/harness/`, a path dependency on the user's crate, its own JSON
runtime, no external crates) built and run with `cargo`, one `catch_unwind` per call. Discovery: regular
expressions over the public free functions of the file; generics, methods, `&mut` parameters and
`async`/`unsafe` functions go to `kept`. `Err(ParseError::Empty)` records the type `Empty`, a panic records `panic`,
`Option<T>` is a return only. Bridge: cgo by default (`go/bin/libga_<unit>.a` linked from a `build.rs` block, the
bridge calls `extern "C"` exports) or `enable --bridge subprocess` (JSON lines to a Go worker, no cgo). `enable` edits
the unit (a `#[cfg(go_anything)]` guard per export and an `include!` module block) and `build.rs`; the crate's own
`cargo test` then calls Go. `GO_ANYTHING_MODE=original` at build time keeps the original. Rust is not needed at
run time by go-anything itself. Status: tested by the fixture `rs-parse` and the e2e suite (cgo and subprocess),
with rustc/cargo on macOS arm64; Linux is not verified.
