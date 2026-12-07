# Verification log: JavaScript (change-case 5.4.4; vercel/ms 2.1.3 tried first and failed)

- Date: 2026-12-07. OS: macOS 27.0.1 (Darwin 27.0.0), arm64.
- Tools: go 1.27.2, node v26.11.1, npm 11.20.0, go-anything 0.1.0 (built from the working tree with `go build -o <scratch>/go-anything ./cmd/go-anything`).
- Target: https://github.com/vercel/ms, tag 2.1.3, commit 1c6264b795492e8fdecbc82cb8802fcfbfc08d26, MIT. Fetched with `git clone --depth 1 --branch 2.1.3` (also `npm pack ms@2.1.3`; index.js identical).
- Dev dependencies installed with `npm install --ignore-scripts` (mocha 4.0.1, expect.js) so the project's own tests can run.
- HOME is a scratch dir for every command. Paths below are relative to the scratch `verify/` dir. `GOFLAGS=-mod=mod GOTOOLCHAIN=local` are set.
- index.js sha256 before anything: e5f0b6a946a9b2b356a28557728410717df54ea2f599edb619f9839df6b7b0e9
- Unit under test: `index.js`, one export, `module.exports = function (val, options)` (CommonJS). Internals parse, fmtShort, fmtLong, plural are not exports.

Command log (each block: command, output (truncated to 60 lines), exit code).

```
$ (cd js/work2/ms; go-anything doctor)
Found  node        v26.11.1  (/opt/homebrew/bin/node)
Found  python3     Python 3.14.4  (~/.pyenv/versions/3.14.4/bin/python3)
Missing php        needed for PHP units
  Fix: install PHP 8.1 or newer (brew install php, apt install php-cli)
Found  ruby        ruby 4.0.7 (2026-09-15 revision 229531a6cf) +PRISM [arm64-darwin27]  (/opt/homebrew/bin/ruby)
Found  java        openjdk version "25.0.2" 2026-01-20  (/usr/bin/java)
Missing kotlinc    needed for Kotlin units (optional)
  Fix: install the Kotlin compiler (brew install kotlin) when you port Kotlin
Missing dotnet     needed for C# units
  Fix: install the .NET 8 SDK from https://dot.net
Found  cc          Apple clang version 21.0.0 (clang-2100.4.1.1)  (/usr/bin/cc)
Found  c++         Apple clang version 21.0.0 (clang-2100.4.1.1)  (/usr/bin/c++)
Found  cargo       error: rustup could not choose a version of cargo to run, because one wasn't specified explicitly, and no default is configured.  (~/.cargo/bin/cargo)
Found  gofmt         (/usr/local/go/bin/gofmt)
Found  staticcheck staticcheck 2026.1 (v0.7.0)  (~/go/bin/staticcheck)
Missing agent-claude needed for the go-anything skill and MCP entry (skill in ~/.claude/skills and the server in ~/.claude.json)
  Fix: go-anything setup --agent claude
Missing agent-codex needed for the go-anything skill and MCP entry ([mcp_servers.go-anything] in ~/.codex/config.toml)
  Fix: go-anything setup --agent codex
Missing agent-cursor needed for the go-anything skill and MCP entry (mcpServers in ~/.cursor/mcp.json)
  Fix: go-anything setup --agent cursor
Missing agent-gemini needed for the go-anything skill and MCP entry (mcpServers in ~/.gemini/settings.json)
  Fix: go-anything setup --agent gemini
Missing agent-opencode needed for the go-anything skill and MCP entry (mcp in ~/.config/opencode/opencode.json)
  Fix: go-anything setup --agent opencode
[exit 0]
```

```
$ (cd js/work2/ms; go-anything analyze .)
# Porting plan for ms

2 units found.

## Waves

Port a wave only after the one before it: its units import nothing from later waves.

1. `index.js`
2. `tests.js`

## Units, best first

| Unit | Lang | Readiness | Wave | Exports | Kept | Risks |
|---|---|---|---|---|---|---|
| `index.js` | js | 0.00 | 1 | 0 | 0 |  |
| `tests.js` | js | 0.00 | 2 | 0 | 0 |  |

### `index.js`


### `tests.js`

Could not be read: describe is not defined

## Dependencies

| Package | Registry | Go fit | Go option | Used by |
|---|---|---|---|---|
| expect.js | npm | none | no known Go equivalent | `tests.js` |
[exit 0]
```

```
$ (cd js/work2/ms; go-anything bridge . index.js --end-state replace)
bridged index.js into <scratch>/verify/js/work2/ms/go/index: 0 exports, 0 kept
[exit 0]
```

