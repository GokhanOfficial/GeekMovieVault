-- Settings checks have a different cadence from activity polls.
ALTER TABLE integration_sync_state ADD COLUMN settings_checked_at TEXT;

-- SIMKL deletion deltas contain only provider IDs. Keep the last known
-- membership per provider so unrelated local watchlist entries survive.
CREATE TABLE sync_watchlist (
    user_id INTEGER NOT NULL,
    provider TEXT NOT NULL,
    bucket TEXT NOT NULL,
    remote_key TEXT NOT NULL,
    media_id TEXT NOT NULL,
    PRIMARY KEY (user_id, provider, bucket, remote_key),
    FOREIGN KEY (user_id, provider) REFERENCES user_integrations(user_id, provider) ON DELETE CASCADE
);

CREATE TRIGGER clear_pull_state AFTER DELETE ON user_integrations
BEGIN
    DELETE FROM integration_sync_state WHERE user_id = OLD.user_id AND provider = OLD.provider;
    DELETE FROM sync_unmatched WHERE user_id = OLD.user_id AND provider = OLD.provider;
END;
