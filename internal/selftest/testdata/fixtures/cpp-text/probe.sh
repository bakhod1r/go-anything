#!/bin/sh
# Builds and runs probe.cpp, which calls the unit once with an input a planted port gets wrong.
set -e
cmake -S . -B build -DCMAKE_BUILD_TYPE=Release >/dev/null
cmake --build build --target probe >/dev/null
./build/probe
