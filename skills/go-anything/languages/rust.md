# Rust units

A unit is one `.rs` file of a Cargo crate (lib or bin). The exports are the public free functions
(`pub fn`) at the top level of the file; methods, functions in nested modules, generics, `async`, `const`,
`unsafe` and `extern` functions, and anything with `self` are kept with a reason. The harness is a generated
crate under `go/<unit>/harness/` that depends on yours by path (or includes a lone file with `#[path]`) and
needs no external crates: its JSON reader and writer are plain Rust. Each call runs inside `catch_unwind`.

Supported types: `i8` to `i64`, `u8` to `u64`, `isize`, `usize`, `f32`, `f64`, `bool`, `String`, `&str`,
`&[T]` and `Vec<T>` for a scalar or string `T` as parameters; the same plus `Option<T>` (scalar `T`) and
`Result<T, E>` as results. `&mut` parameters are kept.

**Errors.** `Err(ParseError::Empty)` records the error type `Empty` (the Debug text up to the first `(`, `{`
or space); an `Err(String)` records the type `String`; a panic (including `unwrap`, `expect` and `assert!`) records the type `panic`. A port returns
`garuntime.Errorf("Empty", "...")` and for a panic `garuntime.Errorf("panic", "...")`. Messages are not
compared by default. `Option<T>` is a return only: `None` records `null`, `Some(x)` records `x`.

## How enable works

`enable` needs a `build.rs` next to `Cargo.toml` with a plain `fn main() {` (add an empty one if there is none).
It changes two files, each with a marked block, and `disable` restores both byte for byte:

- The unit gets a `#[cfg(go_anything)] { return ga_bridge::<fn>(args); }` guard at the entry of each export
  and a `mod ga_bridge` block at the end that `include!`s `go/<unit>/bridge/ga_bridge.rs`. The bridge defines each
  function with the original signature.
- `build.rs` gets a call at the top of `main` and a function that, unless `GO_ANYTHING_MODE=original`, emits
  `cargo:rustc-cfg=go_anything` (and for cgo the link lines).

`--bridge cgo` (the default) builds `go/bin/libga_<unit>.a` with `go build -buildmode=c-archive` and links it
(`cargo:rustc-link-lib=static=...`); the bridge calls `extern "C" fn ga_<name>` with out-pointers and an error
type and message. cgo and a C compiler are needed to build the archive; Rust needs nothing extra at run time and
the go-anything binary never uses either. `--bridge subprocess` has the bridge talk JSON lines to
`go/bin/<unit>-worker` (run `go-anything build` after each port change); no cgo is needed. Run `cargo test` as usual
and the crate's own tests call Go (`GO_ANYTHING_TRACE=1` logs each call). Building with `GO_ANYTHING_MODE=original`
keeps the original. The mode is fixed at build time: there is no shadow mode.

A list of strings or booleans, and an `Option<bool>`, cannot cross the cgo bridge (use `--bridge subprocess`).

## Construct mapping

| Rust | Go port |
|---|---|
| `i32`, `u8`, `i64`, `usize` | `int32`, `uint8`, `int64`, `uint64`: keep the width |
| `String`, `&str` | `string` |
| `&[i32]`, `Vec<i32>` | `[]int32` |
| `Option<u8>` | `(garuntime.Value, error)`: `garuntime.Int(x)` for `Some`, `nil` for `None` |
| `Err(E::Empty)` | `garuntime.Errorf("Empty", ..)` |
| `panic!`, `unwrap()` | `garuntime.Errorf("panic", ..)` |

## Traps

- **Integer overflow.** The harness is built in release mode with overflow checks off, so `+` wraps while the
  recording is made; your own debug `cargo test` would panic. Keep the width in the port and write
  `wrapping_add` in the original when wrapping is meant.
- **`u8` is `uint8` in Go**, not `int`: a wider port fails the `overflow` check.
- **Strings are UTF-8**; Go strings may hold any bytes.
- **Panic strategy.** `panic = "abort"` in your profile turns a panic into a crash; the case is dropped.
- **`println!`** in an export is a side effect the harness captures; the port must print the same.
- Tested with Apple clang, rustc and cargo on macOS arm64 only; Linux is not verified.
