# C units

How the original runs: go-anything reads the non-static function definitions of the `.c` unit with
regular expressions (no header is needed), generates a harness that `#include`s the unit, compiles it
with `cc` (C11 with GNU extensions, `-lm`) and drives the binary in `record`, `serve` and `bench`
mode. Add flags with `GO_ANYTHING_CFLAGS` (`-I` paths, `-D` defines) and extra sources with
`GO_ANYTHING_SOURCES` (one repo-relative path, or a JSON array such as `["a.c","my dir/b.c"]`); `record --build "<cmd>"` runs a build first.
The harness runs each call under a signal handler: **a call that crashes (segfault, SIGFPE, abort) is
dropped and counted**, never recorded. Standard output of the call is captured.

Supported types: `bool`, every integer type (`char`, `short`, `int`, `long`, `long long`, their
unsigned forms, the `stdint.h` names, `size_t`), `float`, `double`, `const char *` (a NUL-terminated
string), a pointer to a scalar (an **out-parameter**: its value is recorded in `args_after`), and a
pointer followed by an integer named like a length (`n`, `len`, `count`, `size`, `<name>_len`...),
which is **one list parameter**. Returns: those, `void`, and `const char *`. Everything else goes to
`kept` with a reason: struct and double pointers, writable `char *` buffers, varargs, `getenv`
readers, overloads.

## Construct mapping

| C | Go port |
|---|---|
| `int`, `long`, `unsigned char`, `size_t` | `int32`, `int64` (LP64), `uint8`, `uint64`: **the width matters** |
| `int *out` (out-parameter) | `*int32`; the port sets it |
| `const int *xs, size_t n` | `[]int64` (one parameter) |
| `const char *` | `string` |
| `void f(...)` that prints | the port takes `out *strings.Builder` first and writes to it |
| `errno = E...; return` | `return ..., garuntime.Errorf("errno", "%d", 33)`: an error of type `errno` whose message is the number |

## How enable works (cgo)

C code cannot be rebound at run time, so `enable` links Go in at build time:

1. It writes `go/<unit>/cabi/cabi_gen.go`, a `package main` (build tag `cgo`) with one `//export <name>`
   per function, and builds `go/bin/libga_<unit>.a` with `go build -buildmode=c-archive`. cgo and a C
   compiler are needed for this step only, and they are used by the generated port, never by the
   go-anything binary.
2. It adds a marked block at the top of the unit: `#ifdef GO_ANYTHING_ON` with a
   `#define name __ga_orig_name` per export. With the macro set, the originals get another name and the
   Go exports take theirs.
3. It adds a marked block to the Makefile or CMakeLists.txt (searched upward from the unit):
   `CFLAGS += -DGO_ANYTHING_ON` and `LDLIBS += go/bin/libga_<unit>.a -lpthread`, or the CMake
   equivalents for the targets that build the unit. The link rule must use `$(LDLIBS)` at the end of the
   line. With no build file recognized, `enable` prints the flags to use.

Rebuild the original with its own build and its own tests call Go. `GO_ANYTHING_TRACE=1` prints
`go-anything: <unit>.<fn> -> go` for each call that reaches Go. `disable` removes the blocks and
restores every touched file byte for byte. The choice is made at build time: **there is no original or
shadow mode for cgo**; build without `-DGO_ANYTHING_ON` to run the original.

## Traps

- **Integer width.** `int` is 32 bits and `long` is 64 on LP64. A port that takes `int64` for an `int`
  is refused by the `overflow` gate check. `char` is signed on x86 and macOS arm64 but unsigned on
  arm Linux.
- **Undefined behavior.** Signed overflow, out-of-range shifts and reading past an array are not
  defined; the recording keeps what this compiler did. Crashing inputs are dropped.
- **errno.** Only a function whose body mentions `errno` reports it. The return value of a call that set
  errno is not recorded: the call is an `errno` error.
- **Returned strings** live in static buffers or leak; the harness never frees them. The cgo export
  copies them with `C.CString`, which the caller does not free.
- **Floats.** `float` values are recorded as doubles. Ports must avoid fused multiply-add where the
  original does not use it (explicit `float64(a*b)` conversions).
- **Locale, `rand`, time.** Calls that read them are nondeterministic and dropped.
- The unit must not define `main`. Static functions are not exports.
