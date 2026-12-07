# JavaScript and TypeScript units

How the original runs: `node` loads the unit in process. TypeScript units load through Node's
own type stripping, which needs Node 22.18 or newer. Types that need a build step (enums,
namespaces, decorators) are not supported; those units show up in `kept` or fail to load.
Discovery uses regex over `export function` and `export const ... =>`, plus the JSDoc and
type annotations it finds. Exports that take a callback are kept in the original.

How the port is called after `enable`: through a persistent worker and a small shim file,
JSON lines over a pipe. `GO_ANYTHING_SYNC=spawn` runs one process per call instead.

## Construct mapping

| JavaScript | Go port |
|---|---|
| `number` | `float64`. If every value is an integer by contract, the hint says `int` and the port uses `int64`. |
| `bigint` | `*big.Int` |
| `string` | `string`, but see lengths below |
| `T[]` | `[]T` |
| plain object | `garuntime.Object` for open shapes, or a struct when the keys are fixed |
| `Map`, `Set` | `garuntime.Map`, `garuntime.Set` |
| `undefined` and `null` | `garuntime` keeps them apart; a pointer is `null` |
| `throw new TypeError(...)` | `return ..., garuntime.Errorf("TypeError", "...")` |
| `Date` | `time.Time` |

## Traps

- **Numbers.** There is one number type. `3` and `3.0` are the same value. Integers above
  2^53 lose precision in the original, and the port must lose it the same way. `-0` is real.
  `NaN` is not equal to itself; the comparison handles it, your `==` does not.
- **String length is UTF-16.** `s.length`, `slice`, `substring` and `charAt` count UTF-16 code
  units, not runes. An emoji has length 2. Port with `unicode/utf16`, as the fixture does.
- **Case and normalization.** `toLowerCase` and `normalize('NFKD')` follow Unicode rules Go's
  `strings` package only partly shares. Check the odd characters the recording contains.
- **Sorting.** `Array.prototype.sort` without a comparator sorts by UTF-16 string value, even
  for numbers. It is stable.
- **Regex.** Go's RE2 has no lookaround and no backreferences, and `\w`, `\d`, `\s` differ from
  JavaScript. Rewrite the pattern as code when you need either.
- **Random and time.** `Math.random` and `Date.now` make a case nondeterministic and it is
  dropped. If the behavior matters, record with `--pin-clock` and use `garuntime.NewRand`.
- **Mutation.** A function that changes its argument shows up in `args_after`. The port must
  change the argument the same way.
- **Output.** `console.log` is captured as `stdout`. The port must print the same text.

## Recording from tests

`go-anything record <unit-dir> --from-tests -- node --test` runs the test command with the
unit's exports watched, and records every call the tests make (cases with source `tests`).
It works for `export function` and `export const` units and for CommonJS `module.exports`.
`export { a, b }` lists are not wrapped. No file of the original is changed.

## Discovery details

A parameter is optional when it has a default, a `?`, a JSDoc `[name]`, or the body treats it as missing (`name?.x`, `name ?? y`, `name === undefined`, `name == null`). `module.exports = function () {}` is exported under the file name (the directory name for `index.js`); `module.exports = { a, b }` exports each function. Rest parameters (`...args`) and callbacks are kept in the original. A call that runs longer than `GO_ANYTHING_CALL_TIMEOUT` seconds (default 5) is dropped; pass `--allow-dropped N` to `record`, or `--exclude <export>` to leave it out.

Status: JavaScript is Verified (ms 2.1.3 and change-case 5.4.4, 2026-12-07); TypeScript is Tested (a fixture only).