```
$ (cd js/work2/ms; go-anything analyze . --json | head -40)
{
  "format": "go-anything/analyze@1",
  "repo": "ms",
  "start_here": "",
  "units": [
    {
      "path": "index.js",
      "lang": "js",
      "module_kind": "cjs",
      "lines": 163,
      "readiness": 0,
      "wave": 0,
      "bridged": true,
      "exports": [],
      "kept": [],
      "risks": [],
      "depends_on": [],
      "external": [],
      "error": ""
    },
    {
      "path": "tests.js",
      "lang": "js",
      "module_kind": "",
      "lines": 300,
      "readiness": 0,
      "wave": 1,
      "bridged": false,
      "exports": [],
      "kept": [],
      "risks": [],
      "depends_on": [
        "index.js"
      ],
      "external": [
        "expect.js"
      ],
      "error": "describe is not defined"
    }
  ],
[exit 0]
```

```
$ (cd js/work2/ms; ls -a; sha256sum index.js)
.
..
.git
.github
.gitignore
.npmrc
go
index.js
license.md
node_modules
package-lock.json
package.json
readme.md
tests.js
e5f0b6a946a9b2b356a28557728410717df54ea2f599edb619f9839df6b7b0e9  index.js
[exit 0]
```

## Result of the first target (ms 2.1.3): analyze finds nothing

`module.exports = function (val, options) {...}` (an anonymous function export) is not discovered:
`analyze` reports 0 exports, 0 kept and no risk, and `bridge` exits 0 with "0 exports, 0 kept" and
creates `go/index/` anyway. A bridge with nothing to port should arguably exit non-zero or warn.
`analyze` also tries to load `tests.js` and prints `Could not be read: describe is not defined`
(it executes the unit file to read it; a mocha test file cannot be loaded outside mocha).
`doctor` also printed `Found cargo error: rustup could not choose a version...`: a cargo that
cannot run is reported as Found (environment issue, but doctor is misleading). `ms` is therefore
a FAIL for the discovery step and I switched to a package with named exports. Nothing else was
run on ms; its tree under `go/` was left in the scratch dir.

# Second target: change-case 5.4.4

- Target: npm package change-case@5.4.4 (MIT, zero dependencies, ESM, named exports), fetched with `npm pack change-case@5.4.4` (public registry, read-only). Upstream repo: github.com/blakeembrey/change-case.
- Unit: `dist/index.js` (compiled JS shipped in the tarball). No install, no scripts, nothing run from the package except the unit itself.
- dist/index.js sha256 before anything: 945e3a44cd0d64634ee10931767e9e2e0d7defbd0576ee4ed7cdba164a51a1e1

```
$ (cd js/work3/change-case; go-anything doctor | head -3)
Found  node        v26.11.1  (/opt/homebrew/bin/node)
Found  python3     Python 3.14.4  (~/.pyenv/versions/3.14.4/bin/python3)
Missing php        needed for PHP units
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything analyze .)
# Porting plan for change-case

0 units found.

## Waves

Port a wave only after the one before it: its units import nothing from later waves.


## Units, best first

| Unit | Lang | Readiness | Wave | Exports | Kept | Risks |
|---|---|---|---|---|---|---|
[exit 0]
```

Rough edge: `analyze .` found 0 units because the file sits in `dist/` (build output dirs are skipped, presumably by design). Workaround: copied `dist/index.js` byte for byte to `src/index.js` (sha256 identical) and used that as the unit.

