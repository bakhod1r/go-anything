# C++ units

The same harness approach as C (see c.md): the free, non-static functions at the top level of a `.cpp`,
`.cc` or `.cxx` unit are the exports; the harness is built with `c++` as C++17, with `cc` for the small
JSON helper. Namespaced functions, templates, methods (`Class::f`), operators and overloads are not
exports; classes are not supported.

Supported types, on top of C's: `std::string` (by value or `const &`) and `std::vector<T>` for a scalar
`T` (by value or `const &`) as parameters and results; `std::vector<std::string>` works in the
harness but cannot cross the cgo bridge yet (`enable` refuses it). A non-const reference parameter is
kept.

**Exceptions.** The harness catches `std::exception` and records its demangled type
(`std::invalid_argument`, `std::out_of_range`); anything else records `unknown exception`. A port returns
`garuntime.Errorf("std::invalid_argument", "...")`. Messages are not compared by default.

## How enable works (cgo)

As for C, plus a wrapper: `cabi/ga_wrap.cpp` (compiled by cgo into the archive) defines each original
signature (`std::string f(const std::string &s, int n)`), converts its arguments, calls the Go export
`ga_<name>`, and rethrows a Go error as the matching `std::` exception (`std::runtime_error` for any
other type). The macro block at the top of the unit renames the original definitions, so the wrapper's
`f` takes their place. The build file block is the CMake one (`target_compile_definitions` and
`target_link_libraries` on the executables that build the unit) or the Make one.

## Construct mapping

| C++ | Go port |
|---|---|
| `int`, `unsigned`, `long` | `int32`, `uint32`, `int64`: keep the width |
| `std::string` | `string` (it may hold any bytes; recordings need valid UTF-8) |
| `std::vector<int>` | `[]int64` |
| `bool` | `bool` |
| `throw std::invalid_argument(..)` | `garuntime.Errorf("std::invalid_argument", ..)` |

## Traps

- **Exceptions.** A throw that the port does not return as an error type is a mismatch; `std::map` and
  `std::unordered_map` iteration orders differ (sorted versus hash order).
- **`std::string` is bytes**, `size()` counts bytes; Go's `len` does too, but `[]rune` does not.
- **Integer width and undefined behavior** as in C.
- **Static initialization order** and global state are not seen; a function that reads a global is not
  detected.
- **cgo and the C++ runtime.** The archive carries Go's runtime; link with the C++ compiler driver (CMake
  does) and `-lpthread`.
