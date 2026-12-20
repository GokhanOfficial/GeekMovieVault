-- Migration 014: https artwork, and two genre labels with the wrong spelling.
--
-- 1. ARTWORK. Rows written by the old panel and by client-supplied posters carry
--    http://image.tmdb.org/... (or the protocol-relative form), which an https page
--    reports as mixed content. Every table with an artwork column is fixed:
--    media_cache, watch_progress and user_list_items. `favorites` has none; its
--    tiles are rendered from media_cache.
--
--    Only image.tmdb.org is rewritten, the same rule models.SecureImageURL applies
--    to new writes: that host serves every image over https, while an addon's own
--    http-only CDN would stop loading. The stored host's case is normalised too,
--    because LIKE matches it case-insensitively. Nothing else in a row changes, so
--    updated_at / added_at / last_seen_at ordering is untouched.
--
--    'http://image.tmdb.org/' is 22 characters and '//image.tmdb.org/' is 17, so
--    the path starts at 23 and 18.
--
-- 2. GENRE LABELS. 003 seeded 'Suc' and 'Drama'. They are corrected only where the
--    row still holds exactly the seeded value: label_tr is operator-editable, and a
--    label somebody chose must survive an upgrade.

UPDATE media_cache SET poster = 'https://image.tmdb.org/' || substr(trim(poster), 23)
    WHERE trim(poster) LIKE 'http://image.tmdb.org/%';
UPDATE media_cache SET poster = 'https://image.tmdb.org/' || substr(trim(poster), 18)
    WHERE trim(poster) LIKE '//image.tmdb.org/%';
UPDATE media_cache SET backdrop = 'https://image.tmdb.org/' || substr(trim(backdrop), 23)
    WHERE trim(backdrop) LIKE 'http://image.tmdb.org/%';
UPDATE media_cache SET backdrop = 'https://image.tmdb.org/' || substr(trim(backdrop), 18)
    WHERE trim(backdrop) LIKE '//image.tmdb.org/%';

UPDATE watch_progress SET poster = 'https://image.tmdb.org/' || substr(trim(poster), 23)
    WHERE trim(poster) LIKE 'http://image.tmdb.org/%';
UPDATE watch_progress SET poster = 'https://image.tmdb.org/' || substr(trim(poster), 18)
    WHERE trim(poster) LIKE '//image.tmdb.org/%';
UPDATE watch_progress SET backdrop = 'https://image.tmdb.org/' || substr(trim(backdrop), 23)
    WHERE trim(backdrop) LIKE 'http://image.tmdb.org/%';
UPDATE watch_progress SET backdrop = 'https://image.tmdb.org/' || substr(trim(backdrop), 18)
    WHERE trim(backdrop) LIKE '//image.tmdb.org/%';

UPDATE user_list_items SET poster = 'https://image.tmdb.org/' || substr(trim(poster), 23)
    WHERE trim(poster) LIKE 'http://image.tmdb.org/%';
UPDATE user_list_items SET poster = 'https://image.tmdb.org/' || substr(trim(poster), 18)
    WHERE trim(poster) LIKE '//image.tmdb.org/%';

UPDATE genres SET label_tr = 'Suç', updated_at = CURRENT_TIMESTAMP
    WHERE key = 'crime' AND label_tr = 'Suc';
UPDATE genres SET label_tr = 'Dram', updated_at = CURRENT_TIMESTAMP
    WHERE key = 'drama' AND label_tr = 'Drama';
