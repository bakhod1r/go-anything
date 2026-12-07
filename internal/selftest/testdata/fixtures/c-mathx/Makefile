CC ?= cc
CFLAGS ?= -O1 -std=gnu11
LDLIBS ?= -lm

mathx_test: test.c mathx.c mathx.h
	$(CC) $(CFLAGS) -o $@ test.c mathx.c $(LDLIBS)

probe: probe.c mathx.c mathx.h
	$(CC) $(CFLAGS) -o $@ probe.c mathx.c $(LDLIBS)

check: mathx_test
	./mathx_test

.PHONY: check