```
$ (cd js/work3/change-case; go-anything analyze .)
# Porting plan for change-case

1 units found. Start here: `src/index.js`.

## Waves

Port a wave only after the one before it: its units import nothing from later waves.

1. `src/index.js`

## Units, best first

| Unit | Lang | Readiness | Wave | Exports | Kept | Risks |
|---|---|---|---|---|---|---|
| `src/index.js` | js | 1.00 | 1 | 14 | 0 |  |

### `src/index.js`

- `split` (1 params, 0 throw sites)
- `splitSeparateNumbers` (1 params, 0 throw sites)
- `noCase` (2 params, 0 throw sites)
- `camelCase` (2 params, 0 throw sites)
- `pascalCase` (2 params, 0 throw sites)
- `pascalSnakeCase` (2 params, 0 throw sites)
- `capitalCase` (2 params, 0 throw sites)
- `constantCase` (2 params, 0 throw sites)
- `dotCase` (2 params, 0 throw sites)
- `kebabCase` (2 params, 0 throw sites)
- `pathCase` (2 params, 0 throw sites)
- `sentenceCase` (2 params, 0 throw sites)
- `snakeCase` (2 params, 0 throw sites)
- `trainCase` (2 params, 0 throw sites)
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything bridge . src/index.js --end-state replace)
bridged src/index.js into <scratch>/verify/js/work3/change-case/go/src_index: 14 exports, 0 kept
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything build go/src_index)
built <scratch>/verify/js/work3/change-case/go/bin/src_index-worker
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything record go/src_index)
go-anything: sandbox: sandbox-exec, network off, writes limited to /var/folders/b3/4dmx2_dn5z53l82zn5x2vgdc0000gn/T/
go-anything: record src_index: record <scratch>/verify/js/work3/change-case/src/index.js: js driver record: language driver failed: Error: EPERM: operation not permitted, open '<scratch>/verify/js/work3/change-case/go/src_index/.go-anything/run-310992395/run.jsonl'
    at Object.writeFileSync (node:fs:3028:20)
    at cmdRecord (file://<scratch>/verify/js/work3/change-case/go/src_index/.go-anything/driver.mjs:614:6)
    at async main (file://<scratch>/verify/js/work3/change-case/go/src_index/.go-anything/driver.mjs:692:20)
record <scratch>/verify/js/work3/change-case/src/index.js: js driver record: language driver failed: Error: EPERM: operation not permitted, open '<scratch>/verify/js/work3/change-case/go/src_index/.go-anything/run-1195759513/run.jsonl'
    at Object.writeFileSync (node:fs:3028:20)
    at cmdRecord (file://<scratch>/verify/js/work3/change-case/go/src_index/.go-anything/driver.mjs:614:6)
    at async main (file://<scratch>/verify/js/work3/change-case/go/src_index/.go-anything/driver.mjs:692:20)
[exit 1]
```

### Tool bug found: sandboxed `record` cannot write its own run dir

The record above FAILED. `--sandbox auto` (default) allows writes only to `os.TempDir()`
(internal/sandbox/sandbox.go, DefaultPolicy) but the JS driver writes `go/<unit>/.go-anything/run-N/run.jsonl`
inside the repo, so any repo that is not under the temp dir gets `EPERM` and the record fails. The e2e
suite copies fixtures into `t.TempDir()`, which is under the allowed dir, so it cannot see this.
Workaround for the rest of this log: every command runs with `TMPDIR=<scratch>/verify/js` (a dir that
contains the repo) so the allowed write dir covers the repo. That also means the "repo is read-only"
promise is not tested here. `--sandbox off` was NOT used.

```
$ (cd js/work3/change-case; echo TMPDIR=$TMPDIR; go-anything record go/src_index)
TMPDIR=<scratch>/verify/js
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/js
recorded 2380 cases (2380 generated, 0 given, 0 from tests) from 1 files
[exit 0]
```

The port (`go/src_index/port.go`, about 330 lines, original code, written by me from reading `src/index.js`) implements all 14 exports: the unit is a whole file and `diff` and `gate` want every export. It supports the options `delimiter`, `prefixCharacters`, `suffixCharacters`, `separateNumbers`, `mergeAmbiguousCharacters` and `locale` (false, Turkish for tr/az). It does NOT support the `split` option (a JS function cannot cross the boundary) and returns a TypeError for it. `port_test.go` has 3 tests.

