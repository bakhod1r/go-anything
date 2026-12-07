#!/bin/sh
# Build the unit and the test, then run it. Usage: sh test/run.sh [probe]
set -e
sh build.sh
kotlinc -nowarn -cp out test/TextTest.kt -d out
kotlin -cp out TextTestKt
