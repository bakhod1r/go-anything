# Install

You need Go 1.23 or newer.

```
go install github.com/bakhod1r/go-anything/cmd/go-anything@latest
go-anything doctor
go-anything setup --dry-run
go-anything setup
```

`doctor` lists the runtimes for the languages you want to port and a fix for each one that is
missing. Only gofmt is required. It also shows, per coding agent, whether the go-anything skill
and MCP entry are installed.

`setup` installs the skill and the MCP entry for Claude Code, Codex, Cursor, Gemini CLI and OpenCode
under your home directory (see reference.md for the files). Restrict it with `--agent codex,cursor`,
preview with `--dry-run`, undo with `--remove`. The MCP server it registers is read-only; to let an
agent bridge, record, gate and enable, change the entry to run `go-anything mcp --write`.

To build from a checkout: `make build`, then `./go-anything version`.

Plugin users: `.claude-plugin/` and `.mcp.json` in this repository describe the same skill and
server for Claude Code's plugin system; the `go-anything` binary must be on PATH.