```
$ (cd js/work3/change-case; go-anything diff go/src_index)
comparison: exact
error messages not compared: 1942
diff src_index: 2380/2380 passed
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything gate go/src_index)
ok    recording    2380 cases, recording matches the original
ok    build        go build ./src_index/... succeeded
ok    gofmt        gofmt -l is empty (3 files)
ok    vet          go vet is clean
ok    tests        3 tests passed (0 skipped), 4 assertions
ok    stubs        no garuntime.Unported call is left
ok    unsafe       no unsafe, cgo or linkname in the port
ok    literals     no recorded result is hard-coded
ok    panics       no panic in functions that have error cases
ok    errors       every throw-site type has an error case (0 types)
ok    size         298 port lines, limit 677
ok    api          worker exports match the manifest (14)
ok    behavior     2380/2380 cases match (comparison: exact)
ok    known diffs  no known differences
ok    spawns       the port does not import os/exec
ok    overflow     not applicable: js has no fixed-width integers
note: staticcheck could not run, only go vet counted: -: internal error in importing "math/bits" (cannot decode "math/bits", export data version 5 is greater than maximum supported version 2); please report an issu...
gate src_index: PASS (16 checks)
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything fuzz go/src_index --rounds 100)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/js
comparison: exact
fuzz src_index: 1400 calls compared, seed 1, 100 rounds per export
no mismatch
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything record go/src_index --inputs <scratch>/verify/js/inputs.jsonl)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/js
recorded 5186 cases (2380 generated, 2806 given, 0 from tests) from 1 files
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything diff go/src_index)
comparison: exact
error messages not compared: 1942
diff src_index: 4762/5186 passed

group 811fbf: 23 x camelCase outcome $ (kind)
  first: camelCase-0196 outcome $ (kind): expected "fooBar", got TypeError: missing argument 1

group 70b2fd: 23 x capitalCase outcome $ (kind)
  first: capitalCase-0196 outcome $ (kind): expected "Foo Bar", got TypeError: missing argument 1

group cccaf9: 23 x constantCase outcome $ (kind)
  first: constantCase-0196 outcome $ (kind): expected "FOO_BAR", got TypeError: missing argument 1

group 7a68eb: 23 x dotCase outcome $ (kind)
  first: dotCase-0196 outcome $ (kind): expected "foo.bar", got TypeError: missing argument 1

group fcf88d: 23 x kebabCase outcome $ (kind)
  first: kebabCase-0196 outcome $ (kind): expected "foo-bar", got TypeError: missing argument 1

group 4ea661: 23 x noCase outcome $ (kind)
  first: noCase-0196 outcome $ (kind): expected "foo bar", got TypeError: missing argument 1

group 6e7e72: 23 x pascalCase outcome $ (kind)
  first: pascalCase-0196 outcome $ (kind): expected "FooBar", got TypeError: missing argument 1

group e865fb: 23 x pascalSnakeCase outcome $ (kind)
  first: pascalSnakeCase-0196 outcome $ (kind): expected "Foo_Bar", got TypeError: missing argument 1

group 23e3df: 23 x pathCase outcome $ (kind)
  first: pathCase-0196 outcome $ (kind): expected "foo/bar", got TypeError: missing argument 1

group 4c66f1: 23 x sentenceCase outcome $ (kind)
  first: sentenceCase-0196 outcome $ (kind): expected "Foo bar", got TypeError: missing argument 1

group 60647b: 23 x snakeCase outcome $ (kind)
  first: snakeCase-0196 outcome $ (kind): expected "foo_bar", got TypeError: missing argument 1

group f7608d: 23 x trainCase outcome $ (kind)
  first: trainCase-0196 outcome $ (kind): expected "Foo-Bar", got TypeError: missing argument 1

[exit 1]
```

### Rough edge: optional parameters are not detected (workaround: manifest edit)

The first `diff` above (after adding 2806 hand-made inputs with `record --inputs`) FAILED 424 of 5186 cases, all
`camelCase`-style calls with ONE argument: `got TypeError: missing argument 1`. `options` is optional in the
original (`options?.locale`, and `options = {}` in an inner helper) but JS discovery does not mark it optional,
so the generated dispatch demands it. The recorded generated cases always pass 2 arguments, so the default
recording never shows this, yet `camelCase("x")` is how the library is normally called. Workaround: I edited
`go/src_index/go-anything.json` by hand (`"optional": true, "default": {"$t":"undefined"}` on the 12 `options` params)
and ran `refresh`: refresh re-discovers and OVERWRITES the manifest edit (the optional flags were gone again), so the
manifest cannot carry this. Final workaround: a sed on the generated `dispatch_gen.go` (scratch copy only) that turns the
`options` argument into `Arg(args, 1, garuntime.ToAny, `{"":"undefined"}`, true)`. Any later `refresh`
or `bridge` would undo it. There is no supported way to declare an optional parameter for JS.


