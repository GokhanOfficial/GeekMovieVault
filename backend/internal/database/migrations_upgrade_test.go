package database

import (
	"slices"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

// migrateBefore applies and records every migration that sorts before stop, so a
// test can write the rows an older install holds and then let Migrate run the rest.
func migrateBefore(t *testing.T, db *sqlx.DB, stop string) {
	t.Helper()
	if _, err := db.Exec(`CREATE TABLE _migrations (
		name       TEXT PRIMARY KEY,
		applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		t.Fatalf("create _migrations: %v", err)
	}
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	for _, entry := range entries { // ReadDir sorts by name
		if entry.Name() >= stop {
			return
		}
		content, err := migrationFS.ReadFile("migrations/" + entry.Name())
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		if _, err := db.Exec(string(content)); err != nil {
			t.Fatalf("apply %s: %v", entry.Name(), err)
		}
		if _, err := db.Exec("INSERT INTO _migrations (name) VALUES (?)", entry.Name()); err != nil {
			t.Fatalf("record %s: %v", entry.Name(), err)
		}
	}
}

// TestMigrationUpgrades verifies every data-transforming, trigger-adding, or
// constraint-bearing migration against rows created under the preceding schema.
func TestMigrationUpgrades(t *testing.T) {
	t.Run("006_genres_retarget_preserves_operator_choices", func(t *testing.T) {
		db := openTestDB(t)
		migrateBefore(t, db, "006_genres_tmdb.sql")

		if _, err := db.Exec("UPDATE genres SET enabled = 0, sort_order = 99 WHERE key = 'comedy'"); err != nil {
			t.Fatal(err)
		}
		if err := Migrate(db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}

		var enabled, sortOrder, tvID, korean int
		if err := db.Get(&enabled, "SELECT enabled FROM genres WHERE key = 'comedy'"); err != nil {
			t.Fatalf("comedy vanished: %v", err)
		}
		if err := db.Get(&sortOrder, "SELECT sort_order FROM genres WHERE key = 'comedy'"); err != nil {
			t.Fatal(err)
		}
		if enabled != 0 || sortOrder != 99 {
			t.Errorf("comedy enabled/sort_order = %d/%d, want 0/99", enabled, sortOrder)
		}
		if err := db.Get(&tvID, "SELECT tv_id FROM genres WHERE key = 'action'"); err != nil || tvID != 10759 {
			t.Errorf("action tv_id = %d (err=%v), want 10759", tvID, err)
		}
		if err := db.Get(&korean, "SELECT COUNT(*) FROM genres WHERE key = 'korean'"); err != nil || korean != 0 {
			t.Errorf("korean count = %d (err=%v), want 0", korean, err)
		}
	})

	t.Run("014_https_artwork_and_seeded_genre_labels", func(t *testing.T) {
		db := openTestDB(t)
		migrateBefore(t, db, "014_https_artwork_and_genre_labels.sql")

		const (
			insecure = "http://image.tmdb.org/t/p/w500/Ab.jpg"
			relative = "//image.tmdb.org/t/p/w500/Ab.jpg"
			shouting = "HTTP://Image.TMDB.org/t/p/w500/Ab.jpg"
			secure   = "https://image.tmdb.org/t/p/w500/Ab.jpg"
			foreign  = "http://cdn.example/Ab.jpg"
		)
		db.MustExec(`INSERT INTO users (username, password_hash) VALUES ('alice', 'x');
			INSERT INTO user_lists (id, user_id, slug, name, kind) VALUES (1, 1, 'watchlist', 'L', 'watchlist');
			UPDATE genres SET label_tr = 'Polisiye' WHERE key = 'crime';
			UPDATE genres SET label_tr = 'Drama' WHERE key = 'romance';`)

		cases := map[string][2]string{
			"insecure": {insecure, secure},
			"relative": {relative, secure},
			"shouting": {shouting, secure},
			"secure":   {secure, secure},
			"foreign":  {foreign, foreign},
			"empty":    {"", ""},
		}
		for id, c := range cases {
			db.MustExec(`INSERT INTO media_cache (media_id, media_type, poster, backdrop) VALUES (?, 'movie', ?, ?)`, id, c[0], c[0])
			db.MustExec(`INSERT INTO watch_progress (user_id, media_id, media_type, poster, backdrop, updated_at) VALUES (1, ?, 'movie', ?, ?, '2020-01-01 00:00:00')`, id, c[0], c[0])
			db.MustExec(`INSERT INTO user_list_items (list_id, media_id, media_type, poster) VALUES (1, ?, 'movie', ?)`, id, c[0])
		}

		if err := Migrate(db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}

		var columns []struct {
			Table  string `db:"tbl"`
			Column string `db:"col"`
		}
		if err := db.Select(&columns, `
			SELECT m.name AS tbl, c.name AS col
			FROM sqlite_master m, pragma_table_info(m.name) c
			WHERE m.type = 'table' AND c.name IN ('poster', 'backdrop')`); err != nil {
			t.Fatal(err)
		}
		if len(columns) != 5 {
			t.Fatalf("artwork columns = %+v, want 5", columns)
		}
		for _, c := range columns {
			for id, want := range cases {
				var got string
				if err := db.Get(&got, "SELECT "+c.Column+" FROM "+c.Table+" WHERE media_id = ?", id); err != nil {
					t.Fatalf("%s.%s: %v", c.Table, c.Column, err)
				}
				if got != want[1] {
					t.Errorf("%s.%s[%s] = %q, want %q", c.Table, c.Column, id, got, want[1])
				}
			}
		}

		var moved int
		if err := db.Get(&moved, `SELECT COUNT(*) FROM watch_progress WHERE updated_at > '2020-01-02'`); err != nil || moved != 0 {
			t.Errorf("%d watch_progress rows had updated_at bumped (err=%v)", moved, err)
		}
		for key, want := range map[string]string{"crime": "Polisiye", "drama": "Dram", "romance": "Drama"} {
			var got string
			if err := db.Get(&got, `SELECT label_tr FROM genres WHERE key = ?`, key); err != nil || got != want {
				t.Errorf("genre %s label = %q (err=%v), want %q", key, got, err, want)
			}
		}
	})

	t.Run("015_users_created_at_repairs_legacy_nulls", func(t *testing.T) {
		db := openTestDB(t)
		if err := Migrate(db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		for _, stmt := range []string{
			`CREATE TABLE users_legacy (id INTEGER NOT NULL, username VARCHAR NOT NULL, password_hash VARCHAR NOT NULL,
				display_name VARCHAR, is_admin BOOLEAN, telegram_chat_id VARCHAR, created_at DATETIME,
				PRIMARY KEY (id), UNIQUE (username))`,
			`DROP TABLE users`,
			`ALTER TABLE users_legacy RENAME TO users`,
			`INSERT INTO users (username, password_hash, is_admin) VALUES ('eski', 'x', 0)`,
			`DELETE FROM _migrations WHERE name = '015_users_created_at.sql'`,
		} {
			db.MustExec(stmt)
		}
		if err := Migrate(db); err != nil {
			t.Fatalf("Migrate again: %v", err)
		}
		var nulls int
		if err := db.Get(&nulls, `SELECT COUNT(*) FROM users WHERE created_at IS NULL`); err != nil || nulls != 0 {
			t.Errorf("%d users still have created_at NULL after 015 (err=%v)", nulls, err)
		}
	})

	t.Run("016_casdoor_accounts_demotes_legacy_admins_and_enforces_constraints", func(t *testing.T) {
		db := openTestDB(t)
		migrateBefore(t, db, "016_casdoor_accounts.sql")
		db.MustExec(`INSERT INTO users (id, username, password_hash, is_admin) VALUES
			(1, 'alice', 'h', 1),
			(2, 'bob', 'h', 1),
			(3, 'guest', 'h', 1);`)

		// Stop before 027, which replaces the table.
		content, err := migrationFS.ReadFile("migrations/016_casdoor_accounts.sql")
		if err != nil {
			t.Fatal(err)
		}
		db.MustExec(string(content))

		// Legacy is_admin must be cleared on every row.
		var legacyAdmins int
		if err := db.Get(&legacyAdmins, `SELECT COUNT(*) FROM users WHERE is_admin <> 0`); err != nil || legacyAdmins != 0 {
			t.Fatalf("legacy is_admin rows = %d (err=%v), want 0", legacyAdmins, err)
		}

		// Migration 016 does not seed personal OIDC accounts.
		var count int
		if err := db.Get(&count, `SELECT COUNT(*) FROM oidc_accounts`); err != nil || count != 0 {
			t.Fatalf("oidc_accounts count = %d (err=%v), want 0", count, err)
		}

		// CHECK (approved IN (0, 1)) must reject invalid values.
		if _, err := db.Exec(`INSERT INTO oidc_accounts (user_id, issuer, subject, email, approved) VALUES (3, 'https://auth.example.com', 'sub-3', 'guest@example.com', 2)`); err == nil {
			t.Error("approved=2 was accepted; CHECK constraint is missing")
		}

		// Partial unique index oidc_unclaimed_email blocks a second unclaimed row for the same (issuer, email),
		// while allowing a claimed row (subject IS NOT NULL) with the same email.
		if _, err := db.Exec(`INSERT INTO oidc_accounts (user_id, issuer, subject, email, approved) VALUES (1, 'https://auth.example.com', NULL, 'admin@example.com', 1)`); err != nil {
			t.Fatalf("insert unclaimed row: %v", err)
		}
		if _, err := db.Exec(`INSERT INTO oidc_accounts (user_id, issuer, subject, email, approved) VALUES (2, 'https://auth.example.com', NULL, 'admin@example.com', 0)`); err == nil {
			t.Error("duplicate unclaimed email was accepted; oidc_unclaimed_email index is missing")
		}
		if _, err := db.Exec(`INSERT INTO oidc_accounts (user_id, issuer, subject, email, approved) VALUES (3, 'https://auth.example.com', 'sub-3', 'admin@example.com', 1)`); err != nil {
			t.Errorf("claimed row sharing email with unclaimed row was rejected: %v", err)
		}
	})

	t.Run("017_provider_stats_backfill", func(t *testing.T) {
		db := openTestDB(t)
		migrateBefore(t, db, "017_provider_stats_scoring.sql")

		rows := []struct {
			key       string
			attempts  int
			successes int
			failures  int
			lastUsed  any
		}{
			{"1-good", 4, 3, 1, "2025-01-02T03:04:05Z"},
			{"1-never-attempted", 0, 0, 0, nil},
			{"1-bad", 3, 0, 3, "2025-06-07T08:09:10Z"},
		}
		for _, r := range rows {
			db.MustExec(`INSERT INTO provider_stats (provider_key, media_type, attempts, successes, failures, last_used_at)
				VALUES (?, 'movie', ?, ?, ?, ?)`, r.key, r.attempts, r.successes, r.failures, r.lastUsed)
		}
		if err := Migrate(db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}

		type statsRow struct {
			EWMAHit       float64    `db:"ewma_hit"`
			EWMALatencyMS float64    `db:"ewma_latency_ms"`
			Empties       int64      `db:"empties"`
			Timeouts      int64      `db:"timeouts"`
			LastUsedAt    *time.Time `db:"last_used_at"`
			LastAttemptAt *time.Time `db:"last_attempt_at"`
		}
		read := func(key string) statsRow {
			t.Helper()
			var r statsRow
			if err := db.Get(&r, `SELECT ewma_hit, ewma_latency_ms, empties, timeouts, last_used_at, last_attempt_at
				FROM provider_stats WHERE provider_key = ?`, key); err != nil {
				t.Fatalf("read %s: %v", key, err)
			}
			return r
		}

		good := read("1-good")
		wantAttempt := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
		if good.EWMAHit < 0.75-1e-9 || good.EWMAHit > 0.75+1e-9 {
			t.Errorf("1-good ewma_hit = %v, want 0.75", good.EWMAHit)
		}
		if good.LastAttemptAt == nil || !good.LastAttemptAt.UTC().Equal(wantAttempt) {
			t.Errorf("1-good last_attempt_at = %v, want %v", good.LastAttemptAt, wantAttempt)
		}
		if good.LastUsedAt == nil || !good.LastUsedAt.UTC().Equal(wantAttempt) {
			t.Errorf("1-good last_used_at = %v, want %v", good.LastUsedAt, wantAttempt)
		}
		if good.EWMALatencyMS != 0 || good.Empties != 0 || good.Timeouts != 0 {
			t.Errorf("1-good invented latency/empties/timeouts: %+v", good)
		}

		bad := read("1-bad")
		if bad.EWMAHit != 0 || bad.LastAttemptAt == nil {
			t.Errorf("1-bad = %+v, want ewma_hit=0 and non-nil last_attempt_at", bad)
		}
		cold := read("1-never-attempted")
		if cold.EWMAHit != 0 || cold.LastAttemptAt != nil {
			t.Errorf("1-never-attempted = %+v, want ewma_hit=0 and NULL last_attempt_at", cold)
		}
	})

	t.Run("018_watch_progress_source_keeps_legacy_rows", func(t *testing.T) {
		db := openTestDB(t)
		migrateBefore(t, db, "018_watch_progress_source.sql")
		db.MustExec(`INSERT INTO users (username, password_hash) VALUES ('alice', 'x');
			INSERT INTO watch_progress
				(user_id, media_id, media_type, season, episode, position_seconds, duration_seconds, completed, title, poster, backdrop, updated_at)
			VALUES (1, 'tmdb:serie:1396', 'serie', 2, 5, 1234.5, 3000, 0, 'Breaking Bad',
				'https://image.tmdb.org/t/p/w500/p.jpg', 'https://image.tmdb.org/t/p/w500/b.jpg', '2020-01-01 00:00:00');`)

		if err := Migrate(db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}

		var row struct {
			Season          int        `db:"season"`
			Episode         int        `db:"episode"`
			PositionSeconds float64    `db:"position_seconds"`
			DurationSeconds float64    `db:"duration_seconds"`
			Completed       bool       `db:"completed"`
			Title           string     `db:"title"`
			UpdatedAt       time.Time  `db:"updated_at"`
			SourceProvider  string     `db:"source_provider"`
			SourceQuality   string     `db:"source_quality"`
			SourceLang      string     `db:"source_lang"`
			SourceUpdatedAt *time.Time `db:"source_updated_at"`
		}
		if err := db.Get(&row, `SELECT season, episode, position_seconds, duration_seconds, completed, title, updated_at,
			source_provider, source_quality, source_lang, source_updated_at
			FROM watch_progress WHERE user_id = 1 AND media_id = 'tmdb:serie:1396'`); err != nil {
			t.Fatal(err)
		}
		if row.SourceProvider != "" || row.SourceQuality != "" || row.SourceLang != "" || row.SourceUpdatedAt != nil {
			t.Errorf("legacy row source fields = %+v, want empty strings and NULL source_updated_at", row)
		}
		wantUpdated := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		if row.Season != 2 || row.Episode != 5 || row.PositionSeconds != 1234.5 || row.DurationSeconds != 3000 ||
			row.Completed || row.Title != "Breaking Bad" || !row.UpdatedAt.UTC().Equal(wantUpdated) {
			t.Errorf("legacy watch_progress row altered: %+v", row)
		}
	})

	t.Run("019_watch_sync_backfill", func(t *testing.T) {
		db := openTestDB(t)
		migrateBefore(t, db, "019_watch_sync.sql")
		db.MustExec(`INSERT INTO users(username,password_hash) VALUES ('alice','x');
			INSERT INTO watch_progress(user_id,media_id,media_type,season,episode,completed,updated_at) VALUES
				(1,'tmdb:serie:1','serie',5,5,1,'2024-01-02 12:00:00'),
				(1,'tmdb:serie:1','serie',5,6,0,'2024-01-03'),
				(1,'tmdb:serie:3','serie',0,0,1,'2024-01-04'),
				(1,'tmdb:movie:1','movie',0,0,1,'2024-01-02');
			INSERT INTO user_lists(user_id,slug,name,kind,source) VALUES (1,'watched','W','watched','local'),(1,'watched','R','watched','trakt');
			INSERT INTO user_list_items(list_id,media_id,media_type,added_at) VALUES
				(1,'tmdb:movie:1','movie','2023-01-01'),(1,'tmdb:movie:2','movie','2022-01-01'),
				(1,'tmdb:serie:2','serie','2022-02-02'),(2,'tmdb:movie:3','movie','2023-02-02');`)

		if err := Migrate(db); err != nil {
			t.Fatal(err)
		}
		var got []string
		if err := db.Select(&got, `SELECT media_id||':'||season||':'||episode||':'||watched_at FROM watched_items WHERE user_id=1 AND sources=1 ORDER BY media_id`); err != nil {
			t.Fatal(err)
		}
		want := []string{"tmdb:movie:1:0:0:2023-01-01T00:00:00Z", "tmdb:movie:2:0:0:2022-01-01T00:00:00Z", "tmdb:serie:1:5:5:2024-01-02T12:00:00Z"}
		if !slices.Equal(got, want) {
			t.Fatalf("watched_items = %v, want %v", got, want)
		}
	})

	t.Run("020_pull_state_disconnect_trigger", func(t *testing.T) {
		db := openTestDB(t)
		migrateBefore(t, db, "020_pull_state.sql")
		db.MustExec(`INSERT INTO users(username,password_hash) VALUES('u','x');
			INSERT INTO user_integrations(user_id,provider) VALUES(1,'simkl'),(1,'trakt');
			INSERT INTO integration_sync_state(user_id,provider,activities_json) VALUES(1,'simkl','{}'),(1,'trakt','{}');
			INSERT INTO sync_unmatched(user_id,provider,remote_key,seen_at) VALUES(1,'simkl','1','2026');
			INSERT INTO watched_items(user_id,media_id,watched_at,sources,updated_at) VALUES(1,'tmdb:movie:1','2026',4,'2026');`)
		if err := Migrate(db); err != nil {
			t.Fatal(err)
		}
		var ok bool
		if err := db.Get(&ok, `SELECT settings_checked_at IS NULL AND activities_json='{}' FROM integration_sync_state WHERE provider='simkl'`); err != nil || !ok {
			t.Fatal(ok, err)
		}
		db.MustExec(`INSERT INTO sync_watchlist VALUES(1,'simkl','movies','simkl:1','tmdb:movie:1');
			DELETE FROM user_integrations WHERE provider='simkl'`)
		if err := db.Get(&ok, `SELECT NOT EXISTS(SELECT 1 FROM sync_watchlist)
			AND NOT EXISTS(SELECT 1 FROM sync_unmatched)
			AND NOT EXISTS(SELECT 1 FROM integration_sync_state WHERE provider='simkl')
			AND EXISTS(SELECT 1 FROM integration_sync_state WHERE provider='trakt')
			AND EXISTS(SELECT 1 FROM watched_items)`); err != nil || !ok {
			t.Fatal(ok, err)
		}
	})

	t.Run("021_outbox_disconnect_trigger", func(t *testing.T) {
		db := openTestDB(t)
		migrateBefore(t, db, "021_outbox.sql")
		db.MustExec(`INSERT INTO users(username,password_hash) VALUES('u','x');
			INSERT INTO user_integrations(user_id,provider) VALUES(1,'simkl'),(1,'trakt');
			INSERT INTO watched_items(user_id,media_id,watched_at,sources,updated_at) VALUES(1,'tmdb:movie:1','2026',7,'2026');
			INSERT INTO sync_outbox(user_id,provider,op,payload_json,next_attempt_at,created_at)
			VALUES(1,'simkl','history_add','[]','2026','2026'),(1,'trakt','history_add','[]','2026','2026');`)
		if err := Migrate(db); err != nil {
			t.Fatal(err)
		}
		db.MustExec(`INSERT INTO simkl_history_titles(user_id,media_id) VALUES(1,'tmdb:movie:1');
			DELETE FROM user_integrations WHERE provider='simkl'`)
		var ok bool
		if err := db.Get(&ok, `SELECT (SELECT sources FROM watched_items)=3
			AND NOT EXISTS(SELECT 1 FROM sync_outbox WHERE provider='simkl')
			AND NOT EXISTS(SELECT 1 FROM simkl_history_titles)
			AND EXISTS(SELECT 1 FROM sync_outbox WHERE provider='trakt')`); err != nil || !ok {
			t.Fatal(ok, err)
		}
	})
}

func TestMediaCacheLanguageUpgrade(t *testing.T) {
	db := openTestDB(t)
	migrateBefore(t, db, "025")
	db.MustExec(`INSERT INTO users (id,username,password_hash) VALUES(1,'viewer','fixture');
 INSERT INTO favorites(user_id,media_id,media_type) VALUES(1,'legacy:7','movie');
 INSERT INTO media_cache(media_id,media_type,title,poster,year,first_seen_at)
 VALUES ('legacy:7','movie','Original','poster','2001','2020-01-01'),('tmdb:movie:1','movie','Film','','','2021-01-01')`)
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.Get(&n, `SELECT COUNT(*) FROM media_cache WHERE language='tr'`); err != nil || n != 2 {
		t.Fatalf("preserved rows=%d err=%v", n, err)
	}
	db.MustExec("INSERT INTO media_cache(media_id,media_type,language,title) VALUES('tmdb:movie:1','movie','en','Movie')")
	for query, want := range map[string]int{
		"SELECT COUNT(*) FROM favorites JOIN media_cache USING(media_id,media_type) WHERE title='Original' AND poster='poster' AND year='2001' AND date(first_seen_at)='2020-01-01'": 1,
		"SELECT COUNT(*) FROM pragma_foreign_key_check": 0,
		"PRAGMA foreign_keys":                           1,
		"SELECT COUNT(*) FROM pragma_index_list('media_cache') WHERE name IN ('idx_media_cache_type_year','idx_media_cache_type_seen')": 2,
	} {
		if err := db.Get(&n, query); err != nil || n != want {
			t.Errorf("%s = %d, want %d, err=%v", query, n, want, err)
		}
	}
}

// TestKratosMigrationKeepsEveryAccount: 027 replaces the account table. A row or an
// approval lost here locks its owner out of their library for good.
func TestKratosMigrationKeepsEveryAccount(t *testing.T) {
	db := openTestDB(t)
	migrateBefore(t, db, "027_kratos_identities.sql")
	db.MustExec(`INSERT INTO users (id, username, password_hash) VALUES (1,'user-1','hash'),(2,'user-2','oidc'),(3,'user-3',''),(4,'local-only','hash')`)
	db.MustExec(`INSERT INTO oidc_accounts (user_id, issuer, subject, email, approved) VALUES
		(1,'https://auth.example.com','sub-1',' User-1@Example.com ',1),
		(2,'https://auth.example.com',NULL,'user-2@example.com',1),
		(3,'https://auth.example.com','sub-3','user-3@example.com',0)`)
	db.MustExec(`INSERT INTO favorites (user_id, media_id, media_type) VALUES (1,'tmdb:movie:1','movie')`)

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	type row struct {
		UserID   int     `db:"user_id"`
		Identity *string `db:"identity_id"`
		Subject  *string `db:"legacy_subject"`
		Email    string  `db:"email"`
		Approved bool    `db:"approved"`
		IsAdmin  bool    `db:"is_admin"`
	}
	var rows []row
	if err := db.Select(&rows, "SELECT user_id, identity_id, legacy_subject, email, approved, is_admin FROM kratos_identities ORDER BY user_id"); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("%d accounts after the migration, want 3", len(rows))
	}
	if rows[0].Subject == nil || *rows[0].Subject != "sub-1" || rows[0].Email != "user-1@example.com" || !rows[0].Approved {
		t.Errorf("row 1 = %+v", rows[0])
	}
	if rows[1].Subject != nil || !rows[1].Approved || rows[2].Approved {
		t.Errorf("rows 2 and 3 = %+v %+v", rows[1], rows[2])
	}
	for _, r := range rows {
		if r.Identity != nil || r.IsAdmin {
			t.Errorf("user %d was linked or promoted by the migration: %+v", r.UserID, r)
		}
	}
	var hashes, favourites, old int
	for query, dest := range map[string]*int{
		"SELECT COUNT(*) FROM users WHERE password_hash <> ''":       &hashes,
		"SELECT COUNT(*) FROM favorites WHERE user_id = 1":           &favourites,
		"SELECT COUNT(*) FROM sqlite_master WHERE name LIKE 'oidc%'": &old,
	} {
		if err := db.Get(dest, query); err != nil {
			t.Fatal(err)
		}
	}
	if hashes != 0 || favourites != 1 || old != 0 {
		t.Errorf("password hashes %d, favourites %d, old objects %d; want 0, 1, 0", hashes, favourites, old)
	}
}
