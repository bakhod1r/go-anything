# Tutorial: porting one JavaScript file

This walkthrough ports `testdata/fixtures/js-slug/src/slug.js` (a small text kit: `slugify`,
`truncate`, `mean`, `jitter`, `mapWords`) from the first command to the last. All output below was
produced by a real run on a copy of the fixture; long absolute paths are shortened to `<repo>`.
The unit is the whole file, because go-anything ports a file's exports as one unit.

Along the way three things go less smoothly than a demo would like. They are left in on purpose:
a function that uses randomness, a dependency the port needs, and a benchmark that says "slower".

Setup:

    go build -o go-anything ./cmd/go-anything
    cp -R testdata/fixtures/js-slug /tmp/slugrepo && cd /tmp/slugrepo

## 1. doctor

    $ go-anything doctor

It lists node, python3, php, ruby, java, kotlinc, dotnet, cc, c++, cargo, gofmt and staticcheck,
then the five agent setups. For JavaScript only `node` and `gofmt` matter:

    Found  node        v26.11.1  (/opt/homebrew/bin/node)
    Missing php        needed for PHP units
      Fix: install PHP 8.1 or newer (brew install php, apt install php-cli)
    Found  gofmt         (/usr/local/go/bin/gofmt)
    Missing agent-claude needed for the go-anything skill and MCP entry ...
      Fix: go-anything setup --agent claude

Missing tools for other languages do not matter here; the exit code was 0. Per reference.md it is 3 only
when gofmt is missing.

## 2. analyze

    $ go-anything analyze .
    # Porting plan for slugrepo

    1 units found. Start here: `src/slug.js`.
    ...
    | Unit | Lang | Readiness | Wave | Exports | Kept | Risks |
    | `src/slug.js` | js | 0.70 | 1 | 4 | 1 | randomness |

    - `slugify` (2 params, 1 throw sites)
    - `truncate` (2 params, 2 throw sites)
    - `mean` (1 params, 1 throw sites)
    - `jitter` (1 params, 0 throw sites)
    - `mapWords` stays in the original: takes a callback (callback)

`mapWords` takes a callback, so it is kept in the original and never ported. The `randomness` risk
is `jitter`; hold that thought for step 4.

## 3. bridge, build, record

    $ go-anything bridge . src/slug.js --end-state replace
    bridged src/slug.js into <repo>/go/src_slug: 4 exports, 1 kept
      kept mapWords: takes a callback (callback)

Note the unit directory is `go/src_slug` (the path with `/` turned into `_`), not `go/slug`. The Go
package inside is named `slug`. Using the wrong directory gives
`go/slug has no go-anything.json: unit is not bridged`.

The directory holds stubs: `port.go` (every function returns an `Unported` error), `port_test.go`,
the generated `dispatch_gen.go`, the worker in `cmd/worker`, and `go-anything.json` (the manifest).

    $ go-anything build go/src_slug
    built <repo>/go/bin/src_slug-worker

    $ go-anything record go/src_slug
    recorded 505 cases (505 generated, 0 given, 0 from tests) from 1 files
    dropped 0 inputs, 7 nondeterministic

Recording runs the original JavaScript. Here that is harmless. The 7 nondeterministic inputs are
`jitter` calls whose answers changed between two runs; they are counted, not recorded. (The 5
`jitter` cases that were kept use NaN, infinity or huge numbers, where adding a random fraction
changes nothing.)

Next, add the calls the project's own tests make:

    $ go-anything record go/src_slug --from-tests -- node --test
    recorded 509 cases (505 generated, 0 given, 4 from tests) from 1 files
    dropped 0 inputs, 7 nondeterministic

A case line looks like this (the schema is in reference.md):

    {"v":1,"id":"truncate-0003","fn":"truncate","args":["",-1],"result":{"err":{"type":"RangeError","message":"n must not be negative"}},...}

