# Whole apps

`go-anything app` ports a whole command-line program or HTTP server a route at a time. It is
language-agnostic: the original is only ever a command line, so a Python script, a Node server or a
compiled binary all work. The unit commands (`record`, `diff`, `gate`) still decide whether a function
is safe to port; `app` decides which calls reach it.

## The loop

1. **Record the original.**
   - CLI: `go-anything app record <repo> --cli --cases cases.txt -- python3 cli.py`. Each line of
     `cases.txt` is a command line (or a JSON object with `args`, `stdin`, `env`). Every case runs in a
     fresh copy of the repo (or of `--fixture <dir>`), and the case records exit code, stdout, stderr,
     the files it created or changed (with sha256 and text) and the files it removed.
   - HTTP: `go-anything app record <repo> --http --start "node server.js" --requests reqs.jsonl`. The server
     gets `PORT`. Each line of `reqs.jsonl` is `{"method","path","headers","body"}`. JSON bodies are compared
     as values. `--fresh` starts a fresh copy and a fresh server per request.
   - Side effects: `--effects http,smtp` starts an HTTP sink and a minimal SMTP sink, and
     `--effect-env NAME=http-url|smtp-host` points the original at them. What the original sent is part of the
     case. `--db-dump "<cmd>"` stores that command's output after each case.
   - The recording runs twice and a case that differs between the runs is refused.
   - The recording is not sandboxed (a server needs its port).
2. **Port units** the usual way (`bridge`, `record`, port, `gate`).
3. **`app front-door`** builds `go/bin/app` from `go/app/`. With nothing wired it runs the original for
   every call and logs each pass-through to `go/app/fallbacks.jsonl`.
4. **`app wire <repo> --unit U --fn F ...`** adds one route that runs a gated unit function in Go. It refuses a
   unit whose last gate did not pass for the current port and recording.
   - CLI: `--argv "slug {}"`, with `{}`, `{int}`, `{float}` or `{bool}` for each argument and `--stdout "{result}\n"`.
   - HTTP: `--route "GET /slug/{}"`, `--body item,qty` for JSON body fields, `--json-key slug`, `--text`,
     `--content-type`, `--status`.
   - If the port returns an error, the call falls back to the original.
5. **`app replay`** runs the front-door over the recorded inputs and compares every case. It must be 100%; it
   also prints the fallback rate. A wired route that drops a side effect (a webhook, a file) fails replay.
6. **`app drift`** runs the original again and reports the cases that no longer match (the original changed).
7. **`app lift`** requires a 100% replay with no fallback and no open obligation. It builds the program with
   the `lifted` build tag (no code that can run the original), and replays with an empty `PATH` and
   `GO_ANYTHING_NO_ORIGINAL=1`.

## Obligations

`go-anything obligations <repo>` scans the original's source for what it offers: command-line flags and
commands (argparse, click, commander, yargs, picocli, System.CommandLine, clap, getopt), routes (express, flask,
fastapi, laravel, sinatra and rails, spring, asp.net, ktor, axum), environment variables and fail sites (exit
calls). The list is `go/obligations.json`.

- `--evidence` links each entry to the recorded cases that exercise it (`covered`).
- `--check` exits 1 while any entry is `open`.
- `obligations attest <repo> <id> --reason "..."` says it is covered some other way; `waive` says the port may
  drop it. Both need `--reason`, write an ADR under `go/decisions/`, and are audited. They are CLI only: the
  MCP server has no tool for them.

Detection is regular expressions, not a parser: it finds the common shapes and misses clever ones. The list
shows what it found; it is not proof that nothing is missing.

## Limits

Verified with a Python CLI and a Node server on macOS. Wiring covers plain-valued results (strings, numbers,
booleans, and lists and maps for JSON answers). A wired route answers from Go only: effects of the original
for that route are gone unless the port makes them itself. `--fresh` is a boolean. Linux is untested.
