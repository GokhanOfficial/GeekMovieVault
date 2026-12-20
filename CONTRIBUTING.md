# Contributing to GeekMovieVault

Contributions are welcome! Before opening a pull request, please review these guidelines.

## Scope & Content Policy

GeekMovieVault is a neutral, self-hosted media catalogue and player application. To keep the repository clean, legal, and maintainable:

- **No pre-bundled third-party media sources or scrapers**: Never add hardcoded third-party streaming site names, unofficial scraper repositories, pre-bundled provider lockfiles, or copyright-infringing media URLs anywhere in code, comments, tests, fixtures, docs, or commit messages.
- **Neutral test fixtures only**: Use reserved RFC 2606 / RFC 6761 domains (`.example`, `.example.com`, `.test`, `.invalid`) and generic identifiers (`provider-a`, `addon-1`, `tv:channel-1`) in tests and documentation.
- **No personal infrastructure or secrets**: Never commit `.env` files, API tokens, personal domains, or private server names.

## Development Workflow

1. Fork the repository and create a topic branch from `main`.
2. Run the local verification gates before pushing:
   - **Backend (`backend-go/`)**: `gofmt -l .`, `CGO_ENABLED=1 go vet ./...`, `CGO_ENABLED=1 go test -race -coverpkg=./... ./...` (>= 75% coverage).
   - **Sidecar (`sidecar/`)**: `node guard-check.mjs && node globals-check.mjs && node adapters-check.mjs && node registry-check.mjs && node stream-check.mjs`.
   - **Frontend (`frontend/`)**: `npm run lint`, `npm run typecheck`, `npm test`, `npm run build`.
3. Keep pull requests focused and include tests for behavioural changes.

See [docs/development.md](docs/development.md) for full local setup details.
