# PHP units

Status: written to the plan and tested only against the code, not against a PHP runtime. It
has not been run end to end; treat any failure as a bug to report.

How the original runs: `php driver.php` includes the unit (and `vendor/autoload.php` when it
exists) and calls its global functions. Discovery reads the file's tokens and never runs it:
parameter types, `?T` and `T|null`, literal defaults, the `@param` and `@return` docblock
tags (`float[]`, `array<string,int>`) and `throw new X` sites. Namespaced functions, classes,
variadics, callables and generators are kept in the original with a reason. PHP 8.1 or newer.

How the port is called after `enable`: PHP cannot declare a function twice, so `enable` renames
each exported function in the original to `__ga_orig_<name>` and the appended block declares a
wrapper under the old name that calls `GoAnything::dispatch`. This edit is outside the block:
`disable` undoes it, and the recording fingerprint ignores it. `enable` refuses a unit that
ends outside PHP mode (`?>`), declares an export more than once, or has an export that takes
a parameter by reference.

## Construct mapping

| PHP | Go port |
|---|---|
| `int` | `int64` |
| `float` | `float64` |
| `string` | `string` (bytes; text that is not UTF-8 is recorded as `[]byte`) |
| list array (`array_is_list`) | `[]T`, recorded as a JSON array |
| array with string keys | `*garuntime.Map` or `garuntime.Object`, recorded as an object |
| array with other keys | `*garuntime.Map`, recorded as a tagged map |
| `null` | `nil` |
| `throw new RangeException(...)` | `return ..., garuntime.Errorf("RangeException", "...")` (the type is `get_class`) |

## Traps

- **Arrays are ordered maps.** A list and an associative array are the same type in PHP; the
  recording tells them apart by shape, and `[]` is both. Keys that look like integers become
  integers: `"1"` and `1` are the same key.
- **Loose types.** The driver calls without `strict_types`, so a numeric string passes for an
  `int` parameter and a float with a fraction passed to `int` is deprecated, not an error.
  Match what the original does for the inputs it records.
- **Strings are bytes.** `strlen`, `substr` and `strtolower` work on bytes; `preg_split('//u')`
  works on code points. Port the function the original calls, not the one you would pick.
- **Integer overflow.** `PHP_INT_MAX + 1` becomes a float. A Go `int64` wraps instead.
- **`intdiv` and `%`.** Both truncate toward zero, like Go; `fmod` is the float form. Division by
  zero throws `DivisionByZeroError`.
- **Comparison.** `==` is loose (`"abc" == 0` changed in PHP 8). Use the original's operator.
- **Regex.** `preg_*` is PCRE: lookaround and backreferences work in PHP and not in Go's RE2.
- **Output.** `echo`, `print` and `printf` are captured as `stdout`.
- **Warnings** go to stderr and do not change the recording.

## Recording from tests

`record --from-tests -- php tests/run.php` (or `-- vendor/bin/phpunit`) runs the command with an
`auto_prepend_file` hook that replaces PHP's `file` stream wrapper: when the unit is included
its source is rewritten in memory so each export records its calls. The file on disk is not
changed. PHP cannot be profiled yet: `profile` says so and names Xdebug or SPX.
