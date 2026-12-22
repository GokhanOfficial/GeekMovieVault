# Architecture & Security Model

GeekMovieVault splits catalogue/API logic, media playback UI, and third-party extension execution into three isolated containers.

## Service Boundaries

```mermaid
flowchart TB
    Client["Browser (SPA + ArtPlayer)"] --> Nginx["frontend (Nginx)"]
    Nginx -->|/api/*| API["app (Go 1.26 + ffmpeg + SQLite WAL)"]
    API -->|HTTP internal :8090| Sidecar["provider (Node 24 + cheerio)"]
    API -->|HTTPS| TMDB["TMDB / Trakt / SIMKL / MDBList / Skip APIs"]
    API -->|HTTPS| OIDC["OIDC Provider"]
    Sidecar -->|SSRF-Guarded HTTPS| Extensions["Operator-Configured Manifests & Addons"]
```

### 1. `frontend` (Nginx + React 18 SPA)

- Serves static Vite assets with strict security headers (`frontend/nginx-security-headers.conf`) included in every `location` block.
- Proxies `/api/*` to `app:8080`, disabling buffering (`proxy_buffering off`) and gzip on `/sources/stream` so progressive NDJSON events reach the browser immediately.
- Enforces optional host guarding via `APP_SERVER_NAMES`.
- Uses **ArtPlayer** with lazy-loaded `hls.js` and keeps all audio/subtitle/delay controls inside `TrackPanel`.

### 2. `app` (Go API, SQLite WAL, `ffmpeg`)

- Runs unprivileged (`10001:10001`) with `read_only: true`, `cap_drop: ALL`, `no-new-privileges:true`, and a 40-second grace period so SQLite WAL checkpoints cleanly on shutdown.
- Manages TMDB catalog browsing, user library, playback continuity, Trakt/SIMKL/MDBList sync, intro/outro skip segments, manifest storage, and EWMA provider scoring.
- **Signed HLS Proxy (`/api/stream/hls`)**: Every variant playlist, audio track, and media segment inside an upstream M3U8 is rewritten to an HMAC-SHA256 signed same-origin URL (`JWT_SECRET`-derived key, 4h default TTL). Upstream `Referer`/`Cookie` headers are replayed strictly toward hosts named by that provider's manifest.
- **Pure-Remux Engine**: Uses `ffmpeg -c copy` (no transcoding) for MKV/dual-audio-to-HLS playback and streaming HLS-to-MKV downloads.

### 3. `provider` (Isolated Node 24 Sidecar)

- Runs unprivileged (`10002:10002`) on Docker's internal network only (no published port), with no access to `geekmovie.db`, `JWT_SECRET`, or OIDC/OAuth tokens.
- Starts with an empty registry until the Go API pushes enabled operator-configured manifests via `POST /registry/sync`.
- Builds each sync into an immutable `/app/registry/gen-<n>` directory, pins bundle SHA-256 digests on first load, and swaps the in-memory registry pointer atomically.

## Catalogue language

Send `X-UI-Language` with `tr`, `en`, `de`, `fr`, `es`, `pt-BR`, `it` or `ru` on catalogue and library reads.
Missing and unsupported values select Turkish. Localized responses include `Vary: X-UI-Language` and keep the same JSON fields.
Language-specific caches hold catalogue text and artwork. Saved lists and progress use a short lookup on a cache miss
and retain stored values if it fails. Favourites can fall back to another cached language because they store only IDs.
Tracker updates, add-on matching and stream resolution remain independent of the display language.

## Defence in Depth

| Threat | Mitigation |
|---|---|
| SSRF via manifest or stream URLs | Go `ValidateMediaURL` + redirect guards AND Node sidecar 3-layer guard (`fetch` redirect loop, `dns.lookup`, `net.Socket.connect`) blocking loopback, RFC1918, link-local, unique-local, CGNAT, and cloud metadata IPs. |
| Untrusted extension code tampering | SHA-256 hash pinning per bundle; unexpected hash changes refuse to load until explicitly approved in `/admin/manifests`. |
| Extension compromise / memory leak | Separate container, UID (`10002`), memory/CPU/PID cgroups, zero secrets, and zero database access. |
| Unauthorized admin mutations | Fail-closed `ADMIN_EMAILS`/`ADMIN_SUBS` gate, dynamic `is_admin` from OIDC session, `Origin` header check against `OIDC_REDIRECT_URI` host, and self-demotion guard. |
| Weak or leaked secrets | Boot fails fast if `JWT_SECRET` is under 32 characters or matches known example strings; rotate anytime with `make jwt-secret`. |
