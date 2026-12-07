/* go-anything harness main: included by the generated harness after ga_table is defined. */
#include <fcntl.h>
#include <setjmp.h>
#include <signal.h>
#include <time.h>
#include <unistd.h>

static FILE *ga_out;
static FILE *ga_tmp;
static int ga_saved = -1;
static sigjmp_buf ga_jb;
static volatile sig_atomic_t ga_in_call;

static void ga_on_signal(int sig) {
    if (ga_in_call) siglongjmp(ga_jb, sig);
    _exit(128 + sig);
}

static void ga_install(void) {
    static char stack[1 << 16];
    stack_t ss;
    memset(&ss, 0, sizeof ss);
    ss.ss_sp = stack;
    ss.ss_size = sizeof stack;
    sigaltstack(&ss, NULL);
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_handler = ga_on_signal;
    sa.sa_flags = SA_ONSTACK | SA_NODEFER;
    sigemptyset(&sa.sa_mask);
    int sigs[] = {SIGSEGV, SIGBUS, SIGFPE, SIGABRT, SIGILL};
    for (size_t i = 0; i < sizeof sigs / sizeof sigs[0]; i++) sigaction(sigs[i], &sa, NULL);
}

static void cap_begin(void) {
    fflush(stdout);
    ga_saved = dup(1);
    if (!ga_tmp) ga_tmp = tmpfile();
    int fd = fileno(ga_tmp);
    if (ftruncate(fd, 0) != 0) { /* the next write still lands at the offset below */ }
    lseek(fd, 0, SEEK_SET);
    dup2(fd, 1);
}

/* cap_end restores stdout and returns what the call printed; the caller frees it. */
static char *cap_end(size_t *n) {
    fflush(stdout);
    dup2(ga_saved, 1);
    close(ga_saved);
    int fd = fileno(ga_tmp);
    off_t size = lseek(fd, 0, SEEK_CUR);
    lseek(fd, 0, SEEK_SET);
    char *buf = (char *)malloc((size_t)size + 1);
    size_t got = 0;
    while (got < (size_t)size) {
        ssize_t r = read(fd, buf + got, (size_t)size - got);
        if (r <= 0) break;
        got += (size_t)r;
    }
    buf[got] = '\0';
    *n = got;
    return buf;
}

typedef struct {
    int status; /* 0 recorded, 1 dropped */
    GaBuf res, after;
    char *out;
    size_t outn;
    char err[256];
} GaCall;

static const GaEntry *ga_find(const char *name) {
    for (size_t i = 0; i < ga_table_n; i++) {
        if (strcmp(ga_table[i].name, name) == 0) return &ga_table[i];
    }
    return NULL;
}

static void ga_call(const char *fn, const GaVal *args, size_t nargs, GaCall *c) {
    ga_buf_reset(&c->res);
    ga_buf_reset(&c->after);
    c->err[0] = '\0';
    c->out = NULL;
    c->outn = 0;
    const GaEntry *e = ga_find(fn);
    if (!e) {
        snprintf(c->err, sizeof c->err, "%s is not an exported function", fn);
        c->status = 1;
        return;
    }
    cap_begin();
    int sig = sigsetjmp(ga_jb, 1);
    if (sig == 0) {
        ga_in_call = 1;
        c->status = e->fn(args, nargs, &c->res, &c->after, c->err);
        ga_in_call = 0;
    } else {
        ga_in_call = 0;
        c->status = 1;
        snprintf(c->err, sizeof c->err, "the call crashed with signal %d", sig);
    }
    c->out = cap_end(&c->outn);
    if (c->status == 0 && memchr(c->out, '\0', c->outn) != NULL) {
        c->status = 1;
        snprintf(c->err, sizeof c->err, "stdout holds a NUL byte");
    }
}

static void ga_jstring(GaBuf *b, const char *s, size_t n) {
    if (ga_enc_str(b, s, n)) ga_buf_puts(b, "\"\"");
}

