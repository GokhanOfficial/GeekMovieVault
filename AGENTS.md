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

- `backend-go/` — Go 1.26 (`chi/v5`, `sqlx`, CGO SQLite, `ffmpeg`) API, OIDC auth, signed HLS proxy, pure-remux (`cmd/`, `internal/`).
- `sidecar/` — Isolated Node 24 (`cheerio`) internal extension runner `:8090` (`src/`, `CONTRACT.md`, offline `*-check.mjs`).
- `frontend/` — React 18 + Vite + TS + Tailwind + ArtPlayer + lazy `hls.js`, behind Nginx (`nginx*.conf`).
- `docs/` — Architecture, deployment, addon contract, and local development guides.
- `scripts/` & `.github/workflows/` — `go.sh`, `check-reproducible.sh`, `rotate-jwt-secret.sh`; `ci.yml`, `image.yml`.

## Containers & Deployment

- **Prebuilt images**: `ghcr.io/gokhanofficial/geekmovievault-{app,frontend,provider}:latest` built via `.github/workflows/image.yml`.
- **Containers**: `app` runs `10001:10001`, `read_only: true`, `cap_drop: ALL`, `stop_grace_period: 40s` (WAL flush;
  host `./data` must be `10001:10001`). Never set `read_only: true` on `provider` (uid `10002`, internal only; writes
  `/app/config.json` & `/app/registry/gen-<n>`). Keep `app` `depends_on: provider: service_started` (never
  `service_healthy` — API pushes the registry, so waiting deadlocks).
- **Sidecar isolation**: Keep `provider` as a separate container from `app` so operator-loaded JavaScript extensions
  never share filesystem, UID, cgroup, secrets, or SQLite access with the Go API.

## Auth & Security

- **Users**: Standard OIDC (`OIDC_ISSUER`, Auth Code + PKCE S256, `RS256`/`ES256`, lazy discovery); new accounts wait
  in `oidc_accounts` (`approved=0`). Legacy password/2FA routes exist only under `legacyFixture` in tests.
- **Admin**: Decoupled from `users.is_admin` (migration `016` demotes legacy admins). Uses the OIDC user session gated
  by `ADMIN_EMAILS` (case-insensitive comma list) and optional `ADMIN_SUBS` (exact comma list); fails closed when both
  are empty. Dynamic `is_admin` is returned by `/api/auth/session` and `/api/auth/me`, with `Origin` check against
  `OIDC_REDIRECT_URI` host on admin mutations and self-guard against revoking own approval.
- **Config & SSRF**: `config.Validate()` fails fast on weak `JWT_SECRET` (<32 chars), invalid `OIDC_*`, or missing TMDB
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
  `location`, keep bare `proxy_pass http://app_backend` + `proxy_buffering off` on `/sources/stream`, and keep
  `application/x-ndjson` out of `gzip_types`.
- **Player**: Keep **ArtPlayer** with audio/subtitle/delay controls inside `TrackPanel` (no external HTML selects).
- **Internationalization (Planned)**: Keep user-facing strings clean and structured to support upcoming EN/TR
  multilingual UI localization.

## Database & CI

- **SQLite**: WAL, `_foreign_keys=ON`, 6-conn pool (`geekmovie.db` default, overridable via `DATABASE_URL`), embedded
  migrations `001`–`018` auto-run on boot (`legacy:` IDs are intentional).
- **CI gates** (`ci.yml`, SHA-pinned actions, `persist-credentials: false`, `ubuntu-latest`): Go 1.26 `CGO_ENABLED=1`
  (`gofmt -l`, `go vet`, `go build`, `go test -race -coverpkg=./...` >=75%, `golangci-lint`); Sidecar Node 24 offline
  checks; Frontend Node 20 (`eslint --max-warnings 0`, `tsc --noEmit`, Vitest, `npm run build`); Docker builds for all
  3 images (`supply-chain` advisory).
- **Secrets**: Never read, print, commit, or touch `.env`, `.env.bak`, or `docker-compose*.bak`; rotate `JWT_SECRET`
  via `make jwt-secret`.
