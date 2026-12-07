# go-anything developer tasks. Run `make tools` once to install the helpers.

GO        ?= go
PKGS      := ./...
COVER_PKG := value cases compare manifest gate record diff bridge
MIN_COVER := 80
FUZZTIME  ?= 30s
VERSION   := $(shell git describe --tags --always 2>/dev/null || echo dev)
LDFLAGS   := -s -w -X github.com/bakhod1r/go-anything/internal/brand.Version=$(VERSION)

.PHONY: build test race cover lint fuzz e2e vuln release-snapshot tools golden fmt assets

build:
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)" -o go-anything ./cmd/go-anything

test:
	$(GO) vet $(PKGS)
	test -z "$$(gofmt -l .)"
	$(GO) test $(PKGS)

race:
	$(GO) test -race $(PKGS)

# cover fails when any listed package that exists is below MIN_COVER percent.
cover:
	@fail=0; \
	for p in $(COVER_PKG); do \
	  [ -d internal/$$p ] || continue; \
	  out=$$($(GO) test -cover ./internal/$$p/ | tail -1); \
	  pct=$$(echo "$$out" | sed -n 's/.*coverage: \([0-9.]*\)%.*/\1/p'); \
	  echo "internal/$$p $$pct%"; \
	  if [ -z "$$pct" ] || [ "$$(echo "$$pct < $(MIN_COVER)" | bc)" -eq 1 ]; then echo "  below $(MIN_COVER)%"; fail=1; fi; \
	done; exit $$fail

lint:
	golangci-lint run ./...

# fuzz runs every native fuzz target for FUZZTIME.
fuzz:
	@set -e; \
	for target in "./internal/value FuzzValueRoundTrip" "./internal/value FuzzCanonical" \
	  "./internal/cases FuzzCasesDecode" "./internal/compare FuzzCompare" "./internal/manifest FuzzParse"; do \
	  set -- $$target; echo "fuzz $$2"; \
	  $(GO) test -run '^$$' -fuzz "^$$2$$" -fuzztime $(FUZZTIME) $$1; \
	done

e2e:
	$(GO) test -tags e2e -timeout 30m ./e2e/...

vuln:
	govulncheck ./...

release-snapshot:
	goreleaser build --snapshot --clean

# golden rewrites the golden files of the packages that have them.
golden:
	$(GO) test ./internal/value ./internal/cases ./internal/compare ./internal/manifest ./internal/audit ./internal/analyze ./internal/goldentest -update

fmt:
	gofmt -w .

tools:
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
	$(GO) install golang.org/x/vuln/cmd/govulncheck@latest
	$(GO) install honnef.co/go/tools/cmd/staticcheck@latest

# assets refreshes the copies of testdata that selftest embeds. A test fails when they drift.
assets:
	mkdir -p internal/selftest/testdata
	cp -R testdata/fixtures testdata/ports internal/selftest/testdata/
