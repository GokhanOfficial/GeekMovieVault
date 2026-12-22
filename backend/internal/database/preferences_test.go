package database

import "testing"

func TestPreferencesBackfill(t *testing.T) {
	db := openTestDB(t)
	db.MustExec("CREATE TABLE users(id INTEGER PRIMARY KEY); INSERT INTO users VALUES (1),(2)")
	migration, err := migrationFS.ReadFile("migrations/024_user_preferences.sql")
	if err != nil {
		t.Fatal(err)
	}
	db.MustExec(string(migration))
	db.MustExec("INSERT INTO users VALUES (3)")
	var langs []string
	if err := db.Select(&langs, "SELECT coalesce(ui_language,'') FROM users LEFT JOIN user_preferences ON id=user_id ORDER BY id"); err != nil || len(langs) != 3 || langs[0] != "tr" || langs[1] != "tr" || langs[2] != "" {
		t.Fatalf("languages %v, err %v", langs, err)
	}
	db.MustExec("DELETE FROM users")
	var count int
	if err := db.Get(&count, "SELECT count(*) FROM user_preferences"); err != nil || count != 0 {
		t.Fatalf("remaining preferences %d, err %v", count, err)
	}
}

func TestPlaybackPreferencesUpgrade(t *testing.T) {
	db := openTestDB(t)
	migrateBefore(t, db, "026")
	db.MustExec(`INSERT INTO users (id, username, password_hash) VALUES (1,'user-1','oidc'),(2,'user-2','oidc');
		INSERT INTO user_preferences(user_id, ui_language, updated_at) VALUES (1,'pt-BR','2025-01-02 03:04:05')`)
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.Get(&n, `SELECT count(*) FROM user_preferences WHERE user_id = 1 AND ui_language = 'pt-BR'
		AND updated_at = '2025-01-02 03:04:05' AND remember_tracks = 1 AND playback = '{}'`); err != nil || n != 1 {
		t.Fatalf("preserved rows %d, err %v", n, err)
	}
	db.MustExec(`INSERT INTO user_preferences(user_id) VALUES (2);
		INSERT INTO track_choices VALUES (1,'tmdb:movie:1','{"audio":{"lang":"en","name":""}}',1);
		DELETE FROM users`)
	if err := db.Get(&n, "SELECT (SELECT count(*) FROM user_preferences) + (SELECT count(*) FROM track_choices)"); err != nil || n != 0 {
		t.Fatalf("remaining rows %d, err %v", n, err)
	}
}
