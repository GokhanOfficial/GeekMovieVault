-- Migration 012: individual provider toggles and per-provider byte-transfer analytics.
--
-- 1. `manifest_providers.enabled` lets operators disable a single broken or
--    unwanted scraper inside a multi-provider manifest without disabling the
--    entire manifest. Defaults to 1 so every existing provider remains enabled.
-- 2. `provider_usage` accumulates per-provider streamed and downloaded bytes
--    plus play and download counts for the admin panel.

ALTER TABLE manifest_providers ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1;

CREATE TABLE IF NOT EXISTS provider_usage (
    provider_key     TEXT    PRIMARY KEY,
    provider_name    TEXT    NOT NULL DEFAULT '',
    bytes_streamed   INTEGER NOT NULL DEFAULT 0,
    bytes_downloaded INTEGER NOT NULL DEFAULT 0,
    play_count       INTEGER NOT NULL DEFAULT 0,
    download_count   INTEGER NOT NULL DEFAULT 0,
    last_used_at     DATETIME
);
