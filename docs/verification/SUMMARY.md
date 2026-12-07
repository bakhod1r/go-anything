# Third-party verification: summary

First runs: 2026-12-07 (no language earned `Verified`; the bugs they found are listed below and were fixed, see DECISIONS D24). Reruns on the fixed tool: the same day, same machine (macOS 27.0.1 arm64, go 1.27.2, node v26.11.1, python 3.14.4, ruby 4.0.7), go-anything 0.1.0 built from the working tree, public read-only downloads. PHP was not run (no runtime), so it stays `Tested only, unverified`.

## Rerun results

| Language | Package, version | Real unit | analyze | bridge | record | diff | gate | fuzz | bench | enable and the package's tests | disable |
|---|---|---|---|---|---|---|---|---|---|---|---|
| JavaScript | ms 2.1.3 | `index.js` | pass | 1 export | 250 cases | 250/250 | 16/16 | no mismatch | slower, 334x (verdict printed) | pass (caller script: the tarball ships no tests) | sha256 equal |
| JavaScript | change-case 5.4.4 | `dist/index.js` copied to `src/` | pass | 14 exports | 5522 cases | 5522/5522 | 16/16 | no mismatch | slower, 6.7x | pass (caller script: no tests shipped) | sha256 equal |
| Python | roman 5.1 | `src/roman.py` | pass | 2 exports | 851 cases | 851/851 | 16/16 | no mismatch | slower, 29.9x | pass: its own 8 tests pass in go mode | sha256 equal |
| Ruby | shellwords 0.3.0 | `lib/shellwords.rb` | pass | 3 exports | 128 cases | 128/128 | 16/16 | no mismatch | slower, 33x | pass (caller script: the gem ships no tests) | sha256 equal |

## Tiers

- **JavaScript, Python and Ruby are `Verified`** for exactly this: a real third-party unit (JS: ms 2.1.3 and change-case 5.4.4; Python: roman 5.1; Ruby: shellwords 0.3.0) ported with the full loop and every step above passing on 2026-12-07. Where the package ships tests (roman), they pass in go mode. The other packages ship none, so enable was checked with a caller script with `GO_ANYTHING_TRACE=1`.
- Ruby limit: `String#shellsplit` calls `Shellwords.split` through an alias made before the shim loads, so that one entry point still runs the original. The three module methods run in Go.
- `bench` always reports slower for these tiny functions: the subprocess shim costs a process round trip per call. That is a verdict, not a failure, and the right unit to port is a bigger one.
- Everything else stays `Tested`: TypeScript (same driver as JavaScript, no third-party run), Java, C, C++ and Rust (fixtures only), and PHP, Kotlin and C# (never run: no runtime). One package per language is a small sample: `Verified` says the loop works on these units, not that every program ports.

## Tool bugs found by the first runs, and their state

1. Sandbox write dir: fixed (the unit's `.go-anything` is writable; an e2e test records from a repo outside the temp dir).
2. JS optional parameters and `refresh` overwriting a manifest edit: fixed (`?.`, `??`, `=== undefined`, `{ ...x }`, `x = x ||`; left-out arguments are `undefined`; refresh merges). Rest parameters are still kept in the original.
3. Python `bench` died on `SystemExit`: fixed.
4. Hanging input failed the whole recording: fixed with per-call timeouts (Python, Node, Ruby) and `record --exclude`.
5. Exception identity: fixed (qualified names recorded; the shim raises the unit's own class).
6. Silent empty bridge: fixed (it fails and creates nothing).
7. `analyze` executed test files and missed argv and stdout: fixed. It still skips `dist/` on purpose.
8. No gate size waiver: fixed (`--accept-size`).
9. Weak generated inputs: not fixed. The author's `--inputs` files found real port bugs that the generated inputs did not; every rerun here used such a file.
10. Minor: `doctor` and `diff` fixed. The gate cannot run `staticcheck` on Go 1.27 (its export data version is too new), so only `go vet` counts; that is a tooling gap, not a verification result.

New in the reruns: a Python `main()` or a function that calls a bare `parse_args()` is kept ("reads the command line"); `enable` rebinds a CommonJS module that is a function and Ruby module methods.

## Caveats

- One run per package, on one machine. Linux and Windows were not run.
- `scripts/verify-third-party.sh` fetches and runs the tool half; the ports are installed by hand, as the script says. It was used for the fetch steps of these reruns.
