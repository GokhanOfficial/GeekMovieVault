-- A vault that began on the original Python schema has users.created_at with no
-- DEFAULT (the Go 001 migration skips an existing table), so every account the Go
-- server created there was stored with created_at NULL. Reading users into a
-- time.Time then fails, and one such row made the whole admin user list a 500.
-- The inserts now write the timestamp; this repairs the rows already written.
-- The real creation time is unknown, so the repair records when it was noticed.
UPDATE users SET created_at = CURRENT_TIMESTAMP WHERE created_at IS NULL;
