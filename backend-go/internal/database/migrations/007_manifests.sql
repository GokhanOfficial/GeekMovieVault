-- Migration 007: manifests — the panel-managed provider and catalogue source.
--
-- Until now neither half of the media source was editable at runtime: the
-- provider set was fixed at build time and the catalogue was TMDB alone. These
-- tables are what the admin panel reads and writes from here on: a list of
-- Stremio-style manifest URLs, the providers and catalogues each one declares,
-- and the two side tables the scheduler and the catalogue resolver need.
--
-- Why capabilities are three columns and not one `kind`: manifests come in
-- different combinations:
--   * Standard Stremio catalog addon: resources[catalog, meta] and catalogs[];
--     no stream resource.
--   * Stream/scraper manifest: resources[stream, subtitles] and/or a scrapers[]
--     array of bundle entries.
--   * Hybrid manifest: BOTH scrapers[] AND bundle-scoped catalogs[] at once.
-- A single `kind` value would be inaccurate for hybrid manifests, so the three
-- facts are stored independently, each derived from what the manifest declares.
--
-- There is deliberately no denormalised provider-count column. The count is
-- len(manifest_providers) for that manifest, so it stays true after a sync drops
-- a scraper; a stored count needs a writer to be kept honest and one missed
-- UPDATE is enough for the panel to report a number the pool does not have.
--
-- Every timestamp column is written by internal/manifests in UTC. SQLite
-- compares DATETIME values as text, so two rows recorded from different UTC
-- offsets would sort wrongly and idx_manifests_due — which the scheduler walks
-- in order — would hand out manifests in an order nobody chose.
--
-- Re-applying this file by hand is a no-op: every statement is IF NOT EXISTS or
-- INSERT OR IGNORE. That is safe here because nothing below alters an existing
-- column; a future migration that has to change one gets its own file (006 is
-- the precedent, and it recreates the table precisely because it must).

CREATE TABLE IF NOT EXISTS manifests (
    id                   INTEGER PRIMARY KEY,
    url                  TEXT    NOT NULL UNIQUE,
    label                TEXT    NOT NULL DEFAULT '',
    enabled              INTEGER NOT NULL DEFAULT 1,
    sort_order           INTEGER NOT NULL DEFAULT 0,
    -- What the manifest declared on its last successful sync. Derived from the
    -- parsed result, not from the raw body, so a manifest whose only scrapers
    -- were IPTV channels reports has_scrapers = 0: from this vault's side there
    -- is nothing in it to run.
    has_catalogs         INTEGER NOT NULL DEFAULT 0,
    has_scrapers         INTEGER NOT NULL DEFAULT 0,
    has_http_streams     INTEGER NOT NULL DEFAULT 0,
    etag                 TEXT    NOT NULL DEFAULT '',
    last_sha256          TEXT    NOT NULL DEFAULT '',
    last_checked_at      DATETIME,
    last_ok_at           DATETIME,
    last_error           TEXT    NOT NULL DEFAULT '',
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    next_check_at        DATETIME
);

-- One bundle a manifest points at. `filename` is stored exactly as the manifest
-- spells it, never rebuilt from provider_id: a provider may declare a nested
-- path such as "providers/live/channels.js", so an id-derived path would 404.
CREATE TABLE IF NOT EXISTS manifest_providers (
    manifest_id  INTEGER NOT NULL REFERENCES manifests(id) ON DELETE CASCADE,
    provider_id  TEXT    NOT NULL,
    name         TEXT    NOT NULL DEFAULT '',
    filename     TEXT    NOT NULL,
    -- JSON arrays, spelled the way this vault spells them: categories are the
    -- sidecar's pools (movie | series | anime); formats are the manifest's own
    -- vocabulary, kept as declared because the panel shows them.
    categories   TEXT    NOT NULL DEFAULT '[]',
    formats      TEXT    NOT NULL DEFAULT '[]',
    -- Measured by the sidecar when it loads the bundle, then reported back. Empty
    -- until that has happened once.
    sha256       TEXT    NOT NULL DEFAULT '',
    size_bytes   INTEGER NOT NULL DEFAULT 0,
    hooks        TEXT    NOT NULL DEFAULT '[]',
    loaded       INTEGER NOT NULL DEFAULT 0,
    load_error   TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (manifest_id, provider_id)
);

-- One catalogue row. `type` is normalised to THIS project's media type spelling
-- (movie | serie | anime), because a catalogue's media id is "tmdb:serie:1396"
-- and catalog.ParseID rejects the manifest's own "series" spelling.
--
-- `via` says who can serve the rows: "http" for a catalogue on the standard
-- Stremio route (the Go side fetches {base}/catalog/... directly), "bundle" for
-- one declared inside a scraper, which only that bundle can answer.
--
-- extra_json keeps the manifest's extra[] array verbatim: paging support differs
-- per catalogue (search vs skip vs genre, with per-catalogue options), and
-- without it page 2 would be page 1.
CREATE TABLE IF NOT EXISTS manifest_catalogs (
    manifest_id INTEGER NOT NULL REFERENCES manifests(id) ON DELETE CASCADE,
    catalog_id  TEXT    NOT NULL,
    type        TEXT    NOT NULL,
    name        TEXT    NOT NULL DEFAULT '',
    via         TEXT    NOT NULL,
    extra_json  TEXT    NOT NULL DEFAULT '[]',
    enabled     INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (manifest_id, catalog_id, type)
);

-- Per-provider track record, so the fan-out can order providers by measured
-- behaviour instead of the arbitrary order a manifest lists them in. The key is
-- "<manifest_id>-<provider_id>" and the media type is part of it: two pools are
-- fetched separately and one provider can be fast for films and useless for
-- series.
CREATE TABLE IF NOT EXISTS provider_stats (
    provider_key    TEXT    NOT NULL,
    media_type      TEXT    NOT NULL,
    attempts        INTEGER NOT NULL DEFAULT 0,
    successes       INTEGER NOT NULL DEFAULT 0,
    failures        INTEGER NOT NULL DEFAULT 0,
    last_error      TEXT    NOT NULL DEFAULT '',
    p50_ms          INTEGER NOT NULL DEFAULT 0,
    samples         TEXT    NOT NULL DEFAULT '[]',
    last_success_at DATETIME,
    last_used_at    DATETIME,
    PRIMARY KEY (provider_key, media_type)
);

-- Addon catalogues hand out their own ids ("tt0133093",
-- "provider-a:movie:sample-title"), not TMDB ones, so a click has to resolve
-- one to the other. The empty media_id is meaningful: it records that the
-- lookup ran and found nothing, which is what stops a miss from re-running on
-- every render (a negative entry, written on demand by the catalogue task).
CREATE TABLE IF NOT EXISTS media_aliases (
    external_id TEXT PRIMARY KEY,
    media_id    TEXT NOT NULL DEFAULT '',
    resolved_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_manifest_providers_manifest
    ON manifest_providers(manifest_id);
CREATE INDEX IF NOT EXISTS idx_manifest_catalogs_manifest
    ON manifest_catalogs(manifest_id);
CREATE INDEX IF NOT EXISTS idx_manifests_due
    ON manifests(enabled, next_check_at);

-- Manifests are NOT seeded in code: operators add the addons and extensions
-- they want manually from the admin panel, so a fresh install starts empty.
--
-- provider_stats and media_aliases also start empty. Provider prior ranks are
-- inserted with INSERT OR IGNORE when a manifest's providers are synced, and
-- media_aliases are written on demand the first time an addon card is clicked.
