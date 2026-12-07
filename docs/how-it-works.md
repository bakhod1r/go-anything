# How it works

Run the original on many inputs and record what it did: the return value or error type, what it
printed, and the arguments after the call. Replay that recording against the Go port and compare
channel by channel. A port is done when the gate passes.

```
original --driver--> record --> cases.jsonl + recorded-from.json
                                   |
          port.go --worker--> diff (compare, group) --> gate --> enable --> bench --> report
```

- **Recording.** A language driver (Node.js or Python, embedded in the binary) loads the unit and
  calls each export with generated inputs (pairwise over type hints), your given inputs, and the
  calls the original's own tests make. Every input runs in two fresh processes; a case whose two
  runs differ is dropped and counted. Values travel as tagged JSON, so 3 and 3.0, NaN, bytes and
  sets survive. `recorded-from.json` ties the recording to a fingerprint of the original, so a
  changed original makes it stale.
- **Diff.** A worker (a small Go program generated around your port) answers the same protocol
  as the driver. Each case is replayed and compared; mismatches are grouped by cause.
- **Gate.** Sixteen checks decide done: an intact recording, a port that builds, is formatted,
  vets and has real tests, no stubs, no copied answers, errors for the original's errors, and every
  case matching. `selftest` plants a wrong port per check and proves each is refused.
- **Enable.** One block in the original rebinds each export to a shim that talks to the worker.
  Modes `go`, `shadow` (run both, log mismatches) and `original`. `disable` is byte-exact.
- **Fuzz.** Fresh seeded inputs go to the original and the port; mismatches can be saved as cases.
- **Agents.** `go` runs the whole flow and hands the port to an agent through TASK.md; `setup`
  installs the skill and the MCP server so agents can drive every command.

Each unit lives in `go/<name>` next to the original, where the name is the unit path without its
extension, lower-cased, with runs of non-alphanumeric characters turned into `_` (`src/slug.js` is
`go/src_slug`). A leading digit gets a `u` prefix.

See ARCHITECTURE.md for the packages and reference.md for the formats.
