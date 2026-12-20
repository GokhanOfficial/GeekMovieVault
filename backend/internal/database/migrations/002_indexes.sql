-- Migration 002: indexes for the append-only analytics tables.
--
-- 001_initial.sql created page_visits and download_logs with no indexes at all.
-- Both tables are only ever queried with a WHERE clause on user_id (and, for
-- page_visits, also media_id), so every one of those queries degraded into a
-- full table scan:
--   * handler/admin.go aggregates download_logs + page_visits per user for the
--     admin overview, i.e. two full scans per rendered user row;
--   * handler/stream.go looks up an open download session
--     (user_id, media_id, media_type, started_at >= ?) on *every* stream
--     request, i.e. a full scan per video segment (seeks emit many requests).
--
-- All statements are IF NOT EXISTS so re-running the migration is safe.

CREATE INDEX IF NOT EXISTS idx_page_visits_user_visited
    ON page_visits(user_id, visited_at DESC);

CREATE INDEX IF NOT EXISTS idx_page_visits_media
    ON page_visits(media_id, media_type);

CREATE INDEX IF NOT EXISTS idx_download_logs_user
    ON download_logs(user_id, started_at DESC);

-- Serves the "is there an open download session for this file?" lookup that
-- handler/stream.go performs on every stream request.
CREATE INDEX IF NOT EXISTS idx_download_logs_dedup
    ON download_logs(user_id, media_id, media_type, started_at DESC);

-- Note (no change): idx_users_username from 001_initial.sql is redundant —
-- `username TEXT UNIQUE` already creates an implicit index. It is intentionally
-- left in place because dropping it would rewrite the existing schema and the
-- duplicate costs only a few KB on a table with a handful of rows. The UNIQUE
-- constraint is the one the planner must keep using.
