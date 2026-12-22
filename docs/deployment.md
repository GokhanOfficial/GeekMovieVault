# Production Deployment Guide

This guide covers running GeekMovieVault in production using prebuilt container images from GitHub Container Registry (GHCR) behind an HTTPS reverse proxy.

## 1. Prepare Directory & Permissions

```bash
mkdir -p geekmovievault/data geekmovievault/kratos
cd geekmovievault
curl -fsSLO https://raw.githubusercontent.com/GokhanOfficial/GeekMovieVault/main/docker-compose.yml
curl -fsSLO https://raw.githubusercontent.com/GokhanOfficial/GeekMovieVault/main/.env.example
cp .env.example .env
for f in kratos.yml identity.schema.json start.sh; do  # bundled identity server
  curl -fsSL -o kratos/$f https://raw.githubusercontent.com/GokhanOfficial/GeekMovieVault/main/kratos/$f
done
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

## 3. Sign-in

Sign-in is handled by Ory Kratos. Choose one in `.env`:

- **Bundled**: `COMPOSE_PROFILES=standalone` and `APP_PUBLIC_URL=https://movies.example.com`, then create the first
  administrator with the command in [authentication.md](authentication.md).
- **Central**: `COMPOSE_PROFILES=` (empty), `KRATOS_PUBLIC_URL=https://id.example.com` and
  `KRATOS_INTERNAL_URL=http://ory-kratos:4433`. [authentication.md](authentication.md) lists what the central Kratos
  has to allow and how to join its Docker network.

New users wait (`approved = 0`) until an administrator approves them under `/admin/users`.

## 4. Reverse Proxy Notes

- Forward traffic to `frontend:80` (or `127.0.0.1:5050` on the host).
- Set `APP_SERVER_NAMES=movies.example.com` in `.env` so the frontend Nginx rejects mismatched `Host` headers.
- Keep `TRUST_PROXY=true` when behind the bundled `frontend` Nginx container.
- Ensure your outer proxy does not buffer `application/x-ndjson` responses on `/api/media/media/*/sources/stream` and allows at least a 180-second read timeout on that route.

- With the bundled Kratos, pass the original `Host` header on; its cookies and passkeys depend on it.

## 5. Backups & Upgrades

The application state lives in `./data/geekmovie.db` (SQLite WAL). To back up safely without stopping the container:

```bash
sqlite3 ./data/geekmovie.db ".backup './data/geekmovie-backup-$(date +%F).db'"
```

The bundled Kratos keeps accounts and secrets in the `kratos_data` volume; back it up as well.

Upgrading from the OIDC version needs a few extra steps: see [authentication.md](authentication.md#upgrading-from-the-oidc-version).

Database migrations (`001`–`027`) run automatically at startup. Always allow the full 40-second stop grace period when restarting `app` so the WAL flushes cleanly.
