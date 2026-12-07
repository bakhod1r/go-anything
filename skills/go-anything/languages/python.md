# Python units

How the original runs: `python3` imports the unit by module name with the repo root on
`sys.path`. Discovery reads the file with the `ast` module: annotations, defaults and `raise`
sites. Python 3.9 or newer.

How the port is called after `enable`: through a persistent worker and a small shim module,
JSON lines over a pipe. `GO_ANYTHING_SYNC=spawn` runs one process per call instead.

## Construct mapping

| Python | Go port |
|---|---|
| `int` | `int64`, or `*big.Int` when values exceed 64 bits |
| `float` | `float64` |
| `str` | `string` |
| `bytes` | `[]byte` |
| `list[T]` | `[]T` |
| `tuple` | `garuntime.Tuple` |
| `dict` | `garuntime.Map` (non-string keys) or `garuntime.Object` (string keys, order kept) |
| `set` | `garuntime.Set` |
| `raise ValueError(...)` | `return ..., garuntime.Errorf("ValueError", "...")` |
| mutating a list argument | change the slice through its pointer; `args_after` records it |

## Traps

- **Big integers.** `int` has no limit. `2 ** 70` is fine in Python and overflows `int64`.
  Use `math/big` where the recording shows values past 64 bits.
- **Division and modulo.** `//` rounds toward negative infinity and `%` takes the sign of the
  divisor. Go's `/` and `%` truncate toward zero. Port the formulas, not the operators.
- **`round`.** It rounds half to even, and `round(2.675, 2)` is `2.67` because of binary floats.
  `math.RoundToEven` is the start; check decimals against the recording.
- **Float formatting.** `repr(0.1 + 0.2)` is `0.30000000000000004`. `"%.2f"` and `format`
  round half to even on the binary value. `strconv.FormatFloat` with `'f'` matches when the
  precision is the same.
- **Dict order.** Dicts keep insertion order and the recording keeps it too. Keep it in the port.
- **Strings.** `len` counts code points, like runes in Go. `str.upper()` and `casefold` follow
  full Unicode case mapping (`"ß".upper()` is `"SS"`); Go's `strings.ToUpper` does not.
- **Truthiness.** Empty containers, `0` and `None` are false. A port that tests `x != nil`
  differs for `[]` and `0`.
- **Exceptions.** The error type is the class name, for example `ValueError`. A subclass has its
  own name and the comparison is by that name.
- **Default arguments.** A mutable default (`def f(x=[])`) is shared between calls. The recording
  runs each case in a fresh process pass, so check the original for it.
- **Random and time.** `random` and `time` calls make a case nondeterministic and it is dropped.
  A port cannot reproduce Python's generator, so such a unit is not a good first port.

## Recording from tests

`go-anything record <unit-dir> --from-tests -- python3 -m unittest` runs the test command
with the unit's exports watched, and records every positional call the tests make (cases
with source `tests`). Calls with keyword arguments are not recorded. No file of the original
is changed.

## Exceptions and hangs

A class the unit defines is recorded with its module (`roman.OutOfRangeError`); builtins keep their bare name. Return `garuntime.Errorf("roman.OutOfRangeError", ...)` from the port, and the enable shim raises the unit's own class, so callers that catch it still do. A call that runs longer than `GO_ANYTHING_CALL_TIMEOUT` seconds (default 5) is dropped and counted; use `record --allow-dropped N`, or `--exclude <export>` for a function that cannot be recorded. `analyze` warns about units that read `sys.argv` or print.

Status: Verified (roman 5.1, 2026-12-07; its own tests pass in go mode).
