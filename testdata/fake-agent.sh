#!/bin/sh
# A stand-in for a coding agent, used by the e2e tests of `go-anything go --agent`.
# It writes a known port into the unit directory the flow names.
#
#   FAKE_AGENT_PORT   the port to write (required)
#   FAKE_AGENT_TEST   a Go test file to write next to it
#   FAKE_AGENT_FIRST  a worse port to write in round 1, so round 2 has work to do
set -eu

unit="${GO_ANYTHING_UNIT_DIR:?the flow sets GO_ANYTHING_UNIT_DIR}"
good="${FAKE_AGENT_PORT:?set FAKE_AGENT_PORT to the port file to write}"

if [ -n "${FAKE_AGENT_FIRST:-}" ] && [ "${GO_ANYTHING_ROUND:-1}" = "1" ]; then
  cp "$FAKE_AGENT_FIRST" "$unit/port.go"
else
  cp "$good" "$unit/port.go"
fi

if [ -n "${FAKE_AGENT_TEST:-}" ]; then
  cp "$FAKE_AGENT_TEST" "$unit/port_test.go"
fi
