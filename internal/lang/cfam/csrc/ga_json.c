/* go-anything: a small JSON reader and writer for the compiled harness. No dependencies. */
#include "ga_json.h"

#include <errno.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
    const char *s;
    size_t i;
    char *err;
    size_t errn;
    int failed;
} Parser;

static void fail(Parser *p, const char *msg) {
    if (!p->failed) {
        snprintf(p->err, p->errn, "%s at byte %zu", msg, p->i);
    }
    p->failed = 1;
}

static void skip(Parser *p) {
    while (p->s[p->i] == ' ' || p->s[p->i] == '\n' || p->s[p->i] == '\r' || p->s[p->i] == '\t') {
        p->i++;
    }
}

static void put_utf8(char **out, size_t *n, unsigned cp) {
    char *o = *out;
    if (cp < 0x80) {
        o[(*n)++] = (char)cp;
    } else if (cp < 0x800) {
        o[(*n)++] = (char)(0xC0 | (cp >> 6));
        o[(*n)++] = (char)(0x80 | (cp & 0x3F));
    } else if (cp < 0x10000) {
        o[(*n)++] = (char)(0xE0 | (cp >> 12));
        o[(*n)++] = (char)(0x80 | ((cp >> 6) & 0x3F));
        o[(*n)++] = (char)(0x80 | (cp & 0x3F));
    } else {
        o[(*n)++] = (char)(0xF0 | (cp >> 18));
        o[(*n)++] = (char)(0x80 | ((cp >> 12) & 0x3F));
        o[(*n)++] = (char)(0x80 | ((cp >> 6) & 0x3F));
        o[(*n)++] = (char)(0x80 | (cp & 0x3F));
    }
}

static unsigned hex4(Parser *p) {
    unsigned v = 0;
    for (int k = 0; k < 4; k++) {
        char c = p->s[p->i++];
        v <<= 4;
        if (c >= '0' && c <= '9') v |= (unsigned)(c - '0');
        else if (c >= 'a' && c <= 'f') v |= (unsigned)(c - 'a' + 10);
        else if (c >= 'A' && c <= 'F') v |= (unsigned)(c - 'A' + 10);
        else fail(p, "bad \\u escape");
    }
    return v;
}

static char *parse_string(Parser *p, size_t *len) {
    p->i++; /* the opening quote */
    size_t cap = strlen(p->s + p->i) + 1, n = 0;
    char *out = (char *)malloc(cap + 4);
    while (!p->failed) {
        char c = p->s[p->i++];
        if (c == '\0') {
            fail(p, "unterminated string");
            break;
        }
        if (c == '"') {
            break;
        }
        if (c != '\\') {
            out[n++] = c;
            continue;
        }
        c = p->s[p->i++];
        switch (c) {
        case 'n': out[n++] = '\n'; break;
        case 't': out[n++] = '\t'; break;
        case 'r': out[n++] = '\r'; break;
        case 'b': out[n++] = '\b'; break;
        case 'f': out[n++] = '\f'; break;
        case 'u': {
            unsigned cp = hex4(p);
            if (cp >= 0xD800 && cp < 0xDC00 && p->s[p->i] == '\\' && p->s[p->i + 1] == 'u') {
                p->i += 2;
                unsigned lo = hex4(p);
                cp = 0x10000 + ((cp - 0xD800) << 10) + (lo - 0xDC00);
            }
            put_utf8(&out, &n, cp);
            break;
        }
        default: out[n++] = c;
        }
    }
    out[n] = '\0';
    if (len) *len = n;
    return out;
}

static void parse_value(Parser *p, GaVal *v);

