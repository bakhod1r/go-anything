# FAQ

**Does the tool phone home?** No. See privacy.md.

**Which languages work?** JavaScript, TypeScript, Python and Ruby. PHP is written and unit tested but has never been run against a PHP runtime. The table in languages.md says what
is planned. Running `go-anything help` shows every command; a command for a later phase says so
and exits 2.

**Does it write the port for me?** No. An agent (or you) writes `port.go`. go-anything records
the original, checks the port against the recording, and refuses to call it done too early.
`go-anything go --agent "<command>"` runs your agent command and re-checks after each round.

**Why is my port "slower"?** A bridged call crosses a process boundary, which costs tens of
microseconds. A function that takes less than that gains nothing. `profile` says which functions
are worth porting alone and which only with their callers; porting a coarser unit fixes it.

**Why were some inputs dropped?** A call whose two runs differ (time, randomness, a fresh object
id) cannot be recorded. The verdict counts them. `record --pin-clock` pins the clock and, for
Node.js, the random numbers.

**Can an agent loosen a check?** Only the user can. The loosening flags are on the command line
and the MCP server refuses to pass them. Every loosening shows on the first line of the verdict.

**Does `setup` keep the key order of my JSON config?** No. It keeps every key and value (numbers are
copied as written), but writes the keys of each object in sorted order, so a hand-ordered file is
reordered on the first write. New config files are created with mode 0600 and an existing file keeps its mode.

**What does `enable` change?** One marked block at the end of the original file, plus a shim under
`go/<unit>/bindings/`. `disable` restores the file byte for byte.

**Does `setup` touch my config?** It adds a skill directory and an MCP entry per agent, between
markers, and `setup --remove` takes them out. `setup --dry-run` shows the changes first.

**Is the MCP server safe to give an agent?** It is read-only unless started with `--write`. In
read-only mode an agent can list, analyze and read the log. With `--write` it can bridge, record
(which runs your original), diff, gate, enable and so on, but never loosen a verdict.
