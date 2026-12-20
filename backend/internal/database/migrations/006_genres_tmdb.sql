-- Migration 006: retarget the genre dictionary at TMDB.
--
-- 003_genres.sql seeded `upstream_id` with the old panel's genre ids and added a
-- `probe_state` column, because that panel answered HTTP 200 with an empty list
-- for a genre it did not serve — so an id could only be classified by probing it
-- and remembering the answer.
--
-- TMDB is different in a way that removes two concepts at once:
--   * its genre lists are fixed and documented, so a genre is never "possibly
--     unsupported"; there is nothing to probe and nothing to remember;
--   * it numbers movie and TV genres in SEPARATE id spaces. "action" is 28 for
--     films but 10759 for series, while "comedy" is 35 in both. One column cannot
--     hold that, so `upstream_id` becomes `movie_id` and a nullable `tv_id` joins
--     it. A filtered browse picks the column that matches the media type it was
--     asked for, and a genre with no id in that space is rejected with a 400 that
--     says so rather than quietly returning everything.
--
-- This file SUPERSEDES two things in 003 and says so rather than editing it:
--   * the `documentary` id-repair UPDATE at the bottom of 003 — 99 already is
--     TMDB's documentary id, so the value it repairs to is the right one and
--     nothing further is needed;
--   * both probe columns. `probe_state` and its CHECK constraint are dropped;
--     `enabled` and `sort_order` are UI state and are preserved exactly.
--
-- The `korean` row is deleted: 10769 is not a TMDB genre id, and "Korean" is not
-- a genre there at all — it is a language filter (with_original_language=ko),
-- which the home page's korean_series shelf now expresses directly. Keeping the
-- row would leave a category in the menu that 400s on every click.
--
-- SQLite needs a table rebuild to drop a column with a CHECK constraint attached,
-- so the table is recreated. Re-running against an already-migrated database
-- fails loudly at CREATE TABLE, which is the intended behaviour.

CREATE TABLE genres_new (
    key          TEXT    PRIMARY KEY,
    movie_id     INTEGER NOT NULL UNIQUE,
    tv_id        INTEGER,
    label_tr     TEXT    NOT NULL,
    icon         TEXT    NOT NULL DEFAULT 'film',
    group_name   TEXT    NOT NULL DEFAULT 'diger',
    sort_order   INTEGER NOT NULL DEFAULT 0,
    enabled      INTEGER NOT NULL DEFAULT 1,
    updated_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- The ids below are TMDB's own, from /genre/movie/list and /genre/tv/list. A NULL
-- tv_id means the genre exists only in the movie space, and asking for it on a
-- series is a 400 with a message saying exactly that.
--
-- label/icon/group/sort/enabled/updated_at are carried over from the existing row
-- so an operator's UI choices survive the migration. movie_id comes from the
-- TMDB mapping rather than from upstream_id, because the old seed was copied from
-- TMDB's MOVIE list and is therefore right for every movie-only key but wrong for
-- the ones whose two spaces differ.
INSERT INTO genres_new (key, movie_id, tv_id, label_tr, icon, group_name, sort_order, enabled, updated_at)
SELECT
    g.key,
    CASE g.key
        WHEN 'action'      THEN 28
        WHEN 'comedy'      THEN 35
        WHEN 'drama'       THEN 18
        WHEN 'scifi'       THEN 878
        WHEN 'crime'       THEN 80
        WHEN 'mystery'     THEN 9648
        WHEN 'thriller'    THEN 53
        WHEN 'horror'      THEN 27
        WHEN 'romance'     THEN 10749
        WHEN 'animation'   THEN 16
        WHEN 'adventure'   THEN 12
        WHEN 'fantasy'     THEN 14
        WHEN 'family'      THEN 10751
        WHEN 'documentary' THEN 99
        WHEN 'history'     THEN 36
        WHEN 'war'         THEN 10752
        WHEN 'music'       THEN 10402
        WHEN 'western'     THEN 37
        WHEN 'tv_movie'    THEN 10770
        -- Any row an operator added by hand keeps the id it was given, so a
        -- custom category is not silently dropped by this migration.
        ELSE g.upstream_id
    END,
    CASE g.key
        WHEN 'action'      THEN 10759  -- Action & Adventure
        WHEN 'comedy'      THEN 35
        WHEN 'drama'       THEN 18
        WHEN 'scifi'       THEN 10765  -- Sci-Fi & Fantasy
        WHEN 'crime'       THEN 80
        WHEN 'mystery'     THEN 9648
        WHEN 'animation'   THEN 16
        WHEN 'family'      THEN 10751
        WHEN 'documentary' THEN 99
        WHEN 'western'     THEN 37
        -- Movie-only in TMDB's TV list: thriller, horror, romance, adventure,
        -- fantasy, history, war, music, tv_movie. NULL is the honest value.
        ELSE NULL
    END,
    COALESCE(g.label_tr, g.key),
    COALESCE(g.icon, 'film'),
    COALESCE(g.group_name, 'diger'),
    COALESCE(g.sort_order, 0),
    COALESCE(g.enabled, 1),
    COALESCE(g.updated_at, CURRENT_TIMESTAMP)
FROM genres g
WHERE g.key <> 'korean';

DROP TABLE genres;
ALTER TABLE genres_new RENAME TO genres;

CREATE INDEX IF NOT EXISTS idx_genres_enabled_sort
    ON genres(enabled, sort_order);

-- idx_genres_probe is gone with the column it indexed.