static void parse_number(Parser *p, GaVal *v) {
    size_t start = p->i;
    int fp = 0;
    while (strchr("+-0123456789.eE", p->s[p->i]) && p->s[p->i] != '\0') {
        if (strchr(".eE", p->s[p->i])) fp = 1;
        p->i++;
    }
    if (p->i == start) {
        fail(p, "unexpected character");
        return;
    }
    char tmp[64];
    size_t len = p->i - start;
    if (len >= sizeof tmp) {
        v->kind = GA_INT;
        v->big = 1;
        return;
    }
    memcpy(tmp, p->s + start, len);
    tmp[len] = '\0';
    if (fp) {
        v->kind = GA_FLOAT;
        v->f = strtod(tmp, NULL);
        return;
    }
    v->kind = GA_INT;
    errno = 0;
    v->i = strtoll(tmp, NULL, 10);
    if (errno == ERANGE) {
        errno = 0;
        if (tmp[0] != '-') {
            v->u = strtoull(tmp, NULL, 10);
            if (errno != ERANGE) {
                v->isu = 1;
                return;
            }
        }
        v->big = 1;
    }
}

static void parse_value(Parser *p, GaVal *v) {
    memset(v, 0, sizeof *v);
    skip(p);
    char c = p->s[p->i];
    if (c == '{') {
        p->i++;
        v->kind = GA_OBJ;
        size_t cap = 4;
        v->items = (GaVal *)calloc(cap, sizeof(GaVal));
        v->keys = (char **)calloc(cap, sizeof(char *));
        skip(p);
        if (p->s[p->i] == '}') {
            p->i++;
            return;
        }
        while (!p->failed) {
            skip(p);
            if (p->s[p->i] != '"') {
                fail(p, "expected a key");
                return;
            }
            char *k = parse_string(p, NULL);
            skip(p);
            if (p->s[p->i++] != ':') {
                free(k);
                fail(p, "expected a colon");
                return;
            }
            if (v->n == cap) {
                cap *= 2;
                v->items = (GaVal *)realloc(v->items, cap * sizeof(GaVal));
                v->keys = (char **)realloc(v->keys, cap * sizeof(char *));
            }
            v->keys[v->n] = k;
            parse_value(p, &v->items[v->n]);
            v->n++;
            skip(p);
            if (p->s[p->i] == ',') {
                p->i++;
                continue;
            }
            if (p->s[p->i++] != '}') fail(p, "expected a closing brace");
            return;
        }
    } else if (c == '[') {
        p->i++;
        v->kind = GA_LIST;
        size_t cap = 4;
        v->items = (GaVal *)calloc(cap, sizeof(GaVal));
        skip(p);
        if (p->s[p->i] == ']') {
            p->i++;
            return;
        }
        while (!p->failed) {
            if (v->n == cap) {
                cap *= 2;
                v->items = (GaVal *)realloc(v->items, cap * sizeof(GaVal));
            }
            parse_value(p, &v->items[v->n]);
            v->n++;
            skip(p);
            if (p->s[p->i] == ',') {
                p->i++;
                continue;
            }
            if (p->s[p->i++] != ']') fail(p, "expected a closing bracket");
            return;
        }
    } else if (c == '"') {
        v->kind = GA_STR;
        v->s = parse_string(p, &v->slen);
    } else if (strncmp(p->s + p->i, "true", 4) == 0) {
        p->i += 4;
        v->kind = GA_BOOL;
        v->boolean = 1;
    } else if (strncmp(p->s + p->i, "false", 5) == 0) {
        p->i += 5;
        v->kind = GA_BOOL;
    } else if (strncmp(p->s + p->i, "null", 4) == 0) {
        p->i += 4;
        v->kind = GA_NULL;
    } else {
        parse_number(p, v);
    }
}

const GaVal *ga_get(const GaVal *obj, const char *key) {
    for (size_t i = 0; obj->kind == GA_OBJ && i < obj->n; i++) {
        if (strcmp(obj->keys[i], key) == 0) return &obj->items[i];
    }
    return NULL;
}

