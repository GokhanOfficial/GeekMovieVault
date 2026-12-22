#!/bin/sh
# Bundled Kratos: derive the addresses, create the secrets once, migrate, serve.
set -eu
umask 077

url=${APP_PUBLIC_URL:-http://localhost:5050}
url=${url%/}
case "$url" in
  http://*|https://*) ;;
  *) echo "APP_PUBLIC_URL must start with http:// or https://" >&2; exit 1 ;;
esac
host=${url#*://}
case "$host" in
  ''|*[!A-Za-z0-9.:-]*) echo "APP_PUBLIC_URL must be an origin such as https://movies.example.com" >&2; exit 1 ;;
esac
export SERVE_PUBLIC_BASE_URL="$url/_auth/"
export SELFSERVICE_DEFAULT_BROWSER_RETURN_URL="$url/"
export SELFSERVICE_FLOWS_LOGIN_UI_URL="$url/login"
export SELFSERVICE_FLOWS_SETTINGS_UI_URL="$url/settings"
export SELFSERVICE_FLOWS_LOGOUT_AFTER_DEFAULT_BROWSER_RETURN_URL="$url/login"
export SELFSERVICE_METHODS_PASSKEY_CONFIG_RP_ID="${host%%:*}"
export SELFSERVICE_METHODS_PASSKEY_CONFIG_RP_ORIGINS="$url"

dir=/var/lib/sqlite
secret() {
  file="$dir/.$1.secret"
  if [ ! -s "$file" ]; then
    od -An -N16 -tx1 /dev/urandom | tr -d ' \n' > "$file.tmp"
    mv "$file.tmp" "$file"
  fi
  cat "$file"
}
SECRETS_COOKIE="$(secret cookie)"
SECRETS_CIPHER="$(secret cipher)" # xchacha20-poly1305 needs exactly 32 characters
export SECRETS_COOKIE SECRETS_CIPHER
export DSN="sqlite://$dir/db.sqlite?_fk=true"

config=/etc/config/kratos/kratos.yml
kratos migrate sql -e --yes -c "$config"
exec kratos serve -c "$config"
