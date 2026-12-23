# Security Policy

## Reporting a Vulnerability

If you discover a security vulnerability in GeekMovieVault (such as an SSRF bypass, authentication flaw, session issue, XSS/CSP weakness, or sidecar containment break), **please do not open a public GitHub issue**.

Instead, use GitHub's **Private Vulnerability Reporting** under the repository's **Security -> Advisories** tab to submit a confidential report with:

- A clear description of the issue and potential impact.
- Reproduction steps or a minimal proof of concept.
- Affected components (`backend`, `sidecar`, `frontend`, or `nginx`).

## Security Model Summary

GeekMovieVault is designed for self-hosted deployments with defence in depth:

- **Authentication & Authorization**: Ory Kratos is the only identity and session system; the API accepts only sessions that Kratos reports as active, and new accounts wait for approval. `/admin` fails closed without `metadata_public.role` or a verified address in `ADMIN_EMAILS`, and `Origin` is verified on every cookie-authenticated mutation. The Kratos admin API is never proxied or published.
- **Process Isolation**: Operator-configured extensions run inside a separate internal-only Node.js sidecar container (`uid 10002`, `cap_drop: ALL`, `no-new-privileges`, no access to secrets or SQLite). Node's Permission Model denies child processes, workers, native add-ons and files outside the registry, any of which would get around the SSRF guard; the sidecar refuses to start without it.
- **SSRF Protection**: Outbound requests are checked in both Go (`ValidateMediaURL` + redirect guards) and the Node sidecar (3-layer `fetch` + `dns.lookup` + `net.Socket.connect` guard), blocking loopback, RFC1918, link-local, CGNAT, and metadata endpoints.
- **Signed Streaming**: HLS playlists are rewritten into short-lived HMAC-SHA256 signed URLs derived from `JWT_SECRET`; unsigned proxy endpoints are never exposed. A shared playback link opens one film or episode, for 24 hours. Nginx never logs query strings.
- **Stored Credentials**: Tracker tokens are encrypted with AES-256-GCM under `INTEGRATIONS_ENC_KEY`, when it is set.
- **Integrity Gate**: Extension bundles added via the admin panel are pinned by SHA-256 on first sync; unexpected changes are refused until explicitly reviewed and approved by an admin.