/* decode_tagged replaces {"$t":...} objects by the plain value they stand for. */
static void decode_tagged(GaVal *v) {
    if (v->kind == GA_LIST || (v->kind == GA_OBJ && (v->n == 0 || strcmp(v->keys[0], "$t") != 0))) {
        for (size_t i = 0; i < v->n; i++) decode_tagged(&v->items[i]);
        return;
    }
    if (v->kind != GA_OBJ) return;
    const GaVal *t = &v->items[0];
    const char *tag = t->kind == GA_STR ? t->s : "";
    GaVal out;
    memset(&out, 0, sizeof out);
    if (strcmp(tag, "nan") == 0) {
        out.kind = GA_FLOAT;
        out.f = NAN;
    } else if (strcmp(tag, "inf") == 0) {
        out.kind = GA_FLOAT;
        out.f = INFINITY;
    } else if (strcmp(tag, "-inf") == 0) {
        out.kind = GA_FLOAT;
        out.f = -INFINITY;
    } else if (strcmp(tag, "-0") == 0) {
        out.kind = GA_FLOAT;
        out.f = -0.0;
    } else if (strcmp(tag, "int") == 0 || strcmp(tag, "bigint") == 0) {
        const GaVal *dec = ga_get(v, "v");
        out.kind = GA_INT;
        if (dec && dec->kind == GA_STR) {
            errno = 0;
            out.i = strtoll(dec->s, NULL, 10);
            if (errno == ERANGE) {
                errno = 0;
                if (dec->s[0] != '-') {
                    out.u = strtoull(dec->s, NULL, 10);
                    if (errno != ERANGE) out.isu = 1; else out.big = 1;
                } else {
                    out.big = 1;
                }
            }
        }
    } else {
        out.kind = GA_OTHER; /* bytes, dates, sets and the like: a C function cannot take them */
    }
    ga_free(v);
    *v = out;
}

GaVal *ga_parse(const char *text, char *err, size_t errn) {
    Parser p = {text, 0, err, errn, 0};
    GaVal *v = (GaVal *)calloc(1, sizeof(GaVal));
    parse_value(&p, v);
    skip(&p);
    if (!p.failed && text[p.i] != '\0') fail(&p, "trailing characters");
    if (p.failed) {
        ga_free(v);
        free(v);
        return NULL;
    }
    decode_tagged(v);
    return v;
}

void ga_free(GaVal *v) {
    free(v->s);
    for (size_t i = 0; i < v->n; i++) {
        ga_free(&v->items[i]);
        if (v->keys) free(v->keys[i]);
    }
    free(v->items);
    free(v->keys);
    memset(v, 0, sizeof *v);
}

int ga_arg_int(const GaVal *a, long long min, long long max, long long *out, char *err) {
    if (a->kind != GA_INT || a->big || a->isu) {
        snprintf(err, 200, a->kind == GA_INT ? "integer out of range" : "expected an integer");
        return 1;
    }
    if (a->i < min || a->i > max) {
        snprintf(err, 200, "argument %lld is out of range for its C type", a->i);
        return 1;
    }
    *out = a->i;
    return 0;
}

int ga_arg_uint(const GaVal *a, unsigned long long max, unsigned long long *out, char *err) {
    if (a->kind != GA_INT || a->big || (!a->isu && a->i < 0)) {
        snprintf(err, 200, a->kind == GA_INT ? "integer out of range" : "expected an integer");
        return 1;
    }
    unsigned long long v = a->isu ? a->u : (unsigned long long)a->i;
    if (v > max) {
        snprintf(err, 200, "argument %llu is out of range for its C type", v);
        return 1;
    }
    *out = v;
    return 0;
}

int ga_arg_double(const GaVal *a, double *out, char *err) {
    if (a->kind == GA_FLOAT) {
        *out = a->f;
        return 0;
    }
    if (a->kind == GA_INT && !a->big) {
        *out = a->isu ? (double)a->u : (double)a->i;
        return 0;
    }
    snprintf(err, 200, "expected a number");
    return 1;
}

int ga_arg_bool(const GaVal *a, int *out, char *err) {
    if (a->kind != GA_BOOL) {
        snprintf(err, 200, "expected a boolean");
        return 1;
    }
    *out = a->boolean;
    return 0;
}

int ga_arg_strn(const GaVal *a, const char **out, size_t *n, char *err) {
    if (a->kind != GA_STR) {
        snprintf(err, 200, "expected a string");
        return 1;
    }
    *out = a->s;
    *n = a->slen;
    return 0;
}

int ga_arg_str(const GaVal *a, const char **out, char *err) {
    size_t n;
    if (ga_arg_strn(a, out, &n, err)) return 1;
    if (strlen(*out) != n) {
        snprintf(err, 200, "string contains a NUL byte, which a C string cannot hold");
        return 1;
    }
    return 0;
}

