-- Playback can be configured before the viewer chooses an interface language.
ALTER TABLE user_preferences RENAME TO old_user_preferences;
CREATE TABLE user_preferences (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    ui_language TEXT,
    remember_tracks INTEGER NOT NULL DEFAULT 1 CHECK (remember_tracks IN (0, 1)),
    playback TEXT NOT NULL DEFAULT '{}',
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO user_preferences (user_id, ui_language, updated_at)
SELECT user_id, ui_language, updated_at FROM old_user_preferences;
DROP TABLE old_user_preferences;

CREATE TABLE track_choices (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    media_id TEXT NOT NULL,
    choice TEXT NOT NULL,
    updated_ns INTEGER NOT NULL,
    PRIMARY KEY (user_id, media_id)
);
CREATE INDEX track_choices_recent ON track_choices (user_id, updated_ns DESC, media_id);

CREATE TRIGGER limit_track_choices AFTER INSERT ON track_choices
BEGIN
    DELETE FROM track_choices WHERE rowid IN (
        SELECT rowid FROM track_choices WHERE user_id = NEW.user_id
        ORDER BY updated_ns DESC, media_id LIMIT -1 OFFSET 2000
    );
END;
