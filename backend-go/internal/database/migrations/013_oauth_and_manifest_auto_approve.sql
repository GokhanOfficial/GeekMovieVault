-- Migration 013: OAuth2 redirect_uri persistence for automatic token refresh
-- and per-manifest opt-in auto-approval for rolling-branch manifests (e.g. repo/main).

ALTER TABLE user_integrations ADD COLUMN redirect_uri TEXT NOT NULL DEFAULT '';
ALTER TABLE user_integrations ADD COLUMN token_expires_at DATETIME;
ALTER TABLE manifests ADD COLUMN auto_approve_hashes BOOLEAN NOT NULL DEFAULT 0;
