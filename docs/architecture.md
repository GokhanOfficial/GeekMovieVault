# Architecture & Security Model

GeekMovieVault splits catalogue/API logic, media playback UI, and third-party extension execution into three isolated containers.

## Service Boundaries

```mermaid
flowchart TB
    Client["Browser (SPA + ArtPlayer)"] --> Nginx["frontend (Nginx)"]
    Nginx -->|/api/*| API["app (Go 1.26 + ffmpeg + SQLite WAL)"]
    API -->|HTTP internal :8090| Sidecar["provider (Node 24 + cheerio)"]
    API -->|HTTPS| TMDB["TMDB / Trakt / SIMKL / MDBList / Skip APIs"]
    API -->|/sessions/whoami| Kratos["Ory Kratos (bundled or central)"]
    Nginx -->|/_auth/ bundled only| Kratos
    Sidecar -->|SSRF-Guarded HTTPS| Extensions["Operator-Configured Manifests & Addons"]
```

### 1. `frontend` (Nginx + React 19 SPA)

- Serves static Vite assets with strict security headers (`frontend/nginx-security-headers.conf`) included in every `location` block.
- Writes an access log without query strings and Referers, because playback links carry their credential in the query.
- Proxies `/api/*` to `app:8080`, disabling buffering (`proxy_buffering off`) and gzip on `/sources/stream` so progressive NDJSON events reach the browser immediately.
- With the bundled Kratos, proxies only its sign-in, sign-out and settings flows under `/_auth/`; with a central one it adds that origin to `connect-src` instead (`docker-entrypoint.d/20-kratos.sh`).
- Enforces optional host guarding via `APP_SERVER_NAMES`.
- Uses **ArtPlayer** with lazy-loaded `hls.js` and keeps all audio/subtitle/delay controls inside `TrackPanel`.

### 2. `app` (Go API, SQLite WAL, `ffmpeg`)

- Runs unprivileged (`10001:10001`) with `read_only: true`, `cap_drop: ALL`, `no-new-privileges:true`, and a 40-second grace period so SQLite WAL checkpoints cleanly on shutdown.
- Manages TMDB catalog browsing, user library, playback continuity, Trakt/SIMKL/MDBList sync, intro/outro skip segments, manifest storage, and EWMA provider scoring.
- **Signed HLS Proxy (`/api/stream/hls`)**: Every variant playlist, audio track, and media segment inside an upstream M3U8 is rewritten to an HMAC-SHA256 signed same-origin URL (`JWT_SECRET`-derived key, 4h default TTL). Upstream `Referer`/`Cookie` headers are replayed strictly toward hosts named by that provider's manifest.
- **Media remuxing** copies video and audio without re-encoding for MKV/dual-audio-to-HLS playback and for HLS downloads as MKV or fragmented MP4. Direct files stream unchanged unless the viewer selects an external subtitle.
- **Downloads (`/api/stream/download`)** use a per-download loopback proxy for remuxing. Go fetches the media with the provider's headers and rewrites HLS playlists to local URLs with suitable extensions. FFprobe and FFmpeg receive local URLs, including one for the selected subtitle. The server applies the player's timing offset and embeds that track as a switchable default. If the subtitle is unavailable, the viewer can retry without it.
- The signed-in UI sends `prepare=1` and waits for the first media bytes. Startup errors appear in the UI. On success, the browser redeems a short-lived, single-use `ticket` on the same endpoint to stream the existing transfer. Both steps and external subtitle selection require a session. Shared playback links retain the single-request download for their authorized film or episode.

### 3. `provider` (Isolated Node 24 Sidecar)

- Runs unprivileged (`10002:10002`) on Docker's internal network only (no published port), with no access to `geekmovie.db`, `JWT_SECRET`, session cookies, or OAuth tokens.
- Runs under Node's Permission Model (`--permission`): it can read only its own directory, write only the registry and `config.json`, and start no child process, worker, native add-on or inspector. Extension bundles share the process with the SSRF guard, so any of these would let one leave it. The sidecar checks this at startup and refuses to run otherwise (`src/isolation.js`); bundles cannot load the sidecar's own modules either.
- Starts from its last snapshot, or empty, until the Go API pushes the enabled manifests via `POST /registry/sync`. The API compares the sidecar's `boot_id` every minute and sends a restarted one its host allow-list again; the snapshot does not hold the list because bundles can write to that directory.
- Builds each sync into an immutable `/app/registry/gen-<n>` directory, pins bundle SHA-256 digests on first load, and swaps the in-memory registry pointer atomically.

### 4. `kratos` (optional, profile `standalone`)

- `oryd/kratos:v1.3.1` with SQLite in its own volume, for installations without a central identity server.
- No published port; the admin API listens on `127.0.0.1` inside the container and is reachable only through `docker exec`.

## Identity and sessions

Ory Kratos owns passwords, passkeys, second factors and sessions. The API forwards the visitor's cookies to
`/sessions/whoami`, caches the answer for 20 seconds under the cookie's SHA-256 hash, and maps the identity to a local
user through `kratos_identities`. Playback, HLS, subtitle and add-on tokens are separate credentials signed with keys
derived from `JWT_SECRET`. Setup, account linking and upgrades: [authentication.md](authentication.md).

## Catalogue language

Send `X-UI-Language` with `tr`, `en`, `de`, `fr`, `es`, `pt-BR`, `it` or `ru` on catalogue and library reads.
Missing and unsupported values select Turkish. Localized responses include `Vary: X-UI-Language` and keep the same JSON fields.
Language-specific caches hold catalogue text and artwork. Saved lists and progress use a short lookup on a cache miss
and retain stored values if it fails. Favourites can fall back to another cached language because they store only IDs.
Tracker updates, add-on matching and stream resolution remain independent of the display language.

## Defence in Depth

| Threat | Mitigation |
|---|---|
| SSRF via manifest or stream URLs | Go applies `ValidateMediaURL`, redirect guards and a dialer that checks the resolved address, including for the download proxy. Playback remuxing still lets FFmpeg open connections after the initial URL check. The Node sidecar checks redirects, DNS and socket addresses to block loopback, private, link-local, CGNAT and cloud metadata IPs. |
| Extension code escaping the SSRF guard | Permission Model without child processes, workers, add-ons or WASI; the socket guard vets the address the connection really uses. The Permission Model has no network scope and UDP is not covered, so an egress rule for the container is a sensible second barrier. |
| Leaked playback link | The token names one film or one episode; `/play`, `/direct` and `/download` refuse any other, every other route refuses the token. It lasts 24 hours and stays out of the logs. |
| Stolen database file or backup | Tracker credentials are AES-256-GCM ciphertext under `INTEGRATIONS_ENC_KEY`, bound to their user, provider and column. Only `integrations.Store` reads and writes them. |
| Untrusted extension code tampering | SHA-256 hash pinning per bundle; unexpected hash changes refuse to load until explicitly approved in `/admin/manifests`. |
| Extension compromise / memory leak | Separate container, UID (`10002`), memory/CPU/PID cgroups, zero secrets, and zero database access. |
| Unauthorized admin mutations | Fail-closed gate on `metadata_public.role` or a verified `ADMIN_EMAILS` address, decided from the live Kratos session; `Origin`/`Sec-Fetch-Site` check on every cookie-authenticated mutation; self-revocation guard. |
| Weak or leaked secrets | Boot fails fast if `JWT_SECRET` is under 32 characters or matches known example strings; rotate anytime with `make jwt-secret` (invalidates shared playback links, not sign-ins). |