/* ga_line reads one request {"fn":..,"args":[..]} and calls it. */
static int ga_request(const char *line, GaCall *c, GaVal **parsed, char *perr, const char **fnout) {
    GaVal *v = ga_parse(line, perr, 200);
    *parsed = v;
    if (!v || v->kind != GA_OBJ) return 1;
    const GaVal *fn = ga_get(v, "fn");
    const GaVal *args = ga_get(v, "args");
    if (!fn || fn->kind != GA_STR) {
        snprintf(perr, 200, "the request has no fn");
        return 1;
    }
    *fnout = fn->s;
    static const GaVal none = {GA_LIST, 0, 0, 0, 0, 0, 0.0, NULL, 0, NULL, NULL, 0};
    if (!args) args = &none;
    ga_call(fn->s, args->items, args->n, c);
    return 0;
}

static void ga_c_init(GaCall *c) { memset(c, 0, sizeof *c); }

static void ga_record(const char *in, const char *outpath) {
    FILE *f = fopen(in, "r");
    FILE *o = fopen(outpath, "w");
    if (!f || !o) {
        fprintf(stderr, "cannot open the input or output file\n");
        exit(1);
    }
    char *line = NULL;
    size_t cap = 0;
    GaCall c;
    ga_c_init(&c);
    GaBuf line_out;
    memset(&line_out, 0, sizeof line_out);
    while (getline(&line, &cap, f) > 0) {
        if (line[strspn(line, " \t\r\n")] == '\0') continue;
        char perr[256] = "";
        GaVal *parsed = NULL;
        const char *fn = "";
        ga_buf_reset(&line_out);
        if (ga_request(line, &c, &parsed, perr, &fn)) {
            ga_buf_puts(&line_out, "{\"drop\":");
            ga_jstring(&line_out, perr, strlen(perr));
            ga_buf_putc(&line_out, '}');
        } else if (c.status) {
            ga_buf_puts(&line_out, "{\"drop\":");
            ga_jstring(&line_out, c.err, strlen(c.err));
            ga_buf_putc(&line_out, '}');
            free(c.out);
        } else {
            ga_buf_puts(&line_out, "{\"result\":");
            ga_buf_putn(&line_out, c.res.p, c.res.n);
            ga_buf_puts(&line_out, ",\"args_after\":[");
            ga_buf_putn(&line_out, c.after.p ? c.after.p : "", c.after.n);
            ga_buf_puts(&line_out, "],\"stdout\":");
            if (ga_enc_str(&line_out, c.out, c.outn)) {
                line_out.n = 0;
                ga_buf_puts(&line_out, "{\"drop\":\"stdout is not valid UTF-8\"}");
            } else {
                ga_buf_putc(&line_out, '}');
            }
            free(c.out);
        }
        fwrite(line_out.p, 1, line_out.n, o);
        fputc('\n', o);
        if (parsed) {
            ga_free(parsed);
            free(parsed);
        }
    }
    fclose(f);
    fclose(o);
}

