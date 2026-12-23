-- No query reads these, and every write had to maintain them. media_cache is looked up by
-- its primary key only, page_visits is only counted, and the last two repeat the index
-- SQLite already keeps for UNIQUE (username) and for the primary key prefix
-- (user_id, media_id).
DROP INDEX IF EXISTS idx_media_cache_type_seen;
DROP INDEX IF EXISTS idx_media_cache_type_year;
DROP INDEX IF EXISTS idx_page_visits_media;
DROP INDEX IF EXISTS idx_users_username;
DROP INDEX IF EXISTS idx_watch_progress_user_media;
