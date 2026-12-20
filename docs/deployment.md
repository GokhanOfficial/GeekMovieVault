# Production Deployment Guide

This guide covers running GeekMovieVault in production using prebuilt container images from GitHub Container Registry (GHCR) behind an HTTPS reverse proxy.

## 1. Prepare Directory & Permissions

```bash
mkdir -p geekmovievault/data
cd geekmovievault
curl -fsSLO https://raw.githubusercontent.com/GokhanOfficial/GeekMovieVault/main/docker-compose.yml
curl -fsSLO https://raw.githubusercontent.com/GokhanOfficial/GeekMovieVault/main/.env.example
cp .env.example .env
sudo chown -R 10001:10001 ./data
```

## 2. Use Prebuilt GHCR Images (`docker-compose.override.yml`)

Create an untracked `docker-compose.override.yml` so the server pulls prebuilt images instead of building locally:

```yaml
services:
  app:
    build: !reset null
    image: ghcr.io/gokhanofficial/geekmovievault-app:latest
  frontend:
    build: !reset null
    image: ghcr.io/gokhanofficial/geekmovievault-frontend:latest
    cap_drop:
      - ALL
    cap_add:
      - CHOWN
      - SETGID
      - SETUID
      - NET_BIND_SERVICE
    security_opt:
      - no-new-privileges:true
    networks:
      - default
      - reverse-proxy # replace with your reverse proxy's Docker network
  provider:
    build: !reset null
    image: ghcr.io/gokhanofficial/geekmovievault-provider:latest

networks:
  reverse-proxy:
    external: true
```

Deploy or update without local builds:

```bash
docker compose pull
docker compose up -d --no-build
```

## 3. OIDC Setup

Configure a confidential OAuth 2.0 / OIDC client in your identity provider (Casdoor, Authentik, Keycloak, etc.):

- **Grant type**: Authorization Code with **PKCE (`S256`)**
- **Token endpoint auth**: `client_secret_basic`
- **Redirect URI**: `https://movies.example.com/api/auth/oidc/callback`
- **Scopes**: `openid profile email`

Set these variables in `.env`:

```env
OIDC_ISSUER=https://auth.example.com
OIDC_CLIENT_ID=...
OIDC_CLIENT_SECRET=...
OIDC_REDIRECT_URI=https://movies.example.com/api/auth/oidc/callback
ADMIN_EMAILS=admin@example.com
```

New OIDC users are created in a pending state (`approved = 0`) until an admin approves them under `/admin/users`.

## 4. Reverse Proxy Notes

- Forward traffic to `frontend:80` (or `127.0.0.1:5050` on the host).
- Set `APP_SERVER_NAMES=movies.example.com` in `.env` so the frontend Nginx rejects mismatched `Host` headers.
- Keep `TRUST_PROXY=true` when behind the bundled `frontend` Nginx container.
- Ensure your outer proxy does not buffer `application/x-ndjson` responses on `/api/media/media/*/sources/stream` and allows at least a 180-second read timeout on that route.

## 5. Backups & Upgrades

The entire application state lives in `./data/geekmovie.db` (SQLite WAL). To back up safely without stopping the container:

```bash
sqlite3 ./data/geekmovie.db ".backup './data/geekmovie-backup-$(date +%F).db'"
```

Database migrations (`001`–`018`) run automatically at startup. Always allow the full 40-second stop grace period when restarting `app` so the WAL flushes cleanly.
