#!/bin/sh
# Compile the unit and a test class, then run it. Usage: sh test/run.sh [MainClass]
# Every go/*/bindings directory joins the source path, so an enabled unit finds its shim.
set -e
main="${1:-TextTest}"
out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT
sp="src"
for b in go/*/bindings; do
  [ -d "$b" ] && sp="$sp:$b"
done
javac -nowarn -d "$out" -sourcepath "$sp" "test/$main.java"
java -cp "$out" "$main"
