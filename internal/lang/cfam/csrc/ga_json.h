/* go-anything: a small JSON reader and writer for the compiled harness. No dependencies. */
#ifndef GA_JSON_H
#define GA_JSON_H

#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef enum { GA_NULL, GA_BOOL, GA_INT, GA_FLOAT, GA_STR, GA_LIST, GA_OBJ, GA_OTHER } GaKind;

typedef struct GaVal {
    GaKind kind;
    int boolean;
    long long i;          /* GA_INT */
    unsigned long long u; /* GA_INT: the value when it does not fit long long but fits unsigned (isu) */
    int isu;
    int big;              /* GA_INT: does not fit 64 bits */
    double f;             /* GA_FLOAT */
    char *s;              /* GA_STR, NUL terminated */
    size_t slen;
    struct GaVal *items;  /* GA_LIST, and the values of GA_OBJ */
    char **keys;          /* GA_OBJ */
    size_t n;
} GaVal;

/* ga_parse reads one JSON value, then decodes the tagged values of the protocol
   ({"$t":"int"|"nan"|"inf"|"-inf"|"-0"}). It returns NULL and fills err on bad input. */
GaVal *ga_parse(const char *text, char *err, size_t errn);
void ga_free(GaVal *v);
const GaVal *ga_get(const GaVal *obj, const char *key);

/* Argument conversion. Each returns 0, or 1 with a reason in err. */
int ga_arg_int(const GaVal *a, long long min, long long max, long long *out, char *err);
int ga_arg_uint(const GaVal *a, unsigned long long max, unsigned long long *out, char *err);
int ga_arg_double(const GaVal *a, double *out, char *err);
int ga_arg_bool(const GaVal *a, int *out, char *err);
int ga_arg_str(const GaVal *a, const char **out, char *err);  /* refuses embedded NUL */
int ga_arg_strn(const GaVal *a, const char **out, size_t *n, char *err);

typedef struct {
    char *p;
    size_t n, cap;
} GaBuf;

void ga_buf_reset(GaBuf *b);
void ga_buf_free(GaBuf *b);
void ga_buf_puts(GaBuf *b, const char *s);
void ga_buf_putn(GaBuf *b, const char *s, size_t n);
void ga_buf_putc(GaBuf *b, char c);
void ga_enc_int(GaBuf *b, long long v);
void ga_enc_uint(GaBuf *b, unsigned long long v);
void ga_enc_double(GaBuf *b, double v);
void ga_enc_bool(GaBuf *b, int v);
/* ga_enc_str appends a JSON string; it returns 1 and appends nothing when s is not valid UTF-8. */
int ga_enc_str(GaBuf *b, const char *s, size_t n);

#ifdef __cplusplus
}
#endif

#endif
