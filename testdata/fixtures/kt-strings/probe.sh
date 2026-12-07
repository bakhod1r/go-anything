#!/bin/sh
set -e
sh build.sh
printf 'fun main() { println(truncate("Hello", 0)) }\n' > out/Probe.kt
kotlinc -nowarn -cp out out/Probe.kt -d out
kotlin -cp out ProbeKt
