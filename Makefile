SHELL := /bin/bash

# Polaris: `make check` is the one entry point, and CI's ci.yml runs exactly that, so a green local
# check is a green CI check. `make help` lists the rest.

GO       ?= go
PNPM     ?= pnpm
WEB_DIR  := web
BIN      ?= polaris
FUZZTIME ?= 30s
# Same shape CI's docker-publish.yml computes: r<commit count>.<short sha>.
VERSION  ?= r$(shell git rev-list --count HEAD 2>/dev/null || echo 0).$(shell git rev-parse --short HEAD 2>/dev/null || echo dev)

GO_FILES := $(shell git ls-files '*.go')

.DEFAULT_GOAL := check
.PHONY: help check fmt fmt-check vet lint test test-short web web-install web-check build fuzz stub-web clean

help: ## List the commands
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-12s %s\n", $$1, $$2}'

# web comes before the Go steps on purpose: web/embed.go go:embeds web/build/, which is not committed, so
# `go build`, `go vet` and `go test` all fail outright on a checkout that has never built the frontend.
check: fmt-check web web-check vet lint test ## Everything CI requires: format, frontend, vet, lint, tests
	@echo "check: all green"

## --- Go ------------------------------------------------------------------------------------------------

fmt: ## Format every tracked Go file
	gofmt -w $(GO_FILES)

fmt-check: ## Fail if any tracked Go file is not gofmt-clean
	@out="$$(gofmt -l $(GO_FILES))"; \
	if [ -n "$$out" ]; then echo "not gofmt-clean (run make fmt):"; echo "$$out"; exit 1; fi
	@echo "fmt-check: clean"

vet: ## go vet
	$(GO) vet ./...

lint: ## golangci-lint, configured by .golangci.yml
	golangci-lint run ./...

# -race is the only place cgo is allowed to appear: the race runtime needs it, and the binary itself still
# builds with CGO_ENABLED=0 (see `build`). -shuffle=on catches tests that only pass in source order.
test: ## go test -race -shuffle=on ./... (what check and CI run)
	CGO_ENABLED=1 $(GO) test -race -shuffle=on -count=1 ./...

test-short: ## go test ./... without the race runtime, for a fast loop
	$(GO) test ./...

build: web ## Build the web app, then the polaris binary
	CGO_ENABLED=0 $(GO) build -ldflags="-s -w -X main.Version=$(VERSION)" -o $(BIN) .

# `go test -fuzz` takes exactly one target per invocation, so list them from the source and loop. A failing
# input lands in testdata/fuzz/ and should be committed as a regression seed. ci.yml's nightly job runs this.
fuzz: stub-web ## Fuzz every target for FUZZTIME each (default 30s); `go test ./...` already replays the seeds
	@set -u; status=0; \
	for file in $$(grep -rl --include=fuzz_test.go '^func Fuzz' .); do \
	  pkg=$$(dirname "$$file"); \
	  for target in $$(grep -oE '^func Fuzz[A-Za-z0-9_]+' "$$file" | awk '{print $$2}'); do \
	    echo "== $$pkg $$target"; \
	    $(GO) test "$$pkg" -run='^$$' -fuzz="^$${target}\$$" -fuzztime="$(FUZZTIME)" || status=1; \
	  done; \
	done; \
	exit $$status

## --- frontend ------------------------------------------------------------------------------------------

web-install:
	cd $(WEB_DIR) && $(PNPM) install --frozen-lockfile

web: web-install ## Build the SvelteKit app into web/build (what go:embed ships)
	cd $(WEB_DIR) && $(PNPM) run build

web-check: web-install ## svelte-check and vitest
	cd $(WEB_DIR) && $(PNPM) run check
	cd $(WEB_DIR) && $(PNPM) run test

# The fuzz targets never touch the frontend, but go:embed needs web/build/ to hold at least one file for
# anything importing web/ to compile. An empty placeholder is enough and saves a pnpm install.
stub-web:
	@if [ ! -e $(WEB_DIR)/build ]; then mkdir -p $(WEB_DIR)/build && touch $(WEB_DIR)/build/.keep; fi

clean: ## Remove the built binary and web/build
	rm -rf $(BIN) $(WEB_DIR)/build
