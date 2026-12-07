#!/bin/sh
# Calls the unit once with an input a planted port gets wrong, through a fresh build.
set -e
cat > probe.c <<'C'
#include <stdio.h>
#include "mathx.h"
int main(void) { printf("%d\n", add_wrap(2147483647, 1)); return 0; }
C
make -s -B probe >/dev/null
./probe
