# Whole-app ports

Use this when the user wants to port a whole CLI or HTTP server, not one function. The front-door runs
the original for anything not wired yet, so the program works at every step.

1. Make a cases file (CLI: one command line per line; HTTP: one JSON request per line). Cover every flag,
   command, route and error exit the program has. Add `--effects http,smtp --effect-env NAME=http-url` when the
   program calls out.
2. `go-anything app record <repo> --cli --cases cases.txt -- <cmd>` or `--http --start "<cmd>" --requests reqs.jsonl`.
   A case that differs between two runs is refused: remove what varies (time, random ids).
3. Port the helper functions as units (the unit workflow), and `gate` each one.
4. `go-anything app front-door <repo>`, then `app replay <repo>`: it must be 100%, with 100% fallback.
5. `app wire <repo> --unit U --fn F --argv "name {}"` (or `--route "GET /p/{}"`), then `app replay` again. The
   fallback rate must fall while the replay stays 100%. A mismatch in effects means the wired route dropped a
   side effect: put it in the port or leave the route unwired.
6. `app drift <repo>` after the original changes.
7. `go-anything obligations <repo> --check` lists what the original offers that no case covers. Add cases, or
   ask the user to `attest` or `waive` with a reason. **Never run attest or waive yourself**: they are the
   user's decision, and the MCP server does not offer them.
8. `app lift <repo>` only when replay is 100% with 0 fallbacks and `--check` is clean.

Do not edit `go/app/*.go` (generated), `wire.json` by hand, or the recorded cases.
