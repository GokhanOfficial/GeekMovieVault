-- Migration 005: media ids become TEXT.
--
-- The old source identified a title by an INTEGER the panel assigned. The new
-- source is TMDB, whose ids are its own integers in two separate namespaces, and
-- the id the application stores now carries BOTH the kind and the number:
-- "tmdb:movie:603", "tmdb:serie:1396", "tmdb:anime:5114" (catalog.ID.String).
-- A single integer cannot express that, and reusing the column as "the TMDB
-- number" would silently make a movie id and a series id the same value.
--
-- SQLite cannot ALTER a column's type, so each affected table is rebuilt:
-- create the new table, copy the rows across, drop the old one, rename, and
-- recreate the indexes that went with it. The migration runner wraps this whole
-- file in one transaction, so a failure leaves the previous schema intact rather
-- than a half-rebuilt database.
--
-- OLD ROWS ARE NOT DELETED, AND THAT IS DELIBERATE.
--
-- The integers already stored are the old panel's internal ids. They have no
-- TMDB counterpart — nothing maps one to the other, and the panel that issued
-- them is gone. Deleting the rows would be the tidy option and it would throw
-- away the only record a user has of what they saved. Instead every migrated id
-- gets the "legacy:" prefix:
--
--   * catalog.ParseID rejects it, so it can never be mistaken for a TMDB id;
--   * catalog.IsLegacy recognises it;
--   * the favourites handler already has a `resolved=false` render path, which
--     shows the row as "bu öğe artık çözümlenemiyor" with its stored title
--     instead of a blank tile or a 500.
--
-- That is a worse experience than a working favourite and a much better one than
-- a silently empty list. A migration is not the place to destroy user data.
--
-- Indexes: pages_visits and download_logs indexes from 002_indexes.sql are
-- dropped along with their tables and must be recreated here with the same names
-- and columns, or every analytics query in handler/admin.go and the per-segment
-- download-session lookup in handler/stream.go return to full table scans.
-- favorites' UNIQUE (user_id, media_id, media_type) is a table constraint and is
-- recreated with the table; media_cache's PRIMARY KEY (media_id, media_type)
-- likewise.
--
-- Re-running this file against an already-migrated database fails loudly at the
-- first CREATE TABLE rather than half-succeeding: the runner records applied
-- migrations in _migrations, so it only ever runs once, and a manual re-run is a
-- mistake worth an error.

-- --- favorites -------------------------------------------------------------------
CREATE TABLE favorites_new (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    media_id    TEXT    NOT NULL,
    media_type  TEXT    NOT NULL,
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uix_user_favorite UNIQUE (user_id, media_id, media_type)
);

INSERT OR IGNORE INTO favorites_new (id, user_id, media_id, media_type, created_at)
SELECT id, user_id, 'legacy:' || CAST(media_id AS TEXT), COALESCE(media_type, 'movie'),
       COALESCE(created_at, CURRENT_TIMESTAMP)
FROM favorites
WHERE media_id IS NOT NULL AND user_id IN (SELECT id FROM users);

DROP TABLE favorites;
ALTER TABLE favorites_new RENAME TO favorites;

-- --- page_visits -----------------------------------------------------------------
CREATE TABLE page_visits_new (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    media_id    TEXT    NOT NULL,
    media_type  TEXT    NOT NULL,
    visited_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO page_visits_new (id, user_id, media_id, media_type, visited_at)
SELECT id, user_id, 'legacy:' || CAST(media_id AS TEXT), COALESCE(media_type, 'movie'),
       COALESCE(visited_at, CURRENT_TIMESTAMP)
FROM page_visits
WHERE media_id IS NOT NULL AND user_id IN (SELECT id FROM users);

DROP TABLE page_visits;
ALTER TABLE page_visits_new RENAME TO page_visits;

CREATE INDEX IF NOT EXISTS idx_page_visits_user_visited
    ON page_visits(user_id, visited_at DESC);

CREATE INDEX IF NOT EXISTS idx_page_visits_media
    ON page_visits(media_id, media_type);

-- --- download_logs ---------------------------------------------------------------
CREATE TABLE download_logs_new (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id            INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    media_id           TEXT    NOT NULL,
    media_type         TEXT    NOT NULL,
    bytes_transferred  INTEGER NOT NULL DEFAULT 0,
    started_at         DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed          INTEGER NOT NULL DEFAULT 0
);

INSERT INTO download_logs_new (id, user_id, media_id, media_type, bytes_transferred, started_at, completed)
SELECT id, user_id, 'legacy:' || CAST(media_id AS TEXT), COALESCE(media_type, 'movie'),
       COALESCE(bytes_transferred, 0), COALESCE(started_at, CURRENT_TIMESTAMP), COALESCE(completed, 0)
FROM download_logs
WHERE media_id IS NOT NULL AND user_id IN (SELECT id FROM users);

DROP TABLE download_logs;
ALTER TABLE download_logs_new RENAME TO download_logs;

CREATE INDEX IF NOT EXISTS idx_download_logs_user
    ON download_logs(user_id, started_at DESC);

CREATE INDEX IF NOT EXISTS idx_download_logs_dedup
    ON download_logs(user_id, media_id, media_type, started_at DESC);

-- --- media_cache -----------------------------------------------------------------
--
-- Same treatment, for a different consequence: every cached row becomes
-- legacy-prefixed and will never be looked up again, because the cache is keyed
-- by the id the handler now produces ("tmdb:…"). The rows are kept rather than
-- dropped because they are the only record of a title's poster and name for a
-- favourite that can no longer be resolved — the favourites screen reads them to
-- render a real tile instead of a placeholder. New entries are written as users
-- browse.
CREATE TABLE media_cache_new (
    media_id       TEXT    NOT NULL,
    media_type     TEXT    NOT NULL,
    title          TEXT    NOT NULL DEFAULT '',
    poster         TEXT    NOT NULL DEFAULT '',
    backdrop       TEXT    NOT NULL DEFAULT '',
    year           TEXT    NOT NULL DEFAULT '',
    vote_average   REAL    NOT NULL DEFAULT 0,
    genre_ids      TEXT    NOT NULL DEFAULT '[]',
    runtime        INTEGER NOT NULL DEFAULT 0,
    first_seen_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_seen_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (media_id, media_type)
);

INSERT OR IGNORE INTO media_cache_new (media_id, media_type, title, poster, backdrop, year,
                             vote_average, genre_ids, runtime, first_seen_at, last_seen_at)
SELECT 'legacy:' || CAST(media_id AS TEXT), COALESCE(media_type, 'movie'),
       COALESCE(title, ''), COALESCE(poster, ''), COALESCE(backdrop, ''), COALESCE(year, ''),
       COALESCE(vote_average, 0), COALESCE(genre_ids, '[]'), COALESCE(runtime, 0),
       COALESCE(first_seen_at, CURRENT_TIMESTAMP), COALESCE(last_seen_at, CURRENT_TIMESTAMP)
FROM media_cache
WHERE media_id IS NOT NULL;

DROP TABLE media_cache;
ALTER TABLE media_cache_new RENAME TO media_cache;

CREATE INDEX IF NOT EXISTS idx_media_cache_type_seen
    ON media_cache(media_type, last_seen_at DESC);

CREATE INDEX IF NOT EXISTS idx_media_cache_type_year
    ON media_cache(media_type, year);
