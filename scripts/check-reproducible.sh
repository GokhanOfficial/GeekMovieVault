#!/bin/sh
# Reproducibility check for backend-go/Dockerfile.
#
# The O-2 change (COPY go.mod go.sum + go mod download/verify + -trimpath) is
# supposed to make two builds of the same tree produce byte-identical binaries.
# This script builds the same image twice under different image tags and compares
# the SHA-256 of the extracted /app/server.
#
# A caveat worth stating up front: `docker build` timestamps image layers, so the
# *image* digest is not stable. This compares the binary payload only, which is
# what -trimpath actually governs.
#
# Usage: scripts/check-reproducible.sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BUILDER_IMAGE="gmv-repro-builder:${1:-check}"
SERVER_BIN="app/server"

build_and_hash() {
    suffix="$1"
    shift
    tag="${BUILDER_IMAGE}-${suffix}"
    printf 'building %s ... ' "$tag"
    # --no-cache on the second build so a cached module layer cannot be what
    # makes the two agree.
    docker build "$@" -q -t "$tag" "$ROOT/backend-go" >/dev/null
    cid="$(docker create "$tag")"
    # `docker cp <file> -` emits a one-member tar whose name is the file's
    # basename, so the member to extract is `server`, not `./server`.
    hash="$(docker cp "$cid:/app/server" - | tar -xO server | sha256sum | cut -d' ' -f1)"
    docker rm -f "$cid" >/dev/null
    printf '%s\n' "$hash"
}

h1="$(build_and_hash a)"
h2="$(build_and_hash b --no-cache)"

printf '\n  build a: %s\n  build b: %s\n' "$h1" "$h2"

if [ "$h1" != "$h2" ]; then
    echo "NOT reproducible: the two builds differ" >&2
    exit 1
fi

echo "reproducible: identical /app/server across two independent builds"
