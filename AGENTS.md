# AGENTS.md

Self-hosted movie/series/anime archive (**GeekMovieVault**). TMDB catalogue; streams and subtitles resolve in an
isolated Node 24 sidecar for operator-configured Stremio/extension manifests and relay via a Go API (HMAC-signed HLS
rewriting + `ffmpeg` pure-remux) behind Nginx.

## Public Repository Hygiene (Mandatory)

This is a **public open-source repository**. Every code change, comment, test fixture, migration, doc, commit message,
and PR description MUST follow these non-negotiable rules:

- **Zero pre-bundled media sources or piracy references**: Never add hardcoded third-party streaming/piracy site names,
  hoster/CDN domains, unofficial scraper repositories, pre-bundled provider lockfiles, or copyright-infringing URLs
  anywhere in the repository.
- **Neutral fixtures only**: Use RFC 2606 / RFC 6761 reserved domains (`.example`, `.example.com`, `.test`, `.invalid`)
  and generic identifiers (`provider-a`, `provider-b`, `addon-1`, `tv:channel-1`) in tests, docs, and comments.
- **Zero personal data or private infrastructure**: Never commit `.env`, `.env.bak`, `docker-compose*.bak`,
  `docker-compose.override.yml`, `opencode.json`, personal domains, real user emails, private server names, or
  self-hosted runner names.
- **Dynamic configuration via Admin Panel**: Provider selection, provider toggling, and homepage catalogue visibility
  are managed at runtime through `/admin/manifests` and automatic EWMA scoring (`provider_stats`) — never hardcode
  site-specific priority lists, exclusion maps, or prefix filters in source code.

## Repository Map

- `backend/` — Go 1.26 (`chi/v5`, `sqlx`, CGO SQLite, `ffmpeg`) API, Kratos session check, signed HLS proxy, pure-remux (`cmd/`, `internal/`).
- `sidecar/` — Isolated Node 24 (`cheerio`) internal extension runner `:8090` (`src/`, `CONTRACT.md`, offline `*-check.mjs`).
- `frontend/` — React 19 + Vite + TS + Tailwind + ArtPlayer + lazy `hls.js`, behind Nginx (`nginx*.conf`).
- `kratos/` — Configuration of the bundled `oryd/kratos:v1.3.1` (compose profile `standalone`; `start.sh` derives addresses and secrets).
- `docs/` — Architecture, authentication, deployment, addon contract, and local development guides.
- `scripts/` & `.github/workflows/` — `go.sh`, `check-reproducible.sh`, `rotate-jwt-secret.sh`; `ci.yml`, `image.yml`.

## Containers & Deployment

- **Prebuilt images**: `ghcr.io/gokhanofficial/geekmovievault-{app,frontend,provider}:latest` built via `.github/workflows/image.yml`.
- **Containers**: `app` runs `10001:10001`, `read_only: true`, `cap_drop: ALL`, `stop_grace_period: 40s` (WAL flush;
  host `./data` must be `10001:10001`). Never set `read_only: true` on `provider` (uid `10002`, internal only; writes
  `/app/config.json` & `/app/registry/gen-<n>`). Keep `app` `depends_on: provider: service_started` (never
  `service_healthy` — API pushes the registry, so waiting deadlocks).
- **Publishing**: `image.yml` calls `ci.yml` (`workflow_call`) on every push to `main`, pushes `sha-*` tags only when it
  passes, and moves `latest` by digest in the `promote` job once all three images exist. Never tag `latest` in `build`.
- **Sidecar isolation**: Keep `provider` as a separate container from `app` so operator-loaded JavaScript extensions
  never share filesystem, UID, cgroup, secrets, or SQLite access with the Go API. It runs under Node's Permission Model
  (flags in `sidecar/Dockerfile` and `npm start`, asserted by `src/isolation.js`): never allow child processes, workers,
  add-ons or WASI, and do not use `fsync` there (Node disables it).

## Auth & Security

- **Ory Kratos is the only identity and session system** (`docs/authentication.md`). Never add a local password, an app
  session cookie or a redirect login. `internal/kratos` asks `/sessions/whoami` with the request's cookies (20 s cache
  keyed by the cookie's SHA-256, dropped on logout); `internal/accounts` maps `identity.id` to `users` through
  `kratos_identities` and claims a pre-Kratos row once, by `metadata_public.legacy_casdoor_id` or verified email. New
  accounts wait with `approved=0`.
