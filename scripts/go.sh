#!/bin/sh
# GeekMovieVault — runs Go commands locally or via Docker.
# Yerel Go kurulu değil; modül/build cache kalıcı docker volume'larda tutulur.
#
# Kullanım:
#   ./scripts/go.sh test ./...
#   ./scripts/go.sh vet ./...
#   ./scripts/go.sh mod tidy
#   ./scripts/go.sh build ./cmd/server
set -e

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BACKEND="$ROOT/backend-go"

if command -v go >/dev/null 2>&1; then
    cd "$BACKEND"
    exec go "$@"
fi

# TMDB credentials are the only host secrets a Go test needs, and only the
# opt-in integration test reads them (`-tags=integration`). They are forwarded
# one variable at a time rather than with `--env-file`: the .env also holds
# JWT_SECRET and the admin password, and a wrapper whose job is to run
# `go test ./...` has no business handing those to an ephemeral container.
# An unset variable stays unset inside the container, which is what the unit
# tests expect.
env_args=""
if [ -n "${TMDB_API_KEY:-}" ]; then
    env_args="$env_args -e TMDB_API_KEY=$TMDB_API_KEY"
fi
if [ -n "${TMDB_READ_TOKEN:-}" ]; then
    env_args="$env_args -e TMDB_READ_TOKEN=$TMDB_READ_TOKEN"
fi

# shellcheck disable=SC2086 # env_args is a deliberately word-split arg list
exec docker run --rm \
    -v "$BACKEND:/app" \
    -v "$ROOT/sidecar:/sidecar:ro" \
    -v gmv-gomodcache:/go/pkg/mod \
    -v gmv-gobuildcache:/root/.cache/go-build \
    -w /app \
    -e CGO_ENABLED=1 \
    $env_args \
    gmv-go:1.25 \
    go "$@"
