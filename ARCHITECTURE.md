# Architecture

go-anything is one static Go binary. `cmd/go-anything/main.go` only builds a signal-aware
context and calls `cli.Run`. Everything else lives under `internal/`, one purpose per package.

Status: phases P0 to P10 are built (bridge, worker, lang, gen, record, diff, analyze, gate, selftest, rules, enable, bench, report, profile, goflow, fuzz, setup, mcp). Packages marked (planned) appear in later phases.

## Package layers

Dependencies point inward. `internal/archtest` parses imports and fails on any edge that breaks
these rules.

```mermaid
flowchart TD
    subgraph top[Top: wiring]
        cli
        mcp
    end
    subgraph feature[Features]
        lang
        record
        diff
        gate
        bridge
        selftest
        rules
        enable
        bench
        report
        doctor
        profile
        goflow
        fuzz
        setup
    end
    subgraph infra[Infrastructure]
        process
        fsutil
        audit
        layout
        secrets
        brand
        sandbox["sandbox (planned)"]
    end
    subgraph model[Model, in import order]
        value --> cases --> compare --> manifest
    end
    top --> feature
    top --> infra
    feature --> infra
    feature --> model
    infra --> model
```

- Model packages (`value`, `cases`, `compare`, `manifest`) import nothing internal except an
  earlier package in that order.
- Infrastructure imports model packages, and the leaf infrastructure packages (`fsutil`) where it
  needs them (see ADR D9).
- Feature packages import model and infrastructure packages.
- `cli` and `mcp` are the only packages that wire features together. `mcp` owns the protocol and the
  read-only rule; `cli` supplies the tools (one per command) and runs them in process.
- Feature packages may import each other (`goflow` calls `bridge`, `record`, `diff`, `gate`, `bench`,
  `enable` and `profile`), but never `cli` or `mcp`.

## Dataflow

```mermaid
flowchart LR
    orig[Original code] -->|driver runs it| rec[record]
    rec -->|cases.jsonl + recorded-from.json| diff
    port[Go port] -->|worker, JSON lines| diff
    diff -->|compare.Judge| verdict[Verdict with grouped differences]
    verdict --> gate
    gate -->|audit.jsonl| enable
    enable -->|one removable block + bindings shim| orig
    orig -->|calls through the shim| port2[Go worker]
    port2 --> bench
    bench --> report
```

`selftest` plants wrong ports into embedded copies of the fixtures and requires `gate` and `diff` to
refuse each one. `enable` writes the subprocess shim (`go/<unit>/bindings`) and the block; the shim
talks to the same worker that `diff` uses.

P0 and P1 build the data model of this flow (values, cases, comparison, manifest, secret scan) and
the infrastructure around it (process runner, atomic files, audit log, doctor).

## The Language interface

```go
type Language interface {
    ID() ID
    Discover(ctx context.Context, repo, unit string) (Discovery, error)
    Runner(ctx context.Context, m *manifest.Manifest) (Runner, error)
    Harness(ctx context.Context, m *manifest.Manifest) (HarnessPlan, error)
    Bridge(m *manifest.Manifest) BridgePlan
}
```

Plugins may also implement `lang.Profiler` (`profile`), `lang.Capturer` (`record --from-tests`) and
`lang.Benchmarker` (`bench`); the registry callers check with a type assertion and say "not supported
yet" when the plugin lacks one.

Plugins live in `internal/lang/<id>/` and are registered explicitly in `internal/lang/registry.go`.
There is no `init()` registration and no package-level mutable map.

## On-disk schemas

Every file carries a version. Readers reject unknown major versions with a typed error and a hint.
JSON Schema files in `schemas/` are checked against golden fixtures by `internal/schematest`.

| Schema | File | Defined in |
|---|---|---|
| `go-anything/case@1` (`"v":1` on each line) | `go/<unit>/cases.jsonl` | `internal/cases` |
| `go-anything/recorded-from@1` | `go/<unit>/recorded-from.json` | `internal/cases` |
| `go-anything/manifest@1` | `go/<unit>/go-anything.json` | `internal/manifest` |
| audit event (`"v":1` on each line) | `go/audit.jsonl` | `internal/audit` |
| `go-anything/analyze@1` | `analyze --json` output | `internal/analyze` |

## Conventions

- `context.Context` is the first parameter of every function that does IO or runs a subprocess.
- Every subprocess goes through `process.Run`: timeout, SIGTERM then SIGKILL, its own process group,
  stdin closed unless given.
- Every file write goes through `fsutil.WriteFileAtomic` or `fsutil.AppendFile`.
- Output is deterministic. Timestamps appear only in `audit.jsonl`.
- Logs use `log/slog` on stderr. Verdicts go to stdout.
