-- updated_at also changes on pulls, so it cannot identify token issuance.
ALTER TABLE user_integrations ADD COLUMN token_lifetime_seconds INTEGER NOT NULL DEFAULT 0;
