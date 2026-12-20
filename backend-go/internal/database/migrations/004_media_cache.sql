-- Migration 004: persistent (L2) media metadata cache.
--
-- The in-process LRU in internal/catalog/cache.go is per-process and per-run:
-- a restart or a second replica loses it, and a favourite whose detail is no
-- longer cached has to be re-fetched from TMDB. This table keeps the small
-- slice of metadata the UI needs (poster/backdrop/title/year/rating/genres) so
-- that:
--   * GET /api/favorites  can render a full grid without any catalogue call;
--   * GET /api/media/browse and /similar can merge a cached row into a live
--     one without a second round-trip;
--   * a media item that has vanished from TMDB still shows a poster in the
--     user's favourites instead of a blank tile.
--
-- Only metadata is stored — never video links. Rows are keyed by
-- (media_id, media_type) so an id reused across types cannot collide.
--
-- Idempotent: IF NOT EXISTS everywhere, no destructive statements.

CREATE TABLE IF NOT EXISTS media_cache (
    media_id       INTEGER NOT NULL,
    media_type     TEXT    NOT NULL,
    title          TEXT    NOT NULL DEFAULT '',
    poster         TEXT    NOT NULL DEFAULT '',
    backdrop       TEXT    NOT NULL DEFAULT '',
    year           TEXT    NOT NULL DEFAULT '',
    vote_average   REAL    NOT NULL DEFAULT 0,
    -- Genre IDs as a compact JSON array, e.g. "[28,878]".
    genre_ids      TEXT    NOT NULL DEFAULT '[]',
    runtime        INTEGER NOT NULL DEFAULT 0,
    first_seen_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_seen_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (media_id, media_type)
);

CREATE INDEX IF NOT EXISTS idx_media_cache_type_seen
    ON media_cache(media_type, last_seen_at DESC);

CREATE INDEX IF NOT EXISTS idx_media_cache_type_year
    ON media_cache(media_type, year);
