<h1><img src="frontend/public/favicon.svg" width="36" height="36" alt=""> GeekMovieVault</h1>

[English](README.md) | [Türkçe](README.tr.md)

A self-hosted library and web player for films, series and anime, for people who run their own server and want browsing, watch history and playback in one place.

[![CI](https://github.com/GokhanOfficial/GeekMovieVault/actions/workflows/ci.yml/badge.svg?event=pull_request)](https://github.com/GokhanOfficial/GeekMovieVault/actions/workflows/ci.yml)
[![Container Images](https://github.com/GokhanOfficial/GeekMovieVault/actions/workflows/image.yml/badge.svg)](https://github.com/GokhanOfficial/GeekMovieVault/actions/workflows/image.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

![Home page with a large featured series, its rating and summary, and the start of the Continue watching row](docs/images/home-en.webp)

> **Disclaimer:** GeekMovieVault ships **zero media content and zero pre-bundled third-party streaming sources**. Catalogue metadata is fetched from TMDB using your own API credentials. Any external addon or manifest added through the admin panel is configured solely by the server operator and remains the operator's responsibility.

## Features

- Browse, search and filter a TMDB catalogue, with season and episode pages.
- Pick up where you left off, and keep a watchlist, favorites, collections and a watched history.
- Play in the browser with audio track, subtitle and subtitle-delay controls inside the player.
- Add your own Stremio-compatible addons from the admin panel; the project ships with none.
- Sign in with a passkey or password through Ory Kratos; an administrator approves new accounts.
- Use it in English, Turkish, German, French, Spanish, Brazilian Portuguese, Italian or Russian, on desktop or phone.

The technical side of each is under [Features in detail](#features-in-detail).

## Screenshots

| | |
|---|---|
| ![Continue watching row with progress bars above a numbered Top rated row of posters](docs/images/continue-watching-and-shelves-en.webp)<br>Continue watching and the home shelves | ![Series page with a resume button, library actions, season buttons and a list of episodes, two marked as watched](docs/images/series-page-with-episodes-en.webp)<br>A series page with seasons and episodes |
| ![Player showing a scene from Sintel with an English subtitle, the progress bar and playback controls](docs/images/player-with-subtitles-en.webp)<br>The player with subtitles and source switching | ![Admin overview with user, transfer, download and visit totals above a bar chart of traffic per provider](docs/images/admin-overview-en.webp)<br>Admin overview with traffic per provider |

<p align="center">
  <img src="docs/images/phone-home-en.webp" width="280" alt="Home page on a phone, with the featured series and a navigation bar at the bottom"><br>
  Home page on a phone
</p>

The screenshots show the real application (its header reads "Movie Archive") with demo data: invented titles, accounts, providers and figures. Credits for the film images are [at the end](#screenshot-credits).

## Quick Start

### 1. Prerequisites

- Docker & Docker Compose v2
- A free [TMDB API](https://www.themoviedb.org/settings/api) Read Access Token (`TMDB_READ_TOKEN`) or v3 API Key (`TMDB_API_KEY`)
- For any address other than `localhost`: HTTPS (sign-in cookies and passkeys require it)

An identity server is included. If you already run Ory Kratos, you can use that one instead.

### 2. Configure Environment

```bash
git clone https://github.com/GokhanOfficial/GeekMovieVault.git
cd GeekMovieVault
cp .env.example .env
```

Generate a strong `JWT_SECRET` and a separate `INTEGRATIONS_ENC_KEY` (minimum 32 characters each) and fill in the required variables in `.env`:

```bash
openssl rand -base64 48
```

Minimum variables (`INTEGRATIONS_ENC_KEY` is optional, but tracker tokens are stored unencrypted without it):

```env
JWT_SECRET=<generated-random-secret>
INTEGRATIONS_ENC_KEY=<another-random-secret>
COMPOSE_PROFILES=standalone
# APP_PUBLIC_URL: http://localhost:5050 to try it locally
APP_PUBLIC_URL=https://movies.example.com
TMDB_READ_TOKEN=<your-tmdb-v4-read-token>
TMDB_API_KEY=<your-tmdb-v3-api-key>
```

### 3. Prepare Data Directory & Start

The `app` container runs as `uid 10001:10001` with a read-only root filesystem:

```bash
mkdir -p ./data
sudo chown -R 10001:10001 ./data
docker compose up -d
```

The web UI listens on `127.0.0.1:5050` by default (place it behind your HTTPS reverse proxy).

Create the first administrator (change the address and the password), then sign in at `/login`:

```bash
docker exec -i geekmovievault-kratos kratos import identities -e http://127.0.0.1:4434 <<'JSON'
{"schema_id":"default","traits":{"email":"admin@example.com","username":"admin"},"metadata_public":{"role":"admin"},"credentials":{"password":{"config":{"password":"CHANGE-ME"}}},"verifiable_addresses":[{"value":"admin@example.com","verified":true,"via":"email","status":"completed"}]}
JSON
```

Using your own central Kratos, adding users and upgrading from the OIDC version: [docs/authentication.md](docs/authentication.md).

### 4. Using Prebuilt GHCR Images

Prebuilt `linux/amd64` images are published from `main` once every CI check has passed. `latest` moves only when all three images were built; `sha-<commit>` tags and digests pin a release:

- `ghcr.io/gokhanofficial/geekmovievault-app:latest`
- `ghcr.io/gokhanofficial/geekmovievault-frontend:latest`
- `ghcr.io/gokhanofficial/geekmovievault-provider:latest`

See [docs/deployment.md](docs/deployment.md) for a production `docker-compose.override.yml` example, reverse proxy configuration, and SQLite backup guidelines.

### 5. Adding Extensions (Admin Panel)

GeekMovieVault starts with an empty extension registry. After signing in as an administrator:

1. Open **`/admin/manifests`**.
2. Add a Stremio-compatible manifest URL.
3. Review the discovered catalogues and providers, enable the homepage shelves or providers you want, and approve bundle SHA-256 hashes if an upstream bundle updates.

## Features in detail

**GeekMovieVault** is a self-hosted movie, TV series, and anime catalogue and media player powered by **TMDB** metadata, an isolated **Node.js** extension runner for operator-configured **Stremio** manifests and bundles, and a **Go** streaming/remux proxy behind **Nginx**.

- **TMDB-Backed Catalogue & Personal Library**: Home discovery shelves, search, genre/year filtering, season/episode detail pages, Watchlist, Favorites, Collections, Watched history, and Continue Watching.
- **Operator-Managed Addons & Live TV**: Add standard Stremio HTTP addons or JavaScript extension manifests from `/admin/manifests`, toggle individual providers or homepage shelves, and enforce **SHA-256 hash pinning** on every synced bundle.
- **Adaptive Source Discovery & Ranking**: Progressive NDJSON source resolution (`/sources/stream`) paired with **EWMA hybrid provider scoring** (hit rate, usage bonus, latency decay, automatic quarantine, and exploration slots) that learns your fastest reliable providers over time.
- **Built-in Web Player & Pure-Remux**: **ArtPlayer** + lazy-loaded `hls.js` with unified audio track, subtitle, and subtitle-delay controls inside the player (`TrackPanel`), plus zero-transcode `ffmpeg -c copy` MKV/DUAL-to-HLS playback and HLS-to-MKV download.
- **Same-Origin Signed Streaming**: Rewrites HLS playlists into short-lived **HMAC-SHA256** signed URLs derived from `JWT_SECRET` so upstream credentials/headers never leak to browsers and unsigned proxy endpoints never exist.
- **Watch-Sync & Intro Skipping**: Built-in OAuth PKCE integrations for **Trakt** and **SIMKL**, **MDBList** integration, and automatic intro/outro skip segments via **IntroDB**, **TheIntroDB**, and **AniSkip**.
- **Security by Default**: **Ory Kratos** sign-in without redirects (passkey, password, TOTP and recovery codes) with admin approval queue, fail-closed `/admin` access (`metadata_public.role` / `ADMIN_EMAILS`), read-only Go container (`uid 10001`), separate internal-only sidecar (`uid 10002`), and **3-layer SSRF protection** in both Go and Node.js.
- **Interface Languages**: Turkish, English, German, French, Spanish, Brazilian Portuguese, Italian and Russian, chosen per account in the settings. Adding a language: [docs/i18n.md](docs/i18n.md).

## Architecture

```mermaid
flowchart LR
    Browser["Web Browser (React + ArtPlayer)"] -->|HTTPS| Proxy["Reverse Proxy (Traefik / Caddy / Nginx)"]
    Proxy --> Frontend["frontend (Nginx SPA + Stream Proxy)"]
    Frontend -->|/api/*| App["app (Go API, SQLite WAL, ffmpeg)"]
    App -->|Metadata| TMDB["TMDB API"]
    App -->|whoami| Kratos["Ory Kratos (bundled or central)"]
    Browser -->|Sign-in flows| Kratos
    App -->|Internal :8090| Sidecar["provider (Isolated Node.js Sidecar)"]
    Sidecar -->|SSRF-Guarded| Addons["Operator-Configured Addons / Manifests"]
    App -->|HMAC-Signed HLS / Pure-Remux| Media["Resolved Media Streams"]
```

| Service | Tech Stack | Role | Security Posture |
|---|---|---|---|
| `frontend` | React 19, TypeScript, Vite, Tailwind, ArtPlayer, Nginx | SPA delivery, CSP & security headers, unbuffered NDJSON/stream proxy | Non-privileged host guard, strict CSP, overwrites `X-Forwarded-For` |
| `app` | Go 1.26, `chi/v5`, SQLite WAL, `ffmpeg` | Session check against Kratos, TMDB catalogue, user library, watch-sync, signed HLS & pure-remux proxy | `uid 10001`, `read_only: true`, `cap_drop: ALL`, `no-new-privileges` |
| `provider` | Node 24 Alpine, `cheerio` | Isolated runtime for operator-added Stremio HTTP addons & extension bundles | `uid 10002`, internal network only, no DB/secrets access, 3-layer SSRF guard, Node Permission Model (no child processes, workers or native add-ons) |
| `kratos` (optional) | `oryd/kratos:v1.3.1`, SQLite | Bundled identity server, profile `standalone`; not needed with a central Kratos | No published port, admin API on container loopback only, `read_only: true` |

For deeper technical details, see [docs/architecture.md](docs/architecture.md).

## Documentation

- [Architecture & Security Model](docs/architecture.md)
- [Sign-in with Ory Kratos](docs/authentication.md)
- [Production Deployment & Reverse Proxy](docs/deployment.md)
- [Sidecar & Addon Contract](docs/addons-contract.md)
- [Local Development & Testing](docs/development.md)
- [Interface Languages](docs/i18n.md)
- [Security Policy](SECURITY.md)
- [Contributing Guide](CONTRIBUTING.md)

## Roadmap

- **Per-User Header Isolation**: Scoping upstream media playback headers per playback nonce.
- **Image Proxy**: Optional server-side image proxy for stricter `img-src` CSP policies.

## Screenshot credits

The film images and subtitles in the screenshots come from Blender open movies, licensed under [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/). Some frames were cropped:

- *Sintel*: © copyright Blender Foundation | [durian.blender.org](https://durian.blender.org)
- *Big Buck Bunny*: (c) copyright 2008, Blender Foundation / [www.bigbuckbunny.org](https://peach.blender.org)

All other titles and artwork are invented and were generated in code for these screenshots. The films are not part of this project.

## License

Released under the [MIT License](LICENSE).
