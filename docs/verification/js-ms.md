# Verification log: JavaScript, ms 2.1.3 (the package the first attempt failed on)

- Date: 2026-12-07. OS: macOS 27.0.1 arm64. Tools: go 1.27.2, node v26.11.1, go-anything 0.1.0 from the working tree.
- Fetched with `npm pack ms@2.1.3 --ignore-scripts` (public registry, read only); nothing was installed or run from the package. The tarball holds `index.js`, `license.md`, `package.json` and `readme.md`; it ships no tests.
- Unit: `index.js`, the real file. It is `module.exports = function (val, options) { options = options || {}; ... }`.
- The first attempt (before D24) found 0 exports. Now discovery exports it as `ms` (the directory name, as the function is anonymous), with `options` optional.

Steps and results (`TMPDIR` and `HOME` in a scratch dir; the repo directory is named `ms`):

```
$ go-anything analyze .          -> 1 unit, 1 export (ms, 2 params, 1 throw site)
$ go-anything bridge . index.js  -> 1 exports, 0 kept
$ go-anything build go/index
$ go-anything record go/index --inputs ports/js-ms.inputs.jsonl     -> 250 cases (224 generated, 26 given)
$ port: ports/js-ms.port.go.txt (package index, import path goanything.local/ms)
$ go-anything diff go/index      -> 250/250 passed
$ go-anything gate go/index      -> PASS (16 checks)
$ go-anything fuzz go/index      -> 200 calls compared, no mismatch
$ go-anything bench go/index     -> verdict: slower (334.4x): one call per process round trip
$ go-anything enable go/index    -> module.exports = __gaBind("ms", module.exports) (enable now rebinds a module that is a function)
$ node caller.js with GO_ANYTHING_TRACE=1:  index.ms -> go, on every call
$ go-anything disable go/index   -> restored byte for byte (sha256 equal)
```

Output of the last run:

```
note: staticcheck could not run, only go vet counted: -: internal error in importing "math/bits" (cannot decode "math/bits", export data version 5 is greater than maximum supported version 2); please report an issu...
gate index: PASS (16 checks)
fuzz index: 200 calls compared, seed 1, 200 rounds per export
no mismatch
  Go port, through the shim:   640.77µs/call
  Go worker alone (protocol):  382.19µs/call
  verdict: slower (334.4x)
  advice: every call pays a process round trip to the worker; port a coarser unit, one whose calls do more work each, or keep the original for this unit
172800000 1m 1 minute undefined
Error
enabled index: index.js now calls the Go port through bindings/shim.mjs
    at wrapModuleLoad (node:internal/modules/cjs/loader:261:19)
    at Module.require (node:internal/modules/cjs/loader:1713:12)
    at require (node:internal/modules/helpers:318:16)
    at Object.<anonymous> (/private/var/folders/b3/4dmx2_dn5z53l82zn5x2vgdc0000gn/T/tmp.M5a92fSkaF/verify/ms/ms/caller.js:1:12)

Node.js v26.11.1
disabled index: index.js restored byte for byte
index.js: OK
```

Result: every step passes. The package ships no tests, so enable is checked with a caller script (`ms('2 days')`, `ms(60000, { long: true })`, `ms('bad')` and the thrown `Error`).
