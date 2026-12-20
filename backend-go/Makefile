# Convenience targets for backend-go.
#
# Go is not necessarily installed locally, so every target routes through the
# ./scripts/go.sh wrapper, which uses a local toolchain when it finds one and
# otherwise runs the pinned `gmv-go:1.25` image with the module and build
# caches kept in named Docker volumes.

BACKEND_DIR := $(dir $(abspath $(lastword $(MAKEFILE_LIST))))
GO         := ../scripts/go.sh

# gofmt is not a `go` subcommand, so it cannot be routed through scripts/go.sh.
# Use a local toolchain when one exists; otherwise fall back to the same pinned
# image that scripts/go.sh uses. Without this fallback the lint target would
# pass vacuously on a machine with no Go installed, because `gofmt -l` would
# resolve to an empty string from a missing binary.
GO_IMAGE ?= gmv-go:1.25
ifeq ($(shell command -v gofmt 2>/dev/null),)
GOFMT := docker run --rm -v $(CURDIR):/app -w /app $(GO_IMAGE) gofmt
else
GOFMT := gofmt
endif

.DEFAULT_GOAL := help

.PHONY: help build run test test-race cover fmt lint vet tidy clean

help: ## Show this help
	@echo "backend-go — available targets:"
	@echo
	@grep -hE '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

build: ## Compile the server binary
	$(GO) build -o bin/server ./cmd/server

run: ## Run the server on :8080 (reads ../.env via the environment)
	$(GO) run ./cmd/server

test: ## Run the test suite
	$(GO) test ./...

test-race: ## Run the test suite with the race detector
	$(GO) test -race -count=1 ./...

cover: ## Run tests and write coverage.out
	$(GO) test -race -covermode=atomic -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out | tail -1

fmt: ## Format all Go files
	$(GOFMT) -w .

lint: ## Check formatting (fails on any diff)
	@unformatted="$$($(GOFMT) -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "not gofmt-clean (run 'make fmt'):"; echo "$$unformatted"; exit 1; \
	fi
	@echo "gofmt clean"
	$(MAKE) vet

vet: ## Run go vet
	$(GO) vet ./...

tidy: ## Tidy go.mod / go.sum
	$(GO) mod tidy

clean: ## Remove build output
	rm -rf bin coverage.out
