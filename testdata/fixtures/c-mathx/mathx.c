/* A small math kit used as a go-anything fixture. */
#include "mathx.h"

#include <ctype.h>
#include <errno.h>
#include <math.h>
#include <stdio.h>

/* Sum of two 32-bit ints, wrapping around (done unsigned so the wrap is defined). */
int32_t add_wrap(int32_t a, int32_t b) {
    return (int32_t)((uint32_t)a + (uint32_t)b);
}

/* Square root. A negative input sets errno to EDOM and returns 0. */
double safe_sqrt(double x) {
    if (x < 0) {
        errno = EDOM;
        return 0.0;
    }
    return sqrt(x);
}

/* Quotient, with the remainder through an out-parameter. Dividing by zero sets errno to EINVAL. */
int divmod(int a, int b, int *rem) {
    if (b == 0) {
        errno = EINVAL;
        return 0;
    }
    if (b == -1) { /* INT_MIN / -1 would trap */
        *rem = 0;
        return (int)(0u - (unsigned)a);
    }
    *rem = a % b;
    return a / b;
}

/* Number of ASCII digits in s. */
int count_digits(const char *s) {
    int n = 0;
    for (; *s; s++) {
        if (isdigit((unsigned char)*s)) {
            n++;
        }
    }
    return n;
}

/* Sum of an array. */
long sum_array(const int *xs, size_t n) {
    long total = 0;
    for (size_t i = 0; i < n; i++) {
        total += xs[i];
    }
    return total;
}

/* Prints a greeting. */
void greet(const char *name) {
    printf("hello, %s!\n", name);
}

/* "0x" and the lowercase hex digits of v, in a static buffer that the next call overwrites. */
const char *to_hex(uint32_t v) {
    static char buf[16];
    snprintf(buf, sizeof buf, "0x%x", (unsigned)v);
    return buf;
}
