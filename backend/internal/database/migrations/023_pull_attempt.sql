-- Failed attempts throttle retries independently of the successful poll cadence.
ALTER TABLE integration_sync_state ADD COLUMN last_attempt_at TEXT;

CREATE INDEX idx_sync_watchlist_title ON sync_watchlist(user_id, media_id);
