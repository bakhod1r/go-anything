#!/bin/sh
# Compile the unit (and the shim, when the unit is enabled) into out/. Needs kotlinc and javac.
set -e
mkdir -p out
sp=""
for b in go/*/bindings; do
  [ -d "$b" ] && sp="$sp $(find "$b" -name '*.java')"
done
if [ -n "$sp" ]; then
  javac -nowarn -d out $sp
fi
kotlinc -nowarn -cp out src/Text.kt -d out
