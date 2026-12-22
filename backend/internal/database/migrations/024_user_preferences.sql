CREATE TABLE user_preferences (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    ui_language TEXT NOT NULL,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Preserve the existing UI for accounts created before language selection.
INSERT INTO user_preferences (user_id, ui_language) SELECT id, 'tr' FROM users;