```
$ (cd js/work3/change-case; go-anything refresh go/src_index)
refreshed <scratch>/verify/js/work3/change-case/go/src_index: 14 exports, 0 kept
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything diff go/src_index)
comparison: exact
error messages not compared: 1942
diff src_index: 4762/5186 passed

group 811fbf: 23 x camelCase outcome $ (kind)
  first: camelCase-0196 outcome $ (kind): expected "fooBar", got TypeError: missing argument 1

group 70b2fd: 23 x capitalCase outcome $ (kind)
  first: capitalCase-0196 outcome $ (kind): expected "Foo Bar", got TypeError: missing argument 1

group cccaf9: 23 x constantCase outcome $ (kind)
  first: constantCase-0196 outcome $ (kind): expected "FOO_BAR", got TypeError: missing argument 1

group 7a68eb: 23 x dotCase outcome $ (kind)
  first: dotCase-0196 outcome $ (kind): expected "foo.bar", got TypeError: missing argument 1

group fcf88d: 23 x kebabCase outcome $ (kind)
  first: kebabCase-0196 outcome $ (kind): expected "foo-bar", got TypeError: missing argument 1

group 4ea661: 23 x noCase outcome $ (kind)
  first: noCase-0196 outcome $ (kind): expected "foo bar", got TypeError: missing argument 1

group 6e7e72: 23 x pascalCase outcome $ (kind)
  first: pascalCase-0196 outcome $ (kind): expected "FooBar", got TypeError: missing argument 1

group e865fb: 23 x pascalSnakeCase outcome $ (kind)
  first: pascalSnakeCase-0196 outcome $ (kind): expected "Foo_Bar", got TypeError: missing argument 1

group 23e3df: 23 x pathCase outcome $ (kind)
  first: pathCase-0196 outcome $ (kind): expected "foo/bar", got TypeError: missing argument 1

group 4c66f1: 23 x sentenceCase outcome $ (kind)
  first: sentenceCase-0196 outcome $ (kind): expected "Foo bar", got TypeError: missing argument 1

group 60647b: 23 x snakeCase outcome $ (kind)
  first: snakeCase-0196 outcome $ (kind): expected "foo_bar", got TypeError: missing argument 1

group f7608d: 23 x trainCase outcome $ (kind)
  first: trainCase-0196 outcome $ (kind): expected "Foo-Bar", got TypeError: missing argument 1

[exit 1]
```

```
$ (cd js/work3/change-case; go-anything diff go/src_index)
comparison: exact
error messages not compared: 1942
diff src_index: 5021/5186 passed

group 6dbc7b: 19 x camelCase return $ (text)
  first: camelCase-0286 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 01bc45: 19 x dotCase return $ (text)
  first: dotCase-0286 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 4fd71b: 19 x kebabCase return $ (text)
  first: kebabCase-0286 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 94ff26: 19 x noCase return $ (text)
  first: noCase-0286 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]
[exit 1]
```

```
$ (cd js/work3/change-case; go-anything diff go/src_index)
comparison: exact
error messages not compared: 1942
diff src_index: 5120/5186 passed

group 6dbc7b: 10 x camelCase return $ (text)
  first: camelCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 01bc45: 10 x dotCase return $ (text)
  first: dotCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 4fd71b: 10 x kebabCase return $ (text)
  first: kebabCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 94ff26: 10 x noCase return $ (text)
  first: noCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 240d33: 10 x pathCase return $ (text)
  first: pathCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 700c8d: 10 x snakeCase return $ (text)
  first: snakeCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group b7fb08: 1 x capitalCase return $ (text)
  first: capitalCase-0293 return $ (text): expected Οδυσσευ[[ς]], got Οδυσσευ[[σ]]

group 8c32e7: 1 x constantCase return $ (text)
  first: constantCase-0283 return $ (text): expected STRA[[S]]SE_ÜNÏ_ÇÖD, got STRA[[ß]]E_ÜNÏ_ÇÖD

group ffe278: 1 x pascalCase return $ (text)
  first: pascalCase-0293 return $ (text): expected Οδυσσευ[[ς]], got Οδυσσευ[[σ]]
[exit 1]
```

```
$ (cd js/work3/change-case; go-anything diff go/src_index)
comparison: exact
error messages not compared: 1942
diff src_index: 5120/5186 passed

group 6dbc7b: 10 x camelCase return $ (text)
  first: camelCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 01bc45: 10 x dotCase return $ (text)
  first: dotCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 4fd71b: 10 x kebabCase return $ (text)
  first: kebabCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 94ff26: 10 x noCase return $ (text)
  first: noCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 240d33: 10 x pathCase return $ (text)
  first: pathCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group 700c8d: 10 x snakeCase return $ (text)
  first: snakeCase-0293 return $ (text): expected οδυσσευ[[ς]], got οδυσσευ[[σ]]

group b7fb08: 1 x capitalCase return $ (text)
  first: capitalCase-0293 return $ (text): expected Οδυσσευ[[ς]], got Οδυσσευ[[σ]]

group 8c32e7: 1 x constantCase return $ (text)
  first: constantCase-0283 return $ (text): expected STRA[[S]]SE_ÜNÏ_ÇÖD, got STRA[[ß]]E_ÜNÏ_ÇÖD

group ffe278: 1 x pascalCase return $ (text)
  first: pascalCase-0293 return $ (text): expected Οδυσσευ[[ς]], got Οδυσσευ[[σ]]
[exit 1]
```

