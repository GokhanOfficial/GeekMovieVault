#!/bin/sh
# Replaces JWT_SECRET in .env with a fresh random value.
#
# The server refuses to start on an empty, example or guessable secret, and the
# example value once shipped in .env.example is public in git history. Rotating
# invalidates share and playback links; sign-ins and stored data do not depend on it.
# The new value is never printed, and the previous .env is kept as .env.bak.
#
#   ./scripts/rotate-jwt-secret.sh [path/to/.env]
set -eu

ENV_FILE="${1:-$(cd "$(dirname "$0")/.." && pwd)/.env}"
[ -f "$ENV_FILE" ] || { echo "bulunamadı: $ENV_FILE" >&2; exit 1; }

SECRET=$(openssl rand -base64 48 | tr -d '\n')
umask 077
cp -p "$ENV_FILE" "$ENV_FILE.bak"
TMP="$ENV_FILE.tmp.$$"
trap 'rm -f "$TMP"' EXIT

# awk instead of sed: a base64 value contains '/' and '+', which would need
# escaping in a sed replacement.
SECRET="$SECRET" awk '
  /^JWT_SECRET=/ { print "JWT_SECRET=" ENVIRON["SECRET"]; done = 1; next }
  { print }
  END { if (!done) print "JWT_SECRET=" ENVIRON["SECRET"] }
' "$ENV_FILE" > "$TMP"
cat "$TMP" > "$ENV_FILE"

echo "JWT_SECRET yenilendi ($ENV_FILE). Önceki dosya: $ENV_FILE.bak"
echo "Uygulamak için: docker compose up -d app"
