-- Migration 003: genre category dictionary.
--
-- The genre list used to be a hard-coded 10-entry Go map (internal/handler/
-- media.go). Five of those ten (comedy, drama, horror, romance, scifi) were
-- unreachable from the UI because no menu or route ever referenced them, and
-- there was no way to retire a genre the upstream does not actually support.
--
-- 006_genres_tmdb.sql SUPERSEDES this file's id numbering and drops both probe
-- columns; what remains true here is the shape and the `enabled`/`sort_order`
-- UI state. Read 006 before changing an id below.
--
-- This table is the single source of truth for categories:
--   * the 20 rows below are the seed, mirrored from the project's genre
--     dictionary (now internal/catalog/genres.go; it lived in the retired
--     upstream client when this migration was written);
--   * `probe_state` records whether upstream actually serves the genre
--     ('unknown' until probed, 'ok', 'unsupported');
--   * `enabled` lets the UI hide a category without deleting the row, so the
--     probe history is preserved.
--
-- INSERT OR IGNORE means re-running is safe and existing probe_state/enabled
-- values are never overwritten by a redeploy.

CREATE TABLE IF NOT EXISTS genres (
    key          TEXT    PRIMARY KEY,
    upstream_id  INTEGER NOT NULL UNIQUE,
    label_tr     TEXT    NOT NULL,
    icon         TEXT    NOT NULL DEFAULT 'film',
    -- "group" is a reserved word in SQLite, hence group_name.
    group_name   TEXT    NOT NULL DEFAULT 'diger',
    sort_order   INTEGER NOT NULL DEFAULT 0,
    probe_state  TEXT    NOT NULL DEFAULT 'unknown',
    enabled      INTEGER NOT NULL DEFAULT 1,
    updated_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT ck_genres_probe_state CHECK (probe_state IN ('unknown', 'ok', 'unsupported'))
);

CREATE INDEX IF NOT EXISTS idx_genres_enabled_sort
    ON genres(enabled, sort_order);

CREATE INDEX IF NOT EXISTS idx_genres_probe
    ON genres(probe_state);

INSERT OR IGNORE INTO genres (key, upstream_id, label_tr, icon, group_name, sort_order) VALUES
    ('action',       28,   'Aksiyon',       'zap',      'aksiyon',        10),
    ('comedy',       35,   'Komedi',        'smile',    'komedi',         20),
    ('drama',        18,   'Drama',         'theater',  'dram',           30),
    ('scifi',        878,  'Bilim Kurgu',   'rocket',   'bilim_kurgu',    40),
    ('crime',        80,   'Suc',           'gavel',    'dram',           50),
    ('mystery',      9648, 'Gizem',         'search',   'dram',           60),
    ('thriller',     53,   'Gerilim',       'crosshair','korku_gerilim',  70),
    ('horror',       27,   'Korku',         'skull',    'korku_gerilim',  80),
    ('romance',      10749,'Romantik',      'heart',    'komedi',         90),
    ('animation',    16,   'Animasyon',     'sparkles', 'animasyon',      100),
    ('adventure',    12,   'Macera',        'map',      'aksiyon',        110),
    ('fantasy',      14,   'Fantastik',     'wand',     'bilim_kurgu',    120),
    ('family',       10751,'Aile',          'baby',     'animasyon',      130),
    ('korean',       10769,'Kore',          'flame',    'kore',           140),
    ('documentary',  99,   'Belgesel',      'camera',   'belgesel',       150),
    ('history',      36,   'Tarih',         'landmark', 'belgesel',       160),
    ('war',          10752,'Savaş',         'swords',   'belgesel',       170),
    ('music',        10402,'Müzik',         'music',    'diger',          180),
    ('western',      37,   'Batı',          'mountain', 'diger',          190),
    ('tv_movie',     10770,'TV Filmi',      'tv',       'diger',          200);

-- --- Documentary upstream id repair -------------------------------------------------
--
-- `documentary` was seeded above with 99 rather than TMDb's 9644, and every other
-- row still carries the id the seed has always had. The upstream genre route
-- answers HTTP 200 with an empty listing for an id it does not serve, so the two
-- ids are indistinguishable from the response alone — but only one of them is
-- the old upstream's documentary:
--
--     show/9644/movie  -> 200, data: [],  total 0
--     show/99/movie    -> 200, 34 films, 70 series
--
-- An installation that already ran this migration has documentary = 9644 in the
-- table, and INSERT OR IGNORE above leaves it there. The UPDATE below repairs it
-- in place. It is deliberately narrow:
--
--   * it keys on (key, upstream_id) pairs rather than blind-setting every id, so
--     it cannot overwrite a probe_state/enabled pair an operator has set, and it
--     cannot re-activate a category that was retired on purpose;
--   * it runs on every deploy and is a no-op once the ids match, so no bookkeeping
--     is needed to know whether it already ran;
--   * the genre snapshot is fingerprinted over key+id, so the repaired id also
--     invalidates the home-page cache that was assembled with the broken one.
UPDATE genres SET upstream_id = 99 WHERE key = 'documentary' AND upstream_id = 9644;
