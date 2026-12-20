ALTER TABLE watch_progress ADD COLUMN source_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE watch_progress ADD COLUMN source_quality TEXT NOT NULL DEFAULT '';
ALTER TABLE watch_progress ADD COLUMN source_lang TEXT NOT NULL DEFAULT '';
ALTER TABLE watch_progress ADD COLUMN source_updated_at DATETIME;
