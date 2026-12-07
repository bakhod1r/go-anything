<p align="center">
  <img src="docs/assets/logo.svg" width="140" height="140" alt="The Go Anything logo">
</p>

# Go Anything

Port code to Go piece by piece. Each piece is checked against what the original actually did.

Status: early, and honest about it. The whole loop works for every language below except PHP, Kotlin and
C#, which are written but have never been run (no runtime or compiler for them was available): profile,
analyze, bridge, record, diff, gate, fuzz, enable, bench and report, the one-command flow (`go`), whole CLI and
HTTP-server ports (`app`), and agent setup with an MCP server.

## Languages

| Language | Tier | What it rests on |
|---|---|---|
| JavaScript | Verified | ms 2.1.3 and change-case 5.4.4 ported end to end, 2026-12-07 |
| Python | Verified | roman 5.1 ported end to end, its own tests pass in go mode, 2026-12-07 |
| Ruby | Verified | shellwords 0.3.0 ported end to end, 2026-12-07; `String#shellsplit` still runs the original (alias made before the shim loads) |
| TypeScript, Java, C, C++, Rust | Tested | this repo's fixtures and the e2e suite |
| PHP, Kotlin, C# | Written, never run | unit tests only; the e2e tests skip without the runtime |

Verified means the full loop passed on a real third-party unit, with the log in
[docs/verification](docs/verification/SUMMARY.md); it does not mean every program ports. One package per
language is a small sample, and everything ran on macOS arm64 only.

## Quick start

Ask your coding agent:

```
Install go-anything (go install github.com/bakhod1r/go-anything/cmd/go-anything@latest),
run `go-anything setup`, read llms.txt, then run `go-anything go -- <my slow command>` and
iterate until the gate passes. Stop before enabling and ask me.
```

Or by hand: `go-anything go -- node benchmark.mjs` stops with a `TASK.md`; write the port, run the same
command again. Recording runs your original code, so check it has no side effects you mind. Agents
should read [llms.txt](llms.txt).

## Install

```
go install github.com/bakhod1r/go-anything/cmd/go-anything@latest
go-anything doctor
```

## Commands

| Command | State |
|---|---|
| `version`, `help` | built |
| `doctor` | built: checks runtimes and tools, with a fix for each gap |
| `log <repo>` | built: prints events from `go/audit.jsonl` |
| `analyze`, `bridge`, `refresh`, `build`, `map` | built |
| `record`, `diff`, `gate`, `selftest`, `rules` | built |
| `enable`, `disable`, `bench`, `report` | built |
| `profile`, `go` | built for js, py, rb (the other languages have no profiler yet) |
| `fuzz` | built: fresh inputs through both sides |
| `record --from-tests -- <cmd>` | built for js, py, rb: record the calls a test run makes |
| `setup`, `mcp` | built: skill and MCP entry for Claude Code, Codex, Cursor, Gemini CLI, OpenCode; MCP server over stdio (read-only unless `--write`) |
| `app record`, `front-door`, `wire`, `replay`, `drift`, `lift` | built: port a whole CLI or HTTP server a route at a time ([docs/whole-apps.md](docs/whole-apps.md)) |
| `obligations`, `obligations attest`, `obligations waive` | built: what the original offers and what still blocks a lift; attest and waive are for the user, not the MCP server |

Exit codes: 0 ok, 1 verdict failed, 2 usage error or not built yet, 3 environment missing.

## Notes

- No telemetry. The tool makes no network calls of its own.
- Not affiliated with the Go project or Google.
- Related projects: [rust-anything](https://github.com/erkamyaman/rust-anything) and
  [angular-anything](https://github.com/erkamyaman/angular-anything) apply the same record-then-compare
  idea to one language each. This tool is written from scratch for many languages and shares no code with them.

## License

MIT. Code you port with it is yours.