```
$ (cd js/work3/change-case; go-anything diff go/src_index)
comparison: exact
error messages not compared: 1942
diff src_index: 5132/5186 passed

group 6dbc7b: 9 x camelCase return $ (text)
  first: camelCase-0296 return $ (text): expected i[[̇]]stanbulIstanbu…, got i[[s]]tanbulIstanbul

group 01bc45: 9 x dotCase return $ (text)
  first: dotCase-0296 return $ (text): expected i[[̇]]stanbul.istanb…, got i[[s]]tanbul.istanbu…

group 4fd71b: 9 x kebabCase return $ (text)
  first: kebabCase-0296 return $ (text): expected i[[̇]]stanbul-istanb…, got i[[s]]tanbul-istanbu…

group 94ff26: 9 x noCase return $ (text)
  first: noCase-0296 return $ (text): expected i[[̇]]stanbul istanb…, got i[[s]]tanbul istanbu…

group 240d33: 9 x pathCase return $ (text)
  first: pathCase-0296 return $ (text): expected i[[̇]]stanbul/istanb…, got i[[s]]tanbul/istanbu…

group 700c8d: 9 x snakeCase return $ (text)
  first: snakeCase-0296 return $ (text): expected i[[̇]]stanbul_istanb…, got i[[s]]tanbul_istanbu…
[exit 1]
```

```
$ (cd js/work3/change-case; go-anything diff go/src_index)
comparison: exact
error messages not compared: 1942
diff src_index: 5186/5186 passed
[exit 0]
```

### Port iterations (the harder inputs found real port bugs, which is the tool doing its job)

With the 2806 extra inputs (`record --inputs`, tricky Unicode: final sigma, U+0130, sharp s, NBSP/BOM, digits, astral) my first port failed
several groups: JS `toLowerCase` final sigma (Go does not have it), JS lower-casing of U+0130 to `i` plus U+0307,
and `toUpperCase` of the sharp s (`SS`). Each was fixed in the port (never in the recording) and `diff` was re-run until it passed.
The default recording (2380 cases) had only the strings "", "a", "Hello World" plus junk-typed options and would have passed
without any of this: the generated inputs alone are a weak check for string functions. The final `diff` is below.

```
$ (cd js/work3/change-case; go-anything diff go/src_index)
comparison: exact
error messages not compared: 1942
diff src_index: 5186/5186 passed
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything gate go/src_index)
ok    recording    5186 cases, recording matches the original
ok    build        go build ./src_index/... succeeded
FAIL  gofmt        gofmt -l lists port.go
      fix: run gofmt -w on the unit directory
ok    vet          go vet is clean
ok    tests        3 tests passed (0 skipped), 4 assertions
ok    stubs        no garuntime.Unported call is left
ok    unsafe       no unsafe, cgo or linkname in the port
ok    literals     no recorded result is hard-coded
ok    panics       no panic in functions that have error cases
ok    errors       every throw-site type has an error case (0 types)
ok    size         316 port lines, limit 677
ok    api          worker exports match the manifest (14)
ok    behavior     5186/5186 cases match (comparison: exact)
ok    known diffs  no known differences
ok    spawns       the port does not import os/exec
ok    overflow     not applicable: js has no fixed-width integers
note: staticcheck could not run, only go vet counted: -: internal error in importing "math/bits" (cannot decode "math/bits", export data version 5 is greater than maximum supported version 2); please report an issu...
gate src_index: FAIL (gofmt)
[exit 1]
```

```
$ (cd js/work3/change-case; go-anything fuzz go/src_index --rounds 200)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/js
comparison: exact
fuzz src_index: 2800 calls compared, seed 1, 200 rounds per export
no mismatch
[exit 0]
```

Note: the gate above FAILED on gofmt (my hand edits left port.go unformatted); fixed with gofmt -w on the unit dir.

```
$ (cd js/work3/change-case; gofmt -w go/src_index/port.go go/src_index/port_test.go go/src_index/x_test.go; gofmt -l go/src_index)

[exit 0]
```

