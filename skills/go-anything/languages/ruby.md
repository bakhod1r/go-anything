# Ruby units

How the original runs: `ruby` loads the unit with `load`, with the repo root on `$LOAD_PATH`.
The exports are the unit's top-level `def`s. Discovery parses the file with Ripper and never
runs it. Types come from YARD tags above the method (`@param text [String]`,
`@param xs [Array<Float>]`, `@return [Integer]`) or from literal defaults; a parameter with
neither is `any`. Classes and modules are kept in the original. Methods that take `*args`,
keywords, a block, or yield, that write a global or read `ENV`, are kept with a reason.
Ruby 3.1 or newer.

How the port is called after `enable`: through a persistent worker and `go_anything.rb`.
`enable` appends a block that requires the shim and calls `GoAnything.bind([...])`, which
prepends a wrapper module to `Object`; the original method stays reachable through `super`.
`GO_ANYTHING_SYNC=spawn` runs one process per call.

## Construct mapping

| Ruby | Go port |
|---|---|
| `Integer` | `int64`, or `*big.Int` when values leave 64 bits |
| `Float` | `float64` |
| `String` | `string` (a binary string is `[]byte`) |
| `Symbol` | recorded as a string; a port returns a string |
| `Array` | `[]T` |
| `Hash` with string or symbol keys | `*garuntime.Map` or `garuntime.Object`, order kept |
| `Set` | `garuntime.Set` |
| `nil` | `nil`, held in a `garuntime.Value` or pointer |
| `raise ArgumentError, "..."` | `return ..., garuntime.Errorf("ArgumentError", "...")` |

## Traps

- **Everything is an object.** `1`, `1.0` and `nil` are different classes and the recording keeps
  them apart. `nil` where a method expected a string raises `NoMethodError`, and that is a
  recorded error type the port must also return.
- **Truthiness.** Only `nil` and `false` are false. `0`, `""` and `[]` are true.
- **Integer division and modulo.** `7 / -2` is `-4` and `-7 % 3` is `2`: Ruby rounds toward
  negative infinity and the remainder takes the sign of the divisor. Go truncates.
- **Float sums.** `Array#sum` of floats uses Kahan-Babuska compensation; a plain `each` loop does
  not. Port the exact method the original calls.
- **Strings.** `length` counts characters (code points), not bytes. `upcase`, `capitalize` and
  `casecmp?` follow full Unicode case mapping. `\s` in a regex is ASCII whitespace only.
  `split` with a single space is awk-style splitting; `split(" ")` is not `split(/ /)`.
- **Regexp.** Go's RE2 has no lookaround or backreferences. `^` and `$` match at every line in
  Ruby; use `(?m)` and think about `\A` and `\z`.
- **Hash order.** Hashes keep insertion order and the recording keeps it too.
- **Mutation.** `<<`, `push`, `concat`, `gsub!` and the other bang methods change the argument;
  the change shows in `args_after` and the port must make it.
- **Output.** `puts` and `print` are captured as `stdout`.
- **Random and time.** `rand`, `Time.now` and `shuffle` make a case nondeterministic and it is
  dropped. Ruby originals cannot be pinned: `--pin-clock` has no effect for them.

## Profile and recording from tests

`profile` loads a TracePoint profiler through `RUBYOPT` and reports exact call counts and
self and total time per method defined under the repo. Tracing slows the run, so compare the
numbers with each other, not with a stopwatch.

`record --from-tests -- ruby -Itest test/words_test.rb` runs the tests with the unit's exports
wrapped when the unit defines them (a `method_added` hook), and records every positional call.
Keyword calls are not captured. No file is changed.

## Methods inside modules and classes

`def self.x`, methods in a `class << self` body and methods made public by `module_function` are exports named `Owner.method` (for example `Shellwords.shellsplit`). Instance methods are still kept in the original. `enable` routes them through `GoAnything.bind_module`; calls through an alias made before the shim loads (`String#shellsplit` calls `Shellwords.split`) still run the original. A call that runs longer than `GO_ANYTHING_CALL_TIMEOUT` seconds (default 5) is dropped and counted.

Status: Verified (shellwords 0.3.0, 2026-12-07).
