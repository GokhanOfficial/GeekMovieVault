# Top-level convenience targets.
#
# Backend targets go through ./scripts/go.sh (uses the local Go toolchain when
# present, or a Docker Go image otherwise).

.DEFAULT_GOAL := help

.PHONY: help build test lint fmt dev-backend dev-frontend up down logs clean jwt-secret

help: ## Show this help
	@echo "GeekMovieVault — available targets:"
	@echo
	@grep -hE '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

build: ## Build the backend binary and the frontend bundle
	$(MAKE) -C backend-go build
	cd frontend && npm run build

test: ## Run backend, sidecar, and frontend test suites
	$(MAKE) -C backend-go test
	cd sidecar && node guard-check.mjs && node globals-check.mjs && node adapters-check.mjs && node registry-check.mjs && node stream-check.mjs
	cd frontend && npm test

lint: ## Run gofmt/go vet and the frontend linter
	$(MAKE) -C backend-go lint
	cd frontend && npm run lint

fmt: ## Format all Go files
	$(MAKE) -C backend-go fmt

dev-backend: ## Run the Go API on :8080
	$(MAKE) -C backend-go run

dev-frontend: ## Run the Vite dev server
	cd frontend && npm run dev

up: ## Start the full stack with Docker Compose
	docker compose up -d

down: ## Stop the stack
	docker compose down

logs: ## Tail container logs
	docker compose logs -f

clean: ## Remove build output from backend and frontend
	$(MAKE) -C backend-go clean
	rm -rf frontend/dist

jwt-secret: ## Replace JWT_SECRET in .env with a fresh random value (signs everyone out)
	./scripts/rotate-jwt-secret.sh