static void ga_serve(void) {
    char *line = NULL;
    size_t cap = 0;
    GaCall c;
    ga_c_init(&c);
    GaBuf o;
    memset(&o, 0, sizeof o);
    while (getline(&line, &cap, stdin) > 0) {
        if (line[strspn(line, " \t\r\n")] == '\0') continue;
        char perr[256] = "";
        GaVal *parsed = NULL;
        const char *fn = "";
        ga_buf_reset(&o);
        GaVal *probe = ga_parse(line, perr, 200);
        const GaVal *id = probe ? ga_get(probe, "id") : NULL;
        char idtext[40] = "null";
        if (id && id->kind == GA_INT) snprintf(idtext, sizeof idtext, "%lld", id->i);
        const GaVal *fnv = probe ? ga_get(probe, "fn") : NULL;
        if (fnv && fnv->kind == GA_STR && strcmp(fnv->s, "__exports") == 0) {
            ga_buf_puts(&o, "{\"id\":");
            ga_buf_puts(&o, idtext);
            ga_buf_puts(&o, ",\"result\":{\"ok\":[");
            for (size_t i = 0; i < ga_table_n; i++) {
                if (i) ga_buf_putc(&o, ',');
                ga_jstring(&o, ga_table[i].name, strlen(ga_table[i].name));
            }
            ga_buf_puts(&o, "]},\"panic\":\"\",\"args_after\":[],\"stdout\":\"\"}");
        } else if (ga_request(line, &c, &parsed, perr, &fn) || c.status) {
            const char *why = parsed && parsed->kind == GA_OBJ && !c.status ? perr : c.err;
            if (!parsed) why = perr;
            ga_buf_puts(&o, "{\"id\":");
            ga_buf_puts(&o, idtext);
            ga_buf_puts(&o, ",\"result\":{\"err\":{\"type\":\"Unencodable\",\"message\":");
            ga_jstring(&o, why, strlen(why));
            ga_buf_puts(&o, "}},\"panic\":\"\",\"args_after\":[],\"stdout\":\"\"}");
            if (parsed && c.out) free(c.out);
        } else {
            ga_buf_puts(&o, "{\"id\":");
            ga_buf_puts(&o, idtext);
            ga_buf_puts(&o, ",\"result\":");
            ga_buf_putn(&o, c.res.p, c.res.n);
            ga_buf_puts(&o, ",\"panic\":\"\",\"args_after\":[");
            ga_buf_putn(&o, c.after.p ? c.after.p : "", c.after.n);
            ga_buf_puts(&o, "],\"stdout\":");
            if (ga_enc_str(&o, c.out, c.outn)) ga_buf_puts(&o, "\"\"");
            ga_buf_putc(&o, '}');
            free(c.out);
        }
        fwrite(o.p, 1, o.n, ga_out);
        fputc('\n', ga_out);
        fflush(ga_out);
        if (probe) {
            ga_free(probe);
            free(probe);
        }
        if (parsed) {
            ga_free(parsed);
            free(parsed);
        }
    }
}

static long long ga_now(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (long long)t.tv_sec * 1000000000LL + t.tv_nsec;
}

/* ga_bench times the recorded calls: bench <cases.jsonl> <passes>. It prints {"calls":n,"passes":p,"ns":total}. */
static void ga_bench(const char *cases, int passes) {
    FILE *f = fopen(cases, "r");
    if (!f) exit(1);
    char *line = NULL;
    size_t cap = 0;
    GaVal **reqs = NULL;
    size_t n = 0, rcap = 0;
    while (getline(&line, &cap, f) > 0) {
        char perr[256] = "";
        GaVal *v = ga_parse(line, perr, 200);
        if (!v) continue;
        const GaVal *fn = ga_get(v, "fn");
        if (!fn || fn->kind != GA_STR || !ga_find(fn->s)) {
            ga_free(v);
            free(v);
            continue;
        }
        if (n == rcap) {
            rcap = rcap ? rcap * 2 : 64;
            reqs = (GaVal **)realloc(reqs, rcap * sizeof *reqs);
        }
        reqs[n++] = v;
    }
    fclose(f);
    GaCall c;
    ga_c_init(&c);
    long long total = 0;
    for (int p = -1; p < passes; p++) {
        long long t0 = ga_now();
        for (size_t i = 0; i < n; i++) {
            const GaVal *fn = ga_get(reqs[i], "fn");
            const GaVal *args = ga_get(reqs[i], "args");
            if (!args) continue;
            ga_call(fn->s, args->items, args->n, &c);
            free(c.out);
        }
        if (p >= 0) total += ga_now() - t0;
    }
    fprintf(ga_out, "{\"calls\":%zu,\"passes\":%d,\"ns\":%lld}\n", n, passes, total);
    fflush(ga_out);
}

int main(int argc, char **argv) {
    ga_out = fdopen(dup(1), "w");
    dup2(2, 1); /* whatever the unit prints outside a call goes to stderr */
    ga_install();
    if (argc >= 4 && strcmp(argv[1], "record") == 0) {
        ga_record(argv[2], argv[3]);
    } else if (argc >= 2 && strcmp(argv[1], "serve") == 0) {
        ga_serve();
    } else if (argc >= 4 && strcmp(argv[1], "bench") == 0) {
        ga_bench(argv[2], atoi(argv[3]));
    } else {
        fprintf(stderr, "usage: harness record <inputs> <out> | serve | bench <cases> <passes>\n");
        return 2;
    }
    return 0;
}
