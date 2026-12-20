# Local Development & Testing

## Toolchain

- **Go 1.26** with `CGO_ENABLED=1` (`mattn/go-sqlite3` requires CGO) and `ffmpeg` in `PATH` (for remux features)
- **Node.js 24** (sidecar) and **Node.js 20+** (frontend)
- **Docker** (optional, for container builds and `./scripts/go.sh` fallback)

## Running Locally

### Backend (`backend-go/`)

```bash
cp .env.example .env
# Fill JWT_SECRET, OIDC_*, TMDB_* in .env
cd backend-go
CGO_ENABLED=1 go run ./cmd/server
```

### Sidecar (`sidecar/`)

```bash
cd sidecar
npm ci
PROVIDER_PORT=8090 node src/server.js
```

### Frontend (`frontend/`)

```bash
cd frontend
npm ci
npm run dev
```

## Verification Gates

Run these checks before opening a pull request (they match `.github/workflows/ci.yml`):

```bash
# Backend Go
cd backend-go
gofmt -l .
CGO_ENABLED=1 go vet ./...
CGO_ENABLED=1 go build ./...
CGO_ENABLED=1 go test -race -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out | tail -1  # must be >= 75%

# Sidecar offline checks
cd ../sidecar
node guard-check.mjs
node globals-check.mjs
node adapters-check.mjs
node registry-check.mjs
node stream-check.mjs

# Frontend
cd ../frontend
npm run lint
npm run typecheck
npm test
npm run build
```

Or run the combined Makefile targets from the repository root:

```bash
make lint
make test
make build
```
