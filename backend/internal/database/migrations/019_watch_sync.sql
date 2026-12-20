CREATE TABLE watched_items (
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  media_id    TEXT    NOT NULL,          -- CanonicalMediaID (movie:/tv:/anime: ...)
  season      INTEGER NOT NULL DEFAULT 0,
  episode     INTEGER NOT NULL DEFAULT 0,
  watched_at  TEXT    NOT NULL,          -- UTC RFC3339; 1970-01-01T00:00:01Z = bilinmiyor
  sources     INTEGER NOT NULL DEFAULT 0,-- bit maskesi: 1=local 2=trakt 4=simkl 8=mdblist
  deleted_at  TEXT,                      -- açık "izlenmedi" → tombstone
  updated_at  TEXT    NOT NULL,
  PRIMARY KEY (user_id, media_id, season, episode)
);
CREATE INDEX idx_watched_items_user_recent ON watched_items(user_id, media_id, watched_at);

CREATE TABLE integration_sync_state (
  user_id INTEGER NOT NULL, provider TEXT NOT NULL,
  activities_json TEXT,              -- son başarılı last_activities / activities anlık görüntüsü
  last_full_sync_at TEXT, last_checked_at TEXT, last_user_active_at TEXT,
  last_result_json TEXT,             -- {pulled, pushed, unmatched, duration_ms}
  quota_limit INTEGER, quota_remaining INTEGER, quota_reset_at TEXT,
  account_tier TEXT, limits_json TEXT,
  PRIMARY KEY (user_id, provider)
);

CREATE TABLE sync_outbox (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL, provider TEXT NOT NULL,
  op TEXT NOT NULL,                  -- history_add|history_remove|watchlist_add|watchlist_remove
  payload_json TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at TEXT NOT NULL, last_error TEXT,
  state TEXT NOT NULL DEFAULT 'pending', -- pending|dead
  created_at TEXT NOT NULL
);
CREATE INDEX idx_sync_outbox_due ON sync_outbox(state, next_attempt_at);

CREATE TABLE sync_unmatched (
  user_id INTEGER NOT NULL, provider TEXT NOT NULL,
  remote_key TEXT NOT NULL,          -- ör. simkl:12345:s1e3
  title TEXT, reason TEXT, seen_at TEXT NOT NULL,
  PRIMARY KEY (user_id, provider, remote_key)
);

-- Both legacy sources may contain the same movie.
WITH history AS (
    SELECT user_id, media_id, season, episode, strftime('%Y-%m-%dT%H:%M:%SZ', updated_at) AS stamp
    FROM watch_progress WHERE completed = 1 AND (media_type = 'movie' OR episode > 0)
    UNION ALL
    SELECT l.user_id, i.media_id, 0, 0, strftime('%Y-%m-%dT%H:%M:%SZ', i.added_at)
    FROM user_lists l JOIN user_list_items i ON i.list_id = l.id
    WHERE l.source = 'local' AND l.slug = 'watched' AND i.media_type = 'movie'
)
INSERT INTO watched_items(user_id, media_id, season, episode, watched_at, sources, updated_at)
SELECT user_id, media_id, season, episode,
       COALESCE(MIN(stamp) FILTER (WHERE stamp >= '2000'), MIN(stamp), '1970-01-01T00:00:01Z'),
       1, COALESCE(MAX(stamp), '1970-01-01T00:00:01Z')
FROM history GROUP BY user_id, media_id, season, episode;

-- Repair missing movie memberships from completed progress.
INSERT OR IGNORE INTO user_lists(user_id, slug, name, kind)
SELECT DISTINCT user_id, 'watched', 'İzlenenler', 'watched'
FROM watch_progress WHERE completed = 1 AND media_type = 'movie';

INSERT OR IGNORE INTO user_list_items(list_id, media_id, media_type, title, poster, added_at)
SELECT l.id, p.media_id, p.media_type, p.title, p.poster, p.updated_at
FROM watch_progress p JOIN user_lists l ON l.user_id = p.user_id
WHERE l.source = 'local' AND l.slug = 'watched' AND p.completed = 1 AND p.media_type = 'movie';
