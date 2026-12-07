#!/bin/sh
# Configure, build and run the fixture's own tests. The build directory is reused.
set -e
cmake -S . -B build -DCMAKE_BUILD_TYPE=Release >/dev/null
cmake --build build >/dev/null
./build/text_test
