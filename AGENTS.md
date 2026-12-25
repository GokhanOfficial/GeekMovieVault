# AGENTS.md

GeekMovieVault is a self-hosted movie, series and anime archive. Ory Kratos is its only sign-in system.

Before you change a subject, read its file in `docs/`; the sidecar API is described in `sidecar/CONTRACT.md`.
The code and its comments are the source of truth for structure, so do not describe folders or architecture here.

## Rules

The repository is public. This holds for code, tests, docs, commit messages and pull requests:

- No streaming or piracy site names, hoster or CDN domains, scraper repositories, provider lockfiles or infringing URLs.
- Fixtures use reserved domains (`.example`, `.test`, `.invalid`) and neutral names such as `provider-a` or `addon-1`.
- No personal data, personal domains, server names or runner names.
- Never commit `.env`, `.env.bak`, `docker-compose*.bak`, `docker-compose.override.yml` or `opencode.json`. Never read,
  print or edit `.env` or a backup file; rotate `JWT_SECRET` with `make jwt-secret`.
- Providers are chosen at runtime in `/admin/manifests`. No site-specific priority lists, exclusions or filters in code.

New code that requests an address from a user or a manifest goes through `ValidateMediaURL` (Go) or `fetch-guard.js`
(sidecar).
