CREATE INDEX idx_outbox_account ON sync_outbox(user_id, provider, state, id);

-- Pending writes must never follow the user to a different remote account.
CREATE TRIGGER clear_push_state AFTER DELETE ON user_integrations
BEGIN
    DELETE FROM sync_outbox WHERE user_id = OLD.user_id AND provider = OLD.provider;
    UPDATE watched_items SET sources = sources & ~CASE OLD.provider WHEN 'trakt' THEN 2 WHEN 'simkl' THEN 4 ELSE 0 END
    WHERE user_id = OLD.user_id AND OLD.provider IN ('trakt', 'simkl');
END;

-- Even a show with no mapped episodes may have SIMKL history.
CREATE TABLE simkl_history_titles (
    user_id INTEGER NOT NULL,
    provider TEXT NOT NULL DEFAULT 'simkl' CHECK (provider='simkl'),
    media_id TEXT NOT NULL,
    PRIMARY KEY (user_id, media_id),
    FOREIGN KEY (user_id, provider) REFERENCES user_integrations(user_id, provider) ON DELETE CASCADE
);