- **Settings**: `KRATOS_PUBLIC_URL`, `KRATOS_INTERNAL_URL`, `PORTAL_SETTINGS_URL`, `ADMIN_ROLE_NAME`, `ADMIN_EMAILS`.
  `COMPOSE_PROFILES` and `APP_PUBLIC_URL` belong to compose only.
- **Admin**: `metadata_public.role == ADMIN_ROLE_NAME` or a verified address in `ADMIN_EMAILS`, decided from the live
  session (`users.is_admin` is not consulted); fails closed. `Origin`/`Sec-Fetch-Site` is checked on every
  cookie-authenticated mutation, and admins cannot revoke their own approval.
- **Kratos admin API** (`:4434`) stays on `127.0.0.1` in its container: never publish or proxy it. Under `/_auth/` nginx
  exposes only the browser flows listed in `frontend/docker-entrypoint.d/20-kratos.sh`.
- **`JWT_SECRET`** signs only non-browser credentials (playback, HLS, subtitle and add-on tokens); their key purposes are
  pinned strings, do not rename them. A shared-link token names one film or episode: routes that accept it use
  `middleware.RequireViewer` and check the scope; `RequireUser` refuses it.
- **`INTEGRATIONS_ENC_KEY`** (optional, never derived from `JWT_SECRET`) encrypts `user_integrations` credentials. Read and
  write those columns only through `integrations.Store`.
- **Config & SSRF**: `config.Validate()` fails fast on weak `JWT_SECRET` (<32 chars), malformed `KRATOS_*`, or missing TMDB
  creds. SSRF is gated in Go (`internal/config/mediaurl.go`) and sidecar 3-layer `fetch-guard.js` (`fetch` redirect loop
  + `dns.lookup` + `net.Socket.connect`); LAN addons need `MANIFEST_HOST_ALLOWLIST`.

## Streaming, Proxy, Nginx & UI

- **Signed HLS**: Upstream URLs are returned only via auth/rate-limited `/api/stream/direct`. `/api/stream/hls` uses
  HMAC-SHA256 (`k` over `u\ne\np`, derived from `JWT_SECRET`, `DefaultHLSURLTTL = 4h`); never expose an unsigned `?u=`
  proxy.
- **Live TV**: Bundle catalogue cards with a `tv:` ID carry `Live` + `Provider` in the signed addon token and never
  touch TMDB: `/api/addons/{token}` answers `live:true`, the SPA plays `/live/:token` from `/api/addons/{token}/sources`
  + `/api/stream/live/{token}/play`, backed by sidecar `POST /live/streams`.
- **Routes & Nginx**: Keep doubled `/api/media/media/{mediaID}` (and `/sources/stream`) aligned across `router.go`,
  `frontend/src/api/`, and `frontend/nginx.conf`. In `nginx.conf`, include `nginx-security-headers.conf` in **every**
  `location`, keep the `no_query` access log (links carry tokens), keep bare
  `proxy_pass http://app_backend` + `proxy_buffering off` on `/sources/stream`, and keep
  `application/x-ndjson` out of `gzip_types`.
- **Player**: Keep **ArtPlayer** with audio/subtitle/delay controls inside `TrackPanel` (no external HTML selects).
- **Internationalization**: The interface ships eight languages. Put every user-facing string in
  `frontend/src/i18n/locales/` (Turkish is the source of truth); see `docs/i18n.md`.

## Database & CI

- **SQLite**: WAL, `_foreign_keys=ON`, 6-conn pool (`geekmovie.db` default, overridable via `DATABASE_URL`), embedded
  migrations `001`–`028` auto-run on boot (`legacy:` IDs are intentional), after a `VACUUM INTO` copy to
  `snapshots/` beside the database (newest three kept).
- **CI gates** (`ci.yml`, SHA-pinned actions, `persist-credentials: false`, `ubuntu-latest`): Go 1.26 `CGO_ENABLED=1`
  (`gofmt -l`, `go vet`, `go build`, `go test -race -coverpkg=./...` >=75%, `golangci-lint`); Sidecar Node 24 offline
  checks; Frontend Node 20 (`eslint --max-warnings 0`, `tsc --noEmit`, Vitest, `npm run build`); Docker builds for all
  3 images (`supply-chain` advisory).
- **Secrets**: Never read, print, commit, or touch `.env`, `.env.bak`, or `docker-compose*.bak`; rotate `JWT_SECRET`
  via `make jwt-secret`.
