/* The fixture's own tests: a plain program, so it needs no framework. */
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "mathx.h"

static void check(int ok, const char *what) {
    if (!ok) {
        fprintf(stderr, "FAIL: %s\n", what);
        exit(1);
    }
}

int main(void) {
    int rem = 0;
    int xs[] = {1, 2, 3};
    check(add_wrap(2147483647, 1) == -2147483647 - 1, "add_wrap wraps");
    check(safe_sqrt(9.0) == 3.0, "safe_sqrt");
    errno = 0;
    safe_sqrt(-1.0);
    check(errno == EDOM, "safe_sqrt sets errno");
    check(divmod(17, 5, &rem) == 3 && rem == 2, "divmod");
    check(count_digits("a1b22") == 3, "count_digits");
    check(sum_array(xs, 3) == 6, "sum_array");
    check(to_hex(255)[2] == 'f', "to_hex");
    greet("world");
    printf("ok\n");
    return 0;
}
