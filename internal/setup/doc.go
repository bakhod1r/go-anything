// Package setup installs the go-anything skill and MCP entry into the config of
// coding agents (Claude Code, Codex, Cursor, Gemini CLI, OpenCode). It writes
// only under the home directory it is given, never reads the real one, and
// marks every block it adds so it can take it out again. It must not import
// cli or mcp.
package setup
