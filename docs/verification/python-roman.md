# Verification log: Python (roman 5.1; base58 2.1.1 tried first and failed)

- Date: 2026-12-07. OS: macOS 27.0.1 (Darwin 27.0.0), arm64.
- Tools: go 1.27.2, python3 3.14.4 (pyenv), pip 26.0.1, go-anything 0.1.0 (built from the working tree).
- Target: base58 2.1.1 (MIT, David Keijser, https://github.com/keis/base58), fetched with `pip download --no-deps --no-binary :all: base58==2.1.1` (sdist, public PyPI, read only) and extracted with tar. Nothing from the package was installed or run except its unit file and, for the project's own tests, pytest from a venv.
- The project's own tests need `pytest`, `pyhamcrest`, `pytest-benchmark`; they were installed into a scratch venv (`verify/py/venv`) with `pip install` (wheels only, HOME is a scratch dir).
- HOME is a scratch dir for every command; `TMPDIR=<scratch>/verify/py` for the sandbox workaround described in the JS log (record cannot write its run dir inside a repo that is not under the temp dir). `GOFLAGS=-mod=mod GOTOOLCHAIN=local`.
- base58/__init__.py sha256 before anything: ec7bc75fe227f2f63f009206a8f621311ba26d8916344534ca2aae6a90832a9c
- Baseline: `pytest test_base58.py test_base45.py` in the repo copy: see the first block below.
- Unit: `base58/__init__.py`, exports scrub_input, b58encode_int, b58encode, b58decode_int, b58decode, b58encode_check, b58decode_check (bytes in and out, `ValueError` on bad input, sha256 for the check variants).

Command log (each block: command, output (truncated to 60 lines), exit code).

```
$ (cd py/work/base58; <scratch>/verify/py/venv/bin/python -m pytest -q test_base58.py test_base45.py 2>&1 | tail -3)
  Outliers: 1 Standard Deviation from Mean; 1.5 IQR (InterQuartile Range) from 1st Quartile and 3rd Quartile.
  OPS: Operations Per Second, computed as 1 / Mean
48 passed in 7.36s
[exit 0]
```

```
$ (cd py/work/base58; go-anything doctor | head -2)
Found  node        v26.11.1  (/opt/homebrew/bin/node)
Found  python3     Python 3.14.4  (~/.pyenv/versions/3.14.4/bin/python3)
[exit 0]
```

```
$ (cd py/work/base58; go-anything analyze .)
# Porting plan for base58

2 units found. Start here: `base58/__init__.py`.

## Waves

Port a wave only after the one before it: its units import nothing from later waves.

1. `base58/__init__.py`
2. `base58/__main__.py`

## Units, best first

| Unit | Lang | Readiness | Wave | Exports | Kept | Risks |
|---|---|---|---|---|---|---|
| `base58/__main__.py` | py | 1.00 | 2 | 1 | 0 |  |
| `base58/__init__.py` | py | 0.57 | 1 | 4 | 3 |  |

### `base58/__main__.py`

- `main` (0 params, 0 throw sites)
- imports: `base58/__init__.py`

### `base58/__init__.py`

- `scrub_input` (1 params, 0 throw sites)
- `b58encode_int` (3 params, 0 throw sites)
- `b58encode` (2 params, 0 throw sites)
- `b58encode_check` (2 params, 0 throw sites)
- `b58decode` stays in the original: has keyword-only parameters
- `b58decode_check` stays in the original: has keyword-only parameters
- `b58decode_int` stays in the original: has keyword-only parameters
[exit 0]
```

```
$ (cd py/work/base58; go-anything bridge . base58/__init__.py --end-state replace)
bridged base58/__init__.py into <scratch>/verify/py/work/base58/go/base58_init: 4 exports, 3 kept
  kept b58decode: has keyword-only parameters
  kept b58decode_check: has keyword-only parameters
  kept b58decode_int: has keyword-only parameters
[exit 0]
```

```
$ (cd py/work/base58; go-anything build go/base58___init__ 2>&1 || ls go)
go-anything: build <scratch>/verify/py/work/base58/go/base58___init__: <scratch>/verify/py/work/base58/go/base58___init__ has no go-anything.json: unit is not bridged
audit.jsonl
base58_init
go.mod
internal
[exit 0]
```

(The failed build above was my typo in the unit dir; the dir is go/base58_init, matching the tutorial's note that the path turns into a snake name.)

```
$ (cd py/work/base58; go-anything build go/base58_init)
built <scratch>/verify/py/work/base58/go/bin/base58_init-worker
[exit 0]
```

```
$ (cd py/work/base58; go-anything record go/base58_init)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/py
go-anything: record base58_init: record <scratch>/verify/py/work/base58/base58/__init__.py: py driver record: /usr/bin/sandbox-exec: context deadline exceeded
record <scratch>/verify/py/work/base58/base58/__init__.py: py driver record: /usr/bin/sandbox-exec: context deadline exceeded
[exit 1]
```

```
$ (cd py/work/base58; go-anything record go/base58_init --timeout 20s)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/py
go-anything: record base58_init: record <scratch>/verify/py/work/base58/base58/__init__.py: py driver record: /usr/bin/sandbox-exec: context deadline exceeded
record <scratch>/verify/py/work/base58/base58/__init__.py: py driver record: /usr/bin/sandbox-exec: context deadline exceeded
[exit 1]
```

## Result of the first target (base58 2.1.1): record FAILS, tool-side

analyze and bridge worked (4 exports, 3 kept for keyword-only parameters). `record` then died twice (second time with `--timeout 20s`) with
`py driver record: /usr/bin/sandbox-exec: context deadline exceeded`, after more than two minutes, and recorded nothing.
Cause, reproduced outside the tool with a 2-second alarm: `b58encode_int(5, True, b"x")` and `b58encode_int(-5, True, b"abc")` never
return in the ORIGINAL code (a one-byte alphabet makes `divmod(i, 1)` never reach 0; a negative `i` never reaches 0 either).
The generated inputs for `alphabet: bytes` and `i: int` include such values. Python has no per-call timeout in the driver, so one hanging
call fails the whole recording instead of being dropped and counted (as a crash is in C). There is no flag to exclude an export or an input
(`--timeout` only bounds the pass, and then the record fails). This is a real limitation for any original with an unbounded loop.
Stage: record FAIL. Nothing past record was run for base58, and no workaround was applied to the third-party file (I will not edit it).
A new target follows: `roman` 5.1.

# Second target: roman 5.1

- Target: roman 5.1 (Zope Public License 2.1, a permissive OSI license; Mark Pilgrim and contributors, https://github.com/zopefoundation/roman), fetched with `pip download --no-deps --no-binary :all: roman==5.1` (public PyPI, read only) and extracted with tar.
- Unit: `src/roman.py`. Own tests: `src/tests.py` (unittest, run with `cd src && python3 -m unittest tests`).
- src/roman.py sha256 before anything: 6cdb2a6711f7284449dcf3852b4492e8f3ffe915b9f36201a2694c0a1f39b0c7

```
$ (cd py/work/roman; cd src && python3 -m unittest tests 2>&1 | tail -4)
----------------------------------------------------------------------
Ran 8 tests in 0.004s

OK
[exit 0]
```

```
$ (cd py/work/roman; go-anything analyze .)
# Porting plan for roman

2 units found. Start here: `src/roman.py`.

## Waves

Port a wave only after the one before it: its units import nothing from later waves.

1. `src/roman.py`, `src/tests.py`

## Units, best first

| Unit | Lang | Readiness | Wave | Exports | Kept | Risks |
|---|---|---|---|---|---|---|
| `src/roman.py` | py | 0.50 | 1 | 4 | 4 |  |
| `src/tests.py` | py | 0.40 | 1 | 1 | 1 |  |

### `src/roman.py`

- `toRoman` (1 params, 2 throw sites)
- `fromRoman` (2 params, 2 throw sites)
- `parse_args` (0 params, 0 throw sites)
- `main` (0 params, 0 throw sites)
- `InvalidRomanNumeralError` stays in the original: class export: instances are not supported
- `NotIntegerError` stays in the original: class export: instances are not supported
- `OutOfRangeError` stays in the original: class export: instances are not supported
- `RomanError` stays in the original: class export: instances are not supported

### `src/tests.py`

- `test_suite` (0 params, 0 throw sites)
- `TestRoman` stays in the original: class export: instances are not supported

## Dependencies

| Package | Registry | Go fit | Go option | Used by |
|---|---|---|---|---|
| roman | pypi | none | no known Go equivalent | `src/tests.py` |
[exit 0]
```

```
$ (cd py/work/roman; go-anything bridge . src/roman.py --end-state replace)
bridged src/roman.py into <scratch>/verify/py/work/roman/go/src_roman: 4 exports, 4 kept
  kept InvalidRomanNumeralError: class export: instances are not supported
  kept NotIntegerError: class export: instances are not supported
  kept OutOfRangeError: class export: instances are not supported
  kept RomanError: class export: instances are not supported
[exit 0]
```

```
$ (cd py/work/roman; go-anything build go/src_roman)
built <scratch>/verify/py/work/roman/go/bin/src_roman-worker
[exit 0]
```

```
$ (cd py/work/roman; go-anything record go/src_roman)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/py
recorded 76 cases (76 generated, 0 given, 0 from tests) from 1 files
[exit 0]
```

```
$ (cd py/work/roman; go-anything diff go/src_roman)
go-anything: diff src_roman: build src_roman: go build failed: found packages roman (dispatch_gen.go) and src_roman (port.go) in <scratch>/verify/py/work/roman/go/src_roman
[exit 1]
```

(The build error above was mine: the generated package is named `roman`, I had written `src_roman` in my port; fixed.)

```
$ (cd py/work/roman; go-anything diff go/src_roman)
comparison: exact
error messages not compared: 67
diff src_roman: 76/76 passed
[exit 0]
```

```
$ (cd py/work/roman; go-anything record go/src_roman --inputs <scratch>/verify/py/inputs.jsonl)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/py
go-anything: record src_roman: inputs line 721: input "toRoman": value 0: integer 1000000000000000000000000000000 does not fit int64 (use {"$t":"int"}): invalid value JSON
[exit 1]
```

```
$ (cd py/work/roman; go-anything diff go/src_roman)
comparison: exact
error messages not compared: 67
diff src_roman: 76/76 passed
[exit 0]
```

Note: `record --inputs` with a Python int above int64 (10**30) is refused with `integer ... does not fit int64 (use {"$t":"int"})` : the error is clear and the fix is the tagged form, which I used.

```
$ (cd py/work/roman; go-anything record go/src_roman --inputs <scratch>/verify/py/inputs.jsonl)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/py
recorded 853 cases (76 generated, 777 given, 0 from tests) from 1 files
[exit 0]
```

```
$ (cd py/work/roman; go-anything diff go/src_roman)
comparison: exact
error messages not compared: 103
diff src_roman: 853/853 passed
[exit 0]
```

```
$ (cd py/work/roman; go-anything gate go/src_roman)
ok    recording    853 cases, recording matches the original
ok    build        go build ./src_roman/... succeeded
ok    gofmt        gofmt -l is empty (3 files)
ok    vet          go vet is clean
ok    tests        2 tests passed (0 skipped), 5 assertions
ok    stubs        no garuntime.Unported call is left
ok    unsafe       no unsafe, cgo or linkname in the port
ok    literals     no recorded result is hard-coded
ok    panics       no panic in functions that have error cases
ok    errors       every throw-site type has an error case (3 types)
ok    size         78 port lines, limit 428
ok    api          worker exports match the manifest (4)
ok    behavior     853/853 cases match (comparison: exact)
ok    known diffs  no known differences
ok    spawns       the port does not import os/exec
ok    overflow     not applicable: py has no fixed-width integers
note: staticcheck could not run, only go vet counted: -: internal error in importing "math/bits" (cannot decode "math/bits", export data version 5 is greater than maximum supported version 2); please report an issu...
gate src_roman: PASS (16 checks)
[exit 0]
```

```
$ (cd py/work/roman; go-anything fuzz go/src_roman --rounds 200)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/py
comparison: exact
fuzz src_roman: 800 calls compared, seed 1, 200 rounds per export
no mismatch
[exit 0]
```

```
$ (cd py/work/roman; go-anything bench go/src_roman)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/py
go-anything: bench src_roman: bench <scratch>/verify/py/work/roman/src/roman.py: py driver bench: language driver failed: usage: roman [-h] [-r] number
roman: error: unrecognized arguments: <scratch>/verify/py/work/roman/src/roman.py <scratch>/verify/py/work/roman/go/src_roman/cases.jsonl <scratch>/verify/py/work/roman/go/src_roman/bindings/shim.py 3
[exit 1]
```

### Tool bug found: `bench` dies on an export that reads sys.argv

`bench` FAILED (exit 1, block above). The unit exports `parse_args()` and `main()`, which call `argparse` on `sys.argv`. During `bench` the
driver runs with its own arguments, so argparse exits (`SystemExit`, a BaseException) and the driver process dies:
`py driver bench: language driver failed: usage: roman [-h] [-r] number / roman: error: unrecognized arguments: <paths of driver args>`.
`record` survives the same call because the driver catches `BaseException` there (driver.py line ~496), but `cmd_bench` only catches `Exception`
(line ~588). Failing command: `go-anything bench go/src_roman`. Also, `analyze` shows no risk for these two exports (Risks column empty) although they read `sys.argv`
and `stdout`; the recording of them is just `SystemExit 2` (no argv), so my "port" of them is a constant SystemExit 2, which is meaningless
as a port. Workaround for bench only: a trimmed copy of the unit (below).

```
$ (cd py/work/roman; go-anything enable go/src_roman)
enabled src_roman: src/roman.py now calls the Go port through bindings/shim.py
modes: GO_ANYTHING_MODE=go (default) | shadow | original; remove with `go-anything disable go/src_roman`
[exit 0]
```

```
$ (cd py/work/roman; tail -8 src/roman.py; cd src && GO_ANYTHING_TRACE=1 python3 -m unittest tests 2>&1 | tail -30)
__ga_spec = __ga_util.spec_from_file_location("go_anything_shim", __ga_os.path.join(__ga_os.path.dirname(__ga_os.path.abspath(__file__)), "..", "go", "src_roman", "bindings", "shim.py"))
__ga_mod = __ga_util.module_from_spec(__ga_spec)
__ga_spec.loader.exec_module(__ga_mod)
toRoman = __ga_mod.bind("toRoman", toRoman)
fromRoman = __ga_mod.bind("fromRoman", fromRoman)
parse_args = __ga_mod.bind("parse_args", parse_args)
main = __ga_mod.bind("main", main)
# <<< go-anything:src_roman
    args = roman.parse_args()
  File "<scratch>/verify/py/work/roman/src/../go/src_roman/bindings/shim.py", line 381, in wrapped
    return _via_go(name, pos)
  File "<scratch>/verify/py/work/roman/src/../go/src_roman/bindings/shim.py", line 266, in _via_go
    raise _make_error(err["type"], err["message"])
SystemExit: 2

======================================================================
ERROR: test_toRoman_errors (tests.TestRoman.test_toRoman_errors)
----------------------------------------------------------------------
Traceback (most recent call last):
  File "<scratch>/verify/py/work/roman/src/tests.py", line 37, in test_toRoman_errors
    self.assertRaises(roman.OutOfRangeError, roman.toRoman, 100000)
    ~~~~~~~~~~~~~~~~~^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
  File "~/.pyenv/versions/3.14.4/lib/python3.14/unittest/case.py", line 813, in assertRaises
    return context.handle('assertRaises', args, kwargs)
           ~~~~~~~~~~~~~~^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
  File "~/.pyenv/versions/3.14.4/lib/python3.14/unittest/case.py", line 247, in handle
    callable_obj(*args, **kwargs)
    ~~~~~~~~~~~~^^^^^^^^^^^^^^^^^
  File "<scratch>/verify/py/work/roman/src/../go/src_roman/bindings/shim.py", line 381, in wrapped
    return _via_go(name, pos)
  File "<scratch>/verify/py/work/roman/src/../go/src_roman/bindings/shim.py", line 266, in _via_go
    raise _make_error(err["type"], err["message"])
go_anything_shim.OutOfRangeError: number out of range (must be 0..4999)

----------------------------------------------------------------------
Ran 8 tests in 0.058s

FAILED (errors=6)
[exit 0]
```

```
$ (cd py/work/roman; cd src && python3 -m unittest tests 2>&1 | grep -E '^(ERROR|FAIL|OK|Ran)|Error: |SystemExit')
ERROR: test_fromRoman_errors (tests.TestRoman.test_fromRoman_errors)
go_anything_shim.InvalidRomanNumeralError: Input cannot be blank
ERROR: test_main_fromRoman (tests.TestRoman.test_main_fromRoman)
SystemExit: 2
ERROR: test_main_fromRoman_caseInsensitive (tests.TestRoman.test_main_fromRoman_caseInsensitive)
SystemExit: 2
ERROR: test_main_toRoman (tests.TestRoman.test_main_toRoman)
SystemExit: 2
ERROR: test_parse_args (tests.TestRoman.test_parse_args)
SystemExit: 2
ERROR: test_toRoman_errors (tests.TestRoman.test_toRoman_errors)
go_anything_shim.OutOfRangeError: number out of range (must be 0..4999)
Ran 8 tests in 0.008s
FAILED (errors=6)
[exit 0]
```

```
$ (cd py/work/roman; cd src && GO_ANYTHING_MODE=original python3 -m unittest tests 2>&1 | tail -3)
Ran 8 tests in 0.006s

OK
[exit 0]
```

```
$ (cd py/work/roman; cd src && GO_ANYTHING_MODE=shadow python3 -m unittest tests 2>&1 | tail -3; wc -l ../go/src_roman/.go-anything/shadow.jsonl; grep -c '"match":false' ../go/src_roman/.go-anything/shadow.jsonl)
Ran 8 tests in 0.028s

OK
     161 ../go/src_roman/.go-anything/shadow.jsonl
121
[exit 0]
```

```
$ (cd py/work/roman; go-anything disable go/src_roman; sha256sum src/roman.py; cmp src/roman.py <scratch>/verify/py/roman.before.py && echo BYTE-IDENTICAL; cd src && python3 -m unittest tests 2>&1 | tail -2)
disabled src_roman: src/roman.py restored byte for byte
6cdb2a6711f7284449dcf3852b4492e8f3ffe915b9f36201a2694c0a1f39b0c7  src/roman.py
BYTE-IDENTICAL

OK
[exit 0]
```

### Findings from `enable` on the real unit (project's own tests, 8 unittest cases)

- Mode `go` (default): 6 of 8 of the project's own tests FAIL (output above). Two different causes, both real:
  1. `parse_args` and `main` read `sys.argv`; routed to the Go port they cannot (the port is a constant `SystemExit 2`). 4 tests. These are exports a user should keep in the original, and `analyze` gave no warning (Risks empty). The tool cannot know, but `bridge` bound them without comment.
  2. Exceptions raised by the Go side are rebuilt by the shim as a new class `go_anything_shim.OutOfRangeError`, not the original `roman.OutOfRangeError`, so `assertRaises(roman.OutOfRangeError, ...)` and every `except roman.OutOfRangeError:` in a caller does NOT catch it. 2 tests (`test_toRoman_errors`, `test_fromRoman_errors`). This is a semantic change for any caller that catches the library's own exception classes, and the byte-for-byte recording (which compares only `err.type` by name) cannot see it.
- Mode `original`: 8/8 pass. Mode `shadow` (returns the original's answer): 8/8 pass, and the shadow log (161 lines) flags exactly the problem: 121 `match:false` for `parse_args` (61) and `main` (60), 40 `match:true` for toRoman and fromRoman. Shadow is the right tool for this finding.

### Trimmed copy for bench (workaround, not the real unit)

`verify/py/work/roman_core/src/roman.py` is the first 129 lines of roman.py (everything up to and including `fromRoman`, `parse_args` and `main` cut). Same port, minus the two argv functions.

```
$ (cd py/work/roman_core; go-anything bridge . src/roman.py --end-state replace)
bridged src/roman.py into <scratch>/verify/py/work/roman_core/go/src_roman: 2 exports, 4 kept
  kept InvalidRomanNumeralError: class export: instances are not supported
  kept NotIntegerError: class export: instances are not supported
  kept OutOfRangeError: class export: instances are not supported
  kept RomanError: class export: instances are not supported
[exit 0]
```

```
$ (cd py/work/roman_core; go-anything build go/src_roman && go-anything record go/src_roman --inputs <scratch>/verify/py/inputs.jsonl)
built <scratch>/verify/py/work/roman_core/go/bin/src_roman-worker
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/py
recorded 851 cases (74 generated, 777 given, 0 from tests) from 1 files
[exit 0]
```

```
$ (cd py/work/roman_core; go-anything diff go/src_roman)
comparison: exact
error messages not compared: 101
diff src_roman: 851/851 passed
[exit 0]
```

```
$ (cd py/work/roman_core; go-anything gate go/src_roman | tail -3)
ok    overflow     not applicable: py has no fixed-width integers
note: staticcheck could not run, only go vet counted: -: internal error in importing "math/bits" (cannot decode "math/bits", export data version 5 is greater than maximum supported version 2); please report an issu...
gate src_roman: PASS (16 checks)
[exit 0]
```

```
$ (cd py/work/roman_core; go-anything bench go/src_roman)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/py
bench src_roman
  851 calls x 3 passes
  original, in process:        560ns/call
  Go port, through the shim:   24.22µs/call
  Go worker alone (protocol):  15.72µs/call
  verdict: slower (43.1x)
  advice: every call pays a process round trip to the worker; port a coarser unit, one whose calls do more work each, or keep the original for this unit
[exit 0]
```


---

## Rerun on the fixed tool (2026-12-07, after DECISIONS D24)

Same machine (macOS 27.0.1 arm64, go 1.27.2, node v26.11.1, python 3.14.4, ruby 4.0.7), go-anything built from the working tree, public read-only downloads, HOME and TMPDIR in a scratch directory under the system temp dir. The commands are those of `scripts/verify-third-party.sh` followed by the steps below; the ports are in `docs/verification/ports/`.

Target: roman 5.1 (sdist from PyPI), unit `src/roman.py`, the real file. `analyze` no longer executes `src/tests.py` and no longer exports `parse_args` and `main` (they read the command line: kept, with that reason), so the manifest holds `toRoman` and `fromRoman`. Recorded with `--inputs docs/verification/ports/py-roman.inputs.jsonl`: errors are recorded with the module, `src.roman.OutOfRangeError` and so on, and the port returns those names.

```
$ go-anything record go/src_roman --inputs ports/py-roman.inputs.jsonl     # sandboxed, repo outside the system temp dir's TMPDIR root
recorded cases, no TMPDIR workaround needed
$ go-anything diff, gate, fuzz, bench, enable, <the project's own tests: python3 -m unittest tests, in src/>, disable
comparison: exact
error messages not compared: 101
diff src_roman: 851/851 passed
gate src_roman: PASS (16 checks)
fuzz src_roman: 400 calls compared, seed 1, 200 rounds per export
no mismatch
  Go port, through the shim:   16.41µs/call
  Go worker alone (protocol):  16.54µs/call
  verdict: slower (29.9x)
  advice: every call pays a process round trip to the worker; port a coarser unit, one whose calls do more work each, or keep the original for this unit
enabled src_roman: src/roman.py now calls the Go port through bindings/shim.py
----------------------------------------------------------------------
Ran 8 tests in 0.016s

OK
disabled src_roman: src/roman.py restored byte for byte
src/roman.py: OK
```

Result: every step passes on the real unit. The project's own 8 tests pass with the file enabled (go mode); before the fix 6 of 8 failed. `bench` prints its verdict (slower: each call crosses a process; 29.9x) and no longer dies on `SystemExit`. `disable` restores the sha256.
