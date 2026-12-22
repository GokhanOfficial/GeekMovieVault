-- Favourites reference users, not cache entries. Keep foreign keys enabled.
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
    language       TEXT    NOT NULL DEFAULT 'tr',
    PRIMARY KEY (media_id, media_type, language)
);

INSERT INTO media_cache_new (media_id, media_type, title, poster, backdrop, year,
                             vote_average, genre_ids, runtime, first_seen_at, last_seen_at, language)
SELECT media_id, media_type, title, poster, backdrop, year,
       vote_average, genre_ids, runtime, first_seen_at, last_seen_at, 'tr'
FROM media_cache;

DROP TABLE media_cache;
ALTER TABLE media_cache_new RENAME TO media_cache;

CREATE INDEX IF NOT EXISTS idx_media_cache_type_seen
    ON media_cache(media_type, last_seen_at DESC);

CREATE INDEX IF NOT EXISTS idx_media_cache_type_year
    ON media_cache(media_type, year);
