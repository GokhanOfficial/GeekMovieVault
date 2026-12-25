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

Images are published only after all CI checks passed on `main`, and `latest` moves only when all three were built. To
pin or roll back a release, replace `latest` with `sha-<commit>` on all three images. The monthly rebuild with fresh base
packages reuses those tags; for an image that can never change use its digest (`…-app@sha256:…`), which every run of
the *image* workflow lists in its summary.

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

### Snapshots before an upgrade

When a new version brings database migrations, the server first writes a copy to
`./data/snapshots/geekmovie-before-<migration>.db` and stops if it cannot. The three newest are kept. They need as much
free space as the database, and they are no substitute for backups on another disk.

To go back, stop the server, put the copy in place and start the previous image. Everything saved since the upgrade is
lost:

```bash
docker compose stop app
sudo rm -f ./data/geekmovie.db-wal ./data/geekmovie.db-shm
sudo cp ./data/snapshots/geekmovie-before-<migration>.db ./data/geekmovie.db
sudo chown 10001:10001 ./data/geekmovie.db
docker compose up -d --no-build
```

### Other state

The bundled Kratos keeps accounts and secrets in the `kratos_data` volume; back it up as well.

Upgrading from the OIDC version needs a few extra steps: see [authentication.md](authentication.md#upgrading-from-the-oidc-version).

Database migrations run automatically at startup. Always allow the full 40-second stop grace period when restarting `app` so the WAL flushes cleanly.

## 6. Integration credentials

With `INTEGRATIONS_ENC_KEY` set, the users' Trakt, SIMKL and MDBList credentials are stored encrypted (AES-256-GCM).

- **Turn it on**: generate a value with `openssl rand -base64 48`, put it in `.env` and run `docker compose up -d app`.
  Credentials that are already stored are encrypted during that start. Backups and snapshots made earlier still hold them
  as plain text; delete those you no longer need.
- **Keep it**: it is never derived from `JWT_SECRET` and is not in the database, so back it up separately. `make jwt-secret` does not touch it.
- **Lost or changed key**: the server refuses to start rather than overwrite credentials it cannot read. Restore the old
  key, or discard the connections and let the users connect again:

  ```bash
  docker compose stop app
  sudo sqlite3 ./data/geekmovie.db "DELETE FROM user_integrations;"
  sudo chown 10001:10001 ./data/geekmovie.db*
  docker compose up -d app
  ```

- **Older images** cannot read encrypted credentials. After a rollback, users have to connect again.
