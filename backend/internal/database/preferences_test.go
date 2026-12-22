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