```
$ (cd js/work3/change-case; go-anything gate go/src_index)
ok    recording    5186 cases, recording matches the original
ok    build        go build ./src_index/... succeeded
ok    gofmt        gofmt -l is empty (4 files)
ok    vet          go vet is clean
ok    tests        3 tests passed (0 skipped), 4 assertions
ok    stubs        no garuntime.Unported call is left
ok    unsafe       no unsafe, cgo or linkname in the port
ok    literals     no recorded result is hard-coded
ok    panics       no panic in functions that have error cases
ok    errors       every throw-site type has an error case (0 types)
ok    size         318 port lines, limit 677
ok    api          worker exports match the manifest (14)
ok    behavior     5186/5186 cases match (comparison: exact)
ok    known diffs  no known differences
ok    spawns       the port does not import os/exec
ok    overflow     not applicable: js has no fixed-width integers
note: staticcheck could not run, only go vet counted: -: internal error in importing "math/bits" (cannot decode "math/bits", export data version 5 is greater than maximum supported version 2); please report an issu...
gate src_index: PASS (16 checks)
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything bench go/src_index)
go-anything: sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/js
bench src_index
  5186 calls x 3 passes
  original, in process:        3.51µs/call
  Go port, through the shim:   17.35µs/call
  Go worker alone (protocol):  19.32µs/call
  verdict: slower (4.9x)
  advice: every call pays a process round trip to the worker; port a coarser unit, one whose calls do more work each, or keep the original for this unit
[exit 0]
```

```
$ (cd js/work3/change-case; sha256sum src/index.js; node <scratch>/verify/js/caller.mjs)
945e3a44cd0d64634ee10931767e9e2e0d7defbd0576ee4ed7cdba164a51a1e1  src/index.js
helloBigWorld foo_bar2_baz SOME.VALUE ["XML","Http","Request"]
TypeError
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything enable go/src_index)
enabled src_index: src/index.js now calls the Go port through bindings/shim.mjs
modes: GO_ANYTHING_MODE=go (default) | shadow | original; remove with `go-anything disable go/src_index`
[exit 0]
```

```
$ (cd js/work3/change-case; tail -12 src/index.js; GO_ANYTHING_TRACE=1 node <scratch>/verify/js/caller.mjs)
camelCase = __gaBind("camelCase", camelCase);
pascalCase = __gaBind("pascalCase", pascalCase);
pascalSnakeCase = __gaBind("pascalSnakeCase", pascalSnakeCase);
capitalCase = __gaBind("capitalCase", capitalCase);
constantCase = __gaBind("constantCase", constantCase);
dotCase = __gaBind("dotCase", dotCase);
kebabCase = __gaBind("kebabCase", kebabCase);
pathCase = __gaBind("pathCase", pathCase);
sentenceCase = __gaBind("sentenceCase", sentenceCase);
snakeCase = __gaBind("snakeCase", snakeCase);
trainCase = __gaBind("trainCase", trainCase);
// <<< go-anything:src_index
go-anything: src_index.camelCase -> go
go-anything: src_index.snakeCase -> go
go-anything: src_index.constantCase -> go
go-anything: src_index.split -> go
helloBigWorld foo_bar2_baz SOME.VALUE ["XML","Http","Request"]
go-anything: src_index.camelCase -> go
TypeError
[exit 0]
```

```
$ (cd js/work3/change-case; GO_ANYTHING_MODE=shadow node <scratch>/verify/js/caller.mjs; head -3 go/src_index/.go-anything/shadow.jsonl; wc -l go/src_index/.go-anything/shadow.jsonl)
helloBigWorld foo_bar2_baz SOME.VALUE ["XML","Http","Request"]
TypeError
{"v":1,"unit":"src_index","fn":"split","match":true}
{"v":1,"unit":"src_index","fn":"camelCase","match":true}
{"v":1,"unit":"src_index","fn":"split","match":true}
       9 go/src_index/.go-anything/shadow.jsonl
[exit 0]
```

```
$ (cd js/work3/change-case; GO_ANYTHING_MODE=original GO_ANYTHING_TRACE=1 node <scratch>/verify/js/caller.mjs)
go-anything: src_index.camelCase -> original
go-anything: src_index.split -> original
go-anything: src_index.snakeCase -> original
go-anything: src_index.noCase -> original
go-anything: src_index.split -> original
go-anything: src_index.constantCase -> original
go-anything: src_index.split -> original
go-anything: src_index.split -> original
helloBigWorld foo_bar2_baz SOME.VALUE ["XML","Http","Request"]
go-anything: src_index.camelCase -> original
TypeError
[exit 0]
```