static void grow(GaBuf *b, size_t extra) {
    if (b->n + extra + 1 > b->cap) {
        b->cap = (b->n + extra + 1) * 2;
        b->p = (char *)realloc(b->p, b->cap);
    }
}

void ga_buf_reset(GaBuf *b) {
    b->n = 0;
    if (b->p) b->p[0] = '\0';
}

void ga_buf_free(GaBuf *b) {
    free(b->p);
    memset(b, 0, sizeof *b);
}

void ga_buf_putn(GaBuf *b, const char *s, size_t n) {
    grow(b, n);
    memcpy(b->p + b->n, s, n);
    b->n += n;
    b->p[b->n] = '\0';
}

void ga_buf_puts(GaBuf *b, const char *s) { ga_buf_putn(b, s, strlen(s)); }
void ga_buf_putc(GaBuf *b, char c) { ga_buf_putn(b, &c, 1); }

void ga_enc_int(GaBuf *b, long long v) {
    char t[32];
    snprintf(t, sizeof t, "%lld", v);
    ga_buf_puts(b, t);
}

void ga_enc_uint(GaBuf *b, unsigned long long v) {
    char t[64];
    if (v > (unsigned long long)INT64_MAX) {
        snprintf(t, sizeof t, "{\"$t\":\"int\",\"v\":\"%llu\"}", v);
    } else {
        snprintf(t, sizeof t, "%llu", v);
    }
    ga_buf_puts(b, t);
}

void ga_enc_bool(GaBuf *b, int v) { ga_buf_puts(b, v ? "true" : "false"); }

void ga_enc_double(GaBuf *b, double v) {
    if (isnan(v)) {
        ga_buf_puts(b, "{\"$t\":\"nan\"}");
        return;
    }
    if (isinf(v)) {
        ga_buf_puts(b, v > 0 ? "{\"$t\":\"inf\"}" : "{\"$t\":\"-inf\"}");
        return;
    }
    if (v == 0.0 && signbit(v)) {
        ga_buf_puts(b, "{\"$t\":\"-0\"}");
        return;
    }
    char t[40];
    for (int prec = 1; prec <= 17; prec++) { /* the shortest text that reads back as the same double */
        snprintf(t, sizeof t, "%.*g", prec, v);
        if (strtod(t, NULL) == v) break;
    }
    if (!strchr(t, '.') && !strchr(t, 'e') && !strchr(t, 'E')) strcat(t, ".0");
    ga_buf_puts(b, t);
}

static int valid_utf8(const unsigned char *s, size_t n) {
    for (size_t i = 0; i < n;) {
        unsigned char c = s[i];
        size_t len = c < 0x80 ? 1 : (c >> 5) == 6 ? 2 : (c >> 4) == 14 ? 3 : (c >> 3) == 30 ? 4 : 0;
        if (len == 0 || i + len > n) return 0;
        for (size_t k = 1; k < len; k++) {
            if ((s[i + k] & 0xC0) != 0x80) return 0;
        }
        if (len == 2 && c < 0xC2) return 0;
        i += len;
    }
    return 1;
}

int ga_enc_str(GaBuf *b, const char *s, size_t n) {
    if (!valid_utf8((const unsigned char *)s, n)) return 1;
    ga_buf_putc(b, '"');
    for (size_t i = 0; i < n; i++) {
        unsigned char c = (unsigned char)s[i];
        switch (c) {
        case '"': ga_buf_puts(b, "\\\""); break;
        case '\\': ga_buf_puts(b, "\\\\"); break;
        case '\n': ga_buf_puts(b, "\\n"); break;
        case '\r': ga_buf_puts(b, "\\r"); break;
        case '\t': ga_buf_puts(b, "\\t"); break;
        case '\b': ga_buf_puts(b, "\\b"); break;
        case '\f': ga_buf_puts(b, "\\f"); break;
        default:
            if (c < 0x20) {
                char t[8];
                snprintf(t, sizeof t, "\\u%04x", c);
                ga_buf_puts(b, t);
            } else {
                ga_buf_putc(b, (char)c);
            }
        }
    }
    ga_buf_putc(b, '"');
    return 0;
}
