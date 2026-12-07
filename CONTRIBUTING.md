# Contributing to go-anything

Thanks for helping. This page covers setup, the checks every change must pass, and the two most
common kinds of contribution: a new language and a new gate check.

## Setup

You need Go 1.23 or newer. Clone the repo and run:

```
make tools   # installs the helper binaries
make test    # vet, gofmt check, unit tests
```

Other useful targets: `make race`, `make lint`, `make cover` (80% gate on the core packages),
`make fuzz`, `make golden` (rewrite golden files after an intended output change) and `make e2e`
(needs the real language runtimes installed).

## Ground rules

- Read PLAN.md and CLAUDE.md. They are the spec and the short rule list.
- Original work only. Do not paste text, code or branding from other projects.
- No new dependency without an entry in DECISIONS.md and a maintainer's agreement.
- `context.Context` goes first, wrap errors with `%w`, no `panic` in library code, no package-level
  mutable state, no `init()` registration.
- Subprocesses go through `process.Run`; file writes go through `fsutil`.
- Output must be deterministic. Golden files prove it.
- Every new package needs a `doc.go` and a layer that `internal/archtest` accepts.
- Fail closed: when unsure, refuse rather than allow, and record the choice in DECISIONS.md.

## Adding a language

1. Write the driver for the language.
2. Add its LAT entry.
3. Document it in the languages doc.
4. Add a fixture under `testdata/` and an e2e test behind the `e2e` build tag.
5. Run `make test` and, if the runtime is installed, `go test -tags e2e -run <Family> ./e2e/...`.

## Adding a gate check

1. Implement the check.
2. Add a selftest plant: a small input that makes the check fail. A check without a plant will not
   be accepted.
3. Add unit tests and update golden files if output changed.

## Forking and renaming the module

Replace `github.com/bakhod1r/go-anything` with your module path in `go.mod`, in every import, and in
the `-X` ldflags of the Makefile and `.goreleaser.yaml`. Then run `make test`.

## Pull requests

Keep them focused. Fill in the PR template, show the test output, and note any docs you changed.
By contributing you agree your work is released under the repository's MIT license.
