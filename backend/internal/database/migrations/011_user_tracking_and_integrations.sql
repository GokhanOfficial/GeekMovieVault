-- 011_user_tracking_and_integrations.sql — watch progress, user lists
-- (watchlist, watched, local & synced collections), and per-user external
-- tracker integrations (Trakt, SIMKL, MDBList).
--
-- Legacy pre-Go databases may contain an incompatible `watch_progress` table
-- with integer media_ids and `season_number` / `last_watched_at` columns.
-- Drop it before creating the canonical TMDB table.
DROP TABLE IF EXISTS watch_progress;

CREATE TABLE watch_progress (
    user_id          INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    media_id         TEXT    NOT NULL,
    media_type       TEXT    NOT NULL,
    season           INTEGER NOT NULL DEFAULT 0,
    episode          INTEGER NOT NULL DEFAULT 0,
    position_seconds REAL    NOT NULL DEFAULT 0,
    duration_seconds REAL    NOT NULL DEFAULT 0,
    completed        INTEGER NOT NULL DEFAULT 0,
    title            TEXT    NOT NULL DEFAULT '',
    poster           TEXT    NOT NULL DEFAULT '',
    backdrop         TEXT    NOT NULL DEFAULT '',
    updated_at       DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, media_id, season, episode)
);

CREATE INDEX IF NOT EXISTS idx_watch_progress_user_updated
    ON watch_progress (user_id, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_watch_progress_user_media
    ON watch_progress (user_id, media_id);

CREATE TABLE IF NOT EXISTS user_lists (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    slug        TEXT    NOT NULL,
    name        TEXT    NOT NULL,
    kind        TEXT    NOT NULL,
    source      TEXT    NOT NULL DEFAULT 'local',
    external_id TEXT    NOT NULL DEFAULT '',
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (user_id, source, slug)
);

CREATE INDEX IF NOT EXISTS idx_user_lists_user
    ON user_lists (user_id, source, kind);

CREATE TABLE IF NOT EXISTS user_list_items (
    list_id      INTEGER NOT NULL REFERENCES user_lists(id) ON DELETE CASCADE,
    media_id     TEXT    NOT NULL,
    media_type   TEXT    NOT NULL,
    imdb_id      TEXT    NOT NULL DEFAULT '',
    tmdb_id      INTEGER NOT NULL DEFAULT 0,
    title        TEXT    NOT NULL DEFAULT '',
    poster       TEXT    NOT NULL DEFAULT '',
    year         TEXT    NOT NULL DEFAULT '',
    vote_average REAL    NOT NULL DEFAULT 0,
    added_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (list_id, media_id)
);

CREATE INDEX IF NOT EXISTS idx_user_list_items_list_added
    ON user_list_items (list_id, added_at DESC);

CREATE INDEX IF NOT EXISTS idx_user_list_items_media
    ON user_list_items (media_id);

CREATE TABLE IF NOT EXISTS user_integrations (
    user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider      TEXT    NOT NULL,
    api_key       TEXT    NOT NULL DEFAULT '',
    api_secret    TEXT    NOT NULL DEFAULT '',
    access_token  TEXT    NOT NULL DEFAULT '',
    refresh_token TEXT    NOT NULL DEFAULT '',
    username      TEXT    NOT NULL DEFAULT '',
    enabled       INTEGER NOT NULL DEFAULT 1,
    last_sync_at  DATETIME,
    last_error    TEXT    NOT NULL DEFAULT '',
    updated_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, provider)
);
