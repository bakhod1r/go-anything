# Pitfalls

Things that quietly make a port look finished when it is not.

- **A missing check file fails.** No `recorded-from.json`, no gate pass. Absence is never "nothing to check".
- **Children never write to the MCP stdout.** The MCP server speaks JSON-RPC on stdout, so every
  subprocess gets its own pipes.
- **Stdin is closed and every run has a timeout.** A child that waits for input, or loops, must not
  hang the tool.
- **Use absolute paths.** Drivers run from a scratch directory, so relative paths break.
- **Secrets leak through recordings.** A recorded argument or stdout line can hold a token from your
  environment. Recording refuses; fix the input, do not loosen the check.
- **Stale fixtures hide writes.** A fixture that already contains the output file makes a program
  that forgot to write it look correct. Generated files are prefilled with a marker.
- **Run twice.** A case whose two runs differ is nondeterministic and is dropped and counted.
- **Break the port once.** A gate that has never failed has not been shown to work. `selftest` plants wrong ports.
- **A forced enable is not a passing gate.** `enable --force` skips the gate on the user's word and
  the audit log says `FORCED`. Do not use it to get past a failing check.
- **Shadow logs hold real arguments.** A mismatch line in `.go-anything/shadow.jsonl` carries the
  call's arguments. The directory is git-ignored; do not share the file without reading it.
- **PHP edits the original outside the block.** `enable` renames each exported function to
  `__ga_orig_<name>`; `disable` undoes it. Do not hand-edit those names while a unit is enabled.
- **Pinned randomness only matches for Node.js.** `--pin-clock` pins the clock for every language
  and the random numbers of a Node.js original; a Go port draws the same numbers from `garuntime.NewRand`.
- **Integers and floats are different values.** 3 and 3.0 do not match, because the original may
  have returned either.
- **Regular expressions differ.** Go's RE2 has no lookaround or backreferences, and `\w` is ASCII.
- **A workload is code that runs.** `profile` and `go` run the command you give them, and `record
  --from-tests` runs your tests, all with the original's side effects.
- **A cheap function is a bad first port.** A bridged call costs tens of microseconds. `profile`
  says "port with callers" below about 50 microseconds per call.
- **An agent command is not sandboxed.** `go --agent` runs what you give it in the repo with your
  environment. Review the command like any script.
- **The MCP server is read-only by default.** `go-anything mcp --write` lets an agent run commands;
  the loosening flags stay refused either way.
- **Fuzz inputs are random but seeded.** The same `--seed` repeats a run; change it to look elsewhere.
- **`setup` writes to your home directory.** Preview with `--dry-run`; a config file with comments
  is refused rather than rewritten.