## 4. Confirm the stubs fail

    $ go-anything diff go/src_slug
    comparison loosened: 7 inputs dropped
    error messages not compared: 133
    diff src_slug: 0/505 passed

    group 347aa3: 244 x slugify outcome $ (kind)
      first: slugify-0000 outcome $ (kind): expected "", got Unported: slugify is not ported ...
    group 1b49b1: 120 x truncate throw $.type (type)
      first: truncate-0003 throw $.type (type): expected RangeError, got Unported
    ...

Exit code 1. Mismatches are grouped by function, channel and path; fix one group at a time.

## 5. Write the port

Replace `go/src_slug/port.go` and `port_test.go`. The port, in full:

```go
package slug

import (
	"math"
	"math/rand/v2"
	"strings"
	"unicode/utf16"

	"goanything.local/slugrepo/internal/garuntime"
	"golang.org/x/text/unicode/norm"
)

func Slugify(s string, sep string) (string, error) {
	if sep == "" {
		return "", garuntime.Errorf("TypeError", "separator must not be empty")
	}
	var words []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	for _, r := range norm.NFKD.String(s) {
		if r >= 0x300 && r <= 0x36f {
			continue
		}
		r = []rune(strings.ToLower(string(r)))[0]
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return strings.Join(words, sep), nil
}

func Truncate(s string, n float64) (string, error) {
	if math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) {
		return "", garuntime.Errorf("TypeError", "n must be an integer")
	}
	if n < 0 {
		return "", garuntime.Errorf("RangeError", "n must not be negative")
	}
	u := utf16.Encode([]rune(s)) // JavaScript lengths count UTF-16 units
	if float64(len(u)) <= n {
		return s, nil
	}
	return string(utf16.Decode(u[:int(n)])), nil
}

func Mean(xs []float64) (float64, error) {
	if len(xs) == 0 {
		return 0, garuntime.Errorf("RangeError", "mean of an empty list")
	}
	sum := 0.0
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs)), nil
}

func Jitter(n float64) (float64, error) { return n + rand.Float64(), nil }
```

`port_test.go` holds three small tests (one per ported behavior). The gate needs at least one that
is not skipped.

Two things came up while writing it:

**A dependency.** `norm.NFKD` is not in the standard library. The first `diff` stopped with:

    go-anything: diff src_slug: build src_slug: go build failed: src_slug/port.go:11:2: no required module provides package golang.org/x/text/unicode/norm; to add it:
    	go get golang.org/x/text/unicode/norm

The tool does not add dependencies for you. Run `go get` in `go/` (I ran it offline against the local
module cache: `GOFLAGS=-mod=mod GOPROXY=off go get golang.org/x/text@v0.44.0`). Be aware it also
rewrote `go/go.mod` from `go 1.23` to `go 1.26.0`, because that module version requires it. Check
your `go.mod` afterwards.

**Randomness.** `jitter` returns `n + Math.random()`. A Go port cannot reproduce JavaScript's random
numbers, so the honest port uses Go's own generator, and only the cases where randomness does not
show can match. `--pin-clock` does not rescue this. Re-recording with it:

    $ go-anything record go/src_slug --pin-clock
    recorded 512 cases (512 generated, 0 given, 0 from tests) from 1 files
    $ go-anything diff go/src_slug
    comparison: exact
    diff src_slug: 505/512 passed

    group cf66f5: 7 x jitter return $ (value)
      first: jitter-0000 return $ (value): expected 0.6270739405881613, got 0.7200816277227922

The recording is now a fixed pseudo-random sequence that the Go port does not follow. So in practice
`jitter` is not worth porting on its own; leave it in JavaScript if you can. For this tutorial I
re-recorded without the pin (step 3 again) and let the gate record the 7 dropped inputs as a decision.

## 6. diff

    $ go-anything diff go/src_slug
    comparison loosened: 7 inputs dropped
    error messages not compared: 133
    diff src_slug: 505/505 passed