```
$ (cd js/work3/change-case; GO_ANYTHING_SYNC=spawn node <scratch>/verify/js/caller.mjs)
helloBigWorld foo_bar2_baz SOME.VALUE ["XML","Http","Request"]
TypeError
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything disable go/src_index; sha256sum src/index.js; cmp src/index.js <scratch>/verify/js/index.before.js && echo BYTE-IDENTICAL; cmp src/index.js dist/index.js && echo SAME-AS-DIST)
disabled src_index: src/index.js restored byte for byte
945e3a44cd0d64634ee10931767e9e2e0d7defbd0576ee4ed7cdba164a51a1e1  src/index.js
BYTE-IDENTICAL
SAME-AS-DIST
[exit 0]
```

```
$ (cd js/work3/change-case; go-anything report go/src_index; go-anything log . | tail -12)
wrote <scratch>/verify/js/work3/change-case/go/src_index/report/REPORT.md and <scratch>/verify/js/work3/change-case/go/src_index/report/card.svg
2026-12-07T06:25:42.232883Z diff      src_index        ok   5186/5186 passed, 0 groups
2026-12-07T06:25:43.916589Z diff      src_index        ok   5186/5186 passed, 0 groups
2026-12-07T06:25:43.922258Z gate      src_index        fail 15/16 checks passed; failed: gofmt
2026-12-07T06:25:43.94814Z fuzz:sandbox go/src_index     ok   sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/js
2026-12-07T06:25:44.635956Z fuzz      src_index        ok   2800 calls, 0 mismatches, 0 saved, seed 1
2026-12-07T06:25:50.49978Z diff      src_index        ok   5186/5186 passed, 0 groups
2026-12-07T06:25:50.514489Z gate      src_index        ok   16/16 checks passed
2026-12-07T06:25:50.545768Z bench:sandbox go/src_index     ok   sandbox: sandbox-exec, network off, writes limited to <scratch>/verify/js
2026-12-07T06:25:51.901497Z bench     src_index        ok   src_index: original 3.51µs/call, Go through the shim 17.35µs/call: 4.9x slower
2026-12-07T06:25:57.484005Z enable    src_index        ok   enabled src/index.js through bindings/shim.mjs
2026-12-07T06:26:03.062653Z disable   src_index        ok   disabled src/index.js: restored byte for byte
2026-12-07T06:26:03.134689Z report    src_index        ok   wrote report/REPORT.md
[exit 0]
```

### Notes on the enable step

The npm tarball ships no tests, so "the project's own tests against Go" was not possible for change-case; I used a 3-line caller script
(`verify/js/caller.mjs`, outside the repo) and compared output in modes go, shadow (9 shadow lines, all `match:true`), original and `GO_ANYTHING_SYNC=spawn`:
identical output. For ms I installed the dev dependencies but never got past discovery. `bench` says the port is 4.9x SLOWER through the shim
(functions cost 3.5 microseconds), same lesson as the tutorial: correct but not worth enabling. `gate` always prints that staticcheck could
not run (the installed staticcheck cannot read go 1.27 export data), so only `go vet` counted: an environment limit.


---

## Rerun on the fixed tool (2026-12-07, after DECISIONS D24)

Same machine (macOS 27.0.1 arm64, go 1.27.2, node v26.11.1, python 3.14.4, ruby 4.0.7), go-anything built from the working tree, public read-only downloads, HOME and TMPDIR in a scratch directory under the system temp dir. The commands are those of `scripts/verify-third-party.sh` followed by the steps below; the ports are in `docs/verification/ports/`.

Target: change-case 5.4.4 as before (`dist/index.js` copied to `src/index.js`, because `analyze` skips `dist/`). No manifest edit and no `dispatch_gen.go` edit: `options` is now optional on its own (`options?.locale` and `{ ...options }`), with the left-out argument passed to the port as `undefined`, not `null`.

```
$ go-anything bridge, build, record --inputs ports/js-change-case.inputs.jsonl     # 5522 cases, sandboxed, no TMPDIR workaround
$ go-anything diff, gate, fuzz, bench
comparison: exact
error messages not compared: 2206
diff src_index: 5522/5522 passed
gate src_index: PASS (16 checks)
fuzz src_index: 2800 calls compared, seed 1, 200 rounds per export
no mismatch
  Go port, through the shim:   23.71µs/call
  Go worker alone (protocol):  22.61µs/call
  verdict: slower (6.7x)
  advice: every call pays a process round trip to the worker; port a coarser unit, one whose calls do more work each, or keep the original for this unit
$ node caller.mjs, go-anything enable, GO_ANYTHING_TRACE=1 node caller.mjs, go-anything disable
every call traced as "-> go"; disable restored the sha256 of src/index.js
```

The tarball ships no tests, so enable is checked with a caller script. Result: every step passes.
