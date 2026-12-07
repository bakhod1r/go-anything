#ifndef MATHX_H
#define MATHX_H

#include <stddef.h>
#include <stdint.h>

int32_t add_wrap(int32_t a, int32_t b);
double safe_sqrt(double x);
int divmod(int a, int b, int *rem);
int count_digits(const char *s);
long sum_array(const int *xs, size_t n);
void greet(const char *name);
const char *to_hex(uint32_t v);

#endif
