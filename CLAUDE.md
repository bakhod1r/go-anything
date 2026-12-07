# Contributor notes for agents

Read PLAN.md first. It is the spec. This file is the short version of the rules.

## Commands

```
make test      # vet, gofmt check, go test
make race      # go test -race ./...
make lint      # golangci-lint run ./...
make cover     # coverage gate (80% on the model and core packages)
make fuzz      # native fuzz targets, FUZZTIME=30s each
make golden    # rewrite golden files after an intended output change
```

## Rules

- Follow the Engineering standards section of PLAN.md. They override anything else in the plan.
- `internal/archtest` enforces the package layers. Give every new package a `doc.go` and a layer.
- No new dependency without an ADR in DECISIONS.md and the maintainer's yes.
- Fail closed. When the plan is silent, pick the simplest behavior that refuses rather than allows,
  and record it in DECISIONS.md.
- Every gate check needs a selftest plant that makes it fail.
- `context.Context` first, `%w` for wrapped errors, `errors.Is` and `errors.As` for matching,
  no `panic` in library code, no package-level mutable state, no `init()` registration.
- Every subprocess goes through `process.Run`. Every file write goes through `fsutil`.
- Output must be deterministic. Golden files prove it.
- Original code only. Do not copy text, code or branding from other projects.
- Never run `git commit` or `git push`, and do not delete files: overwrite them.