## 7. gate

    $ go-anything gate go/src_slug
    FAIL  recording    7 inputs were dropped or nondeterministic and 0 are accepted
          fix: record with --pin-clock, or accept them with `gate --accept-dropped 7` if the user agrees
    ok    build        go build ./src_slug/... succeeded
    ...
    skip  behavior     not run: the recording is not usable
    gate src_slug: FAIL (recording)

(Exit 1.) The fix suggested, `--pin-clock`, is exactly what did not work above. Accepting dropped
inputs loosens the verdict, so it is the project owner's decision, not the porter's. With that decision made:

    $ go-anything gate go/src_slug --accept-dropped 7
    gate loosened: --accept-dropped 7
    ok    recording    505 cases, recording matches the original (7 dropped, accepted)
    ok    tests        3 tests passed (0 skipped), 7 assertions
    ok    literals     no recorded result is hard-coded
    ok    errors       every throw-site type has an error case (2 types)
    ok    size         66 port lines, limit 236
    ok    behavior     505/505 cases match (comparison loosened: 7 inputs dropped)
    ...
    gate src_slug: PASS (16 checks)

The `staticcheck` note in the output (`could not run, only go vet counted`) is printed when the
installed staticcheck cannot read the installed Go's export data. The gate still passes on `go vet`.

## 8. fuzz and bench

    $ go-anything fuzz go/src_slug --rounds 100 --save
    fuzz src_slug: 313 calls compared, seed 1, 100 rounds per export (0 dropped, 87 nondeterministic)
    no mismatch

    $ go-anything bench go/src_slug
      509 calls x 3 passes
      original, in process:        450ns/call
      Go port, through the shim:   17.23µs/call
      Go worker alone (protocol):  21.02µs/call
      verdict: slower (38.5x)
      advice: every call pays a process round trip to the worker; port a coarser unit, one whose calls do more work each, or keep the original for this unit

This is the real lesson of the fixture. These functions cost under a microsecond in JavaScript, and
every call to the port crosses a process boundary. Porting them alone makes the program slower.
A real port targets something hot and heavy (see `profile`). The one-command `go` flow would refuse to enable
this port without `--accept-slower`. Here we use `enable` directly, purely to show the switch.

## 9. enable, shadow, disable

    $ go-anything enable go/src_slug
    enabled src_slug: src/slug.js now calls the Go port through bindings/shim.mjs
    modes: GO_ANYTHING_MODE=go (default) | shadow | original; remove with `go-anything disable go/src_slug`

The end of `src/slug.js` now has one marked block:

    // >>> go-anything:src_slug on -- remove with `go-anything disable go/src_slug`; do not edit inside
    import { __gaBind } from "../go/src_slug/bindings/shim.mjs";
    slugify = __gaBind("slugify", slugify);
    truncate = __gaBind("truncate", truncate);
    mean = __gaBind("mean", mean);
    jitter = __gaBind("jitter", jitter);
    // <<< go-anything:src_slug

A caller script and the trace:

    $ GO_ANYTHING_TRACE=1 node t.mjs
    go-anything: src_slug.slugify -> go
    go-anything: src_slug.truncate -> go
    hello-world abc
    go-anything: src_slug.slugify -> go
    TypeError: separator must not be empty

`GO_ANYTHING_MODE=original` routes the same calls to the JavaScript, and `GO_ANYTHING_MODE=shadow`
runs both, returns the original's answer and logs to `go/src_slug/.go-anything/shadow.jsonl`:

    {"v":1,"unit":"src_slug","fn":"slugify","match":true}

Finally:

    $ go-anything disable go/src_slug
    disabled src_slug: src/slug.js restored byte for byte

I compared the file with a copy taken before `enable` using `cmp`; it was identical. `go-anything
report go/src_slug` then writes `report/REPORT.md` and `report/card.svg`, and `go-anything log .`
shows every step above in `go/audit.jsonl`.

## What to take away

- Fix the port, never the recording. Loosening anything (dropped inputs, tolerances) is a human call.
- Check `bench` before `enable`. A port can be correct and still not worth shipping.
- Functions with randomness or callbacks are poor candidates; the tool tells you early (`analyze`).
