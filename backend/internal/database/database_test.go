package database

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/mattn/go-sqlite3"
)

// openTestDB opens a migrated-ready database in a temp directory. A file, never
// ":memory:": SQLite treats an in-memory database as per-connection, so as soon
// as the pool hands out a second connection the schema is simply not there.
func openTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "test.db") +
		"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=ON"
	db, err := sqlx.Open("sqlite3", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	db.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func migrationCount(t *testing.T, db *sqlx.DB) int {
	t.Helper()
	var n int
	if err := db.Get(&n, "SELECT COUNT(*) FROM _migrations"); err != nil {
		t.Fatalf("count _migrations: %v", err)
	}
	return n
}

// TestMigrateIsIdempotent is the deploy-safety property.
//
// Migrate() runs on every boot, and a second run must be a no-op. A
// non-idempotent migration either fails the restart (taking the service down
// after every deploy) or re-applies a seed, which for the genres table would
// silently reset the probe_state/enabled state an operator has curated.
func TestMigrateIsIdempotent(t *testing.T) {
	db := openTestDB(t)

	if err := Migrate(db); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	after := migrationCount(t, db)
	if after == 0 {
		t.Fatal("no migrations were recorded")
	}
	// The number must match the number of files on disk, not a hardcoded value.
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	if after != len(entries) {
		t.Errorf("_migrations has %d rows, want %d (one per migration file)", after, len(entries))
	}

	for i := 0; i < 2; i++ {
		if err := Migrate(db); err != nil {
			t.Fatalf("Migrate run %d: %v", i+2, err)
		}
		if got := migrationCount(t, db); got != after {
			t.Fatalf("after run %d _migrations has %d rows, want %d", i+2, got, after)
		}
	}
}

// TestMigrateLeavesNoRecordWhenAMigrationFails is the crash-safety fix.
//
// The DDL and the bookkeeping INSERT used to be two separate statements: a crash
// (or an error) between them left a half-applied schema with no record of it, and
// the next boot retried the same file against a schema that already contained
// part of it — failing hard and taking the service down.
//
// The failing migration is provoked with a pre-existing incompatible `genres`
// table: CREATE TABLE IF NOT EXISTS becomes a no-op, the following CREATE INDEX
// (also IF NOT EXISTS) then fails because the column does not exist. If the
// transaction really is atomic, 003 must be absent from _migrations afterwards
// and must apply cleanly once the conflict is removed.
func TestMigrateLeavesNoRecordWhenAMigrationFails(t *testing.T) {
	db := openTestDB(t)

	// A legacy/broken genres table: right name, wrong columns.
	if _, err := db.Exec(`CREATE TABLE genres (
		key         TEXT PRIMARY KEY,
		upstream_id INTEGER NOT NULL
	)`); err != nil {
		t.Fatalf("create legacy genres: %v", err)
	}

	err := Migrate(db)
	if err == nil {
		t.Fatal("Migrate succeeded despite an incompatible genres table")
	}
	if !strings.Contains(err.Error(), "003_genres.sql") {
		t.Fatalf("err = %v, want it to name 003_genres.sql", err)
	}

	var recorded int
	if err := db.Get(&recorded, "SELECT COUNT(*) FROM _migrations WHERE name = ?", "003_genres.sql"); err != nil {
		t.Fatalf("query _migrations: %v", err)
	}
	if recorded != 0 {
		t.Fatalf("the failed migration left %d bookkeeping rows; the next boot would skip it against a half-applied schema", recorded)
	}
	// 001/002 ran before the failure, so they must be recorded: the loop applies
	// each file in its own transaction.
	var earlier int
	if err := db.Get(&earlier, "SELECT COUNT(*) FROM _migrations WHERE name IN ('001_initial.sql','002_indexes.sql')"); err != nil {
		t.Fatalf("query _migrations: %v", err)
	}
	if earlier != 2 {
		t.Errorf("earlier migrations recorded = %d, want 2 (each file commits independently)", earlier)
	}

	// Remove the conflict: the migration must now apply from a clean state.
	if _, err := db.Exec("DROP TABLE genres"); err != nil {
		t.Fatalf("drop legacy genres: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("retry after fixing the conflict: %v", err)
	}
	if err := db.Get(&recorded, "SELECT COUNT(*) FROM _migrations WHERE name = ?", "003_genres.sql"); err != nil {
		t.Fatal(err)
	}
	if recorded != 1 {
		t.Fatalf("003_genres.sql recorded %d times after the retry, want 1", recorded)
	}
	var seeded int
	if err := db.Get(&seeded, "SELECT COUNT(*) FROM genres"); err != nil {
		t.Fatal(err)
	}
	// 19, not the 20 the seed writes: migration 006 deletes the `korean` row,
	// which is a language filter in TMDB rather than a genre.
	if seeded != 19 {
		t.Errorf("genres seeded %d rows, want 19", seeded)
	}
}

// TestMigratePreservesTheLegacyPythonSchema is the upgrade path.
//
// The Go backend replaced a Python/Alembic deployment, so the first boot runs
// against a database that already contains alembic_version, users and favorites
// rows. Every statement is IF NOT EXISTS / INSERT OR IGNORE precisely so that a
// real user's favourites are not dropped on the upgrade.
func TestMigratePreservesTheLegacyPythonSchema(t *testing.T) {
	db := openTestDB(t)

	legacy := []string{
		`CREATE TABLE alembic_version (version_num VARCHAR(32) NOT NULL)`,
		`INSERT INTO alembic_version (version_num) VALUES ('4a1b2c3d4e5f')`,
		`CREATE TABLE users (
			id              INTEGER PRIMARY KEY AUTOINCREMENT,
			username        TEXT    UNIQUE NOT NULL,
			password_hash   TEXT    NOT NULL,
			display_name    TEXT,
			is_admin        INTEGER NOT NULL DEFAULT 0,
			telegram_chat_id TEXT,
			created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO users (username, password_hash, is_admin, created_at)
		 VALUES ('legacy-admin', '$2a$10$abcdefghijklmnopqrstuv', 1, '2023-01-01 10:00:00')`,
		`CREATE TABLE favorites (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			media_id    INTEGER NOT NULL,
			media_type  TEXT    NOT NULL,
			created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			CONSTRAINT uix_user_favorite UNIQUE (user_id, media_id, media_type)
		)`,
		`INSERT INTO favorites (user_id, media_id, media_type, created_at)
		 VALUES (1, 550, 'movie', '2023-02-03 11:22:33')`,
		`CREATE TABLE page_visits (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			media_id    INTEGER NOT NULL,
			media_type  TEXT    NOT NULL,
			visited_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE download_logs (
			id                 INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id            INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			media_id           INTEGER NOT NULL,
			media_type         TEXT    NOT NULL,
			bytes_transferred  INTEGER NOT NULL DEFAULT 0,
			started_at         DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			completed          INTEGER NOT NULL DEFAULT 0
		)`,
	}
	for _, stmt := range legacy {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed legacy schema (%s): %v", stmt, err)
		}
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate on a legacy database: %v", err)
	}

	// The alembic bookkeeping table is left alone: it belongs to a tool we no
	// longer use, but dropping data a customer's tooling might read is not ours.
	var version string
	if err := db.Get(&version, "SELECT version_num FROM alembic_version"); err != nil {
		t.Fatalf("alembic_version was dropped: %v", err)
	}
	if version != "4a1b2c3d4e5f" {
		t.Errorf("alembic version = %q, want it preserved", version)
	}

	var username string
	var isAdmin bool
	var created string
	if err := db.Get(&username, "SELECT username FROM users WHERE id = 1"); err != nil {
		t.Fatalf("legacy user was lost: %v", err)
	}
	if username != "legacy-admin" {
		t.Errorf("username = %q, want legacy-admin", username)
	}
	if err := db.Get(&isAdmin, "SELECT is_admin FROM users WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if isAdmin {
		t.Error("Casdoor migration left a legacy account with local admin privileges")
	}
	if err := db.Get(&created, "SELECT created_at FROM users WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created, "2023-01-01") {
		t.Errorf("created_at = %q, want the original timestamp", created)
	}

	var mediaID string
	var mediaType, favCreated string
	if err := db.Get(&mediaID, "SELECT media_id FROM favorites WHERE user_id = 1"); err != nil {
		t.Fatalf("legacy favourite was lost: %v", err)
	}
	if err := db.Get(&mediaType, "SELECT media_type FROM favorites WHERE user_id = 1"); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&favCreated, "SELECT created_at FROM favorites WHERE user_id = 1"); err != nil {
		t.Fatal(err)
	}
	// The row survives the type change but its id is rewritten: the old integer
	// is the dead panel's internal id, which has no TMDB counterpart. It keeps the
	// user's data and is rendered as "unresolvable" rather than deleted.
	if mediaID != "legacy:550" || mediaType != "movie" || !strings.HasPrefix(favCreated, "2023-02-03") {
		t.Errorf("favourite = (%q, %q, %q), want (legacy:550, movie, 2023-02-03 ...)", mediaID, mediaType, favCreated)
	}

	// The UNIQUE constraint must still be the single source of truth, because
	// AddFavorite relies on ON CONFLICT (user_id, media_id, media_type).
	//
	// The conflict is now tested against the value the migration actually stored.
	// Re-inserting the OLD integer 550 does NOT conflict any more, and that is
	// correct rather than a regression: 550 is the TEXT "550", the migrated row is
	// "legacy:550", and they are different ids for different sources. Asserting a
	// conflict there would be asserting the migration did not happen.
	res, err := db.Exec(`
		INSERT INTO favorites (user_id, media_id, media_type) VALUES (1, 'legacy:550', 'movie')
		ON CONFLICT (user_id, media_id, media_type) DO NOTHING`)
	if err != nil {
		t.Fatalf("ON CONFLICT against a migrated row failed: %v", err)
	}
	rows, _ := res.RowsAffected()
	if rows != 0 {
		t.Errorf("duplicate insert affected %d rows, want 0", rows)
	}
	var favCount int
	if err := db.Get(&favCount, "SELECT COUNT(*) FROM favorites"); err != nil {
		t.Fatal(err)
	}
	if favCount != 1 {
		t.Errorf("favourites = %d, want 1", favCount)
	}

	// And the old integer must NOT collide with the migrated id — that separation is
	// what stops a TMDB id from silently matching a legacy row.
	if _, err := db.Exec(`INSERT INTO favorites (user_id, media_id, media_type) VALUES (1, '550', 'movie')`); err != nil {
		t.Errorf("inserting the bare integer as TEXT failed: %v", err)
	}
}

// TestGenreSeedMatchesTheCodeDictionary keeps the seed and TMDB's two id spaces
// in agreement.
//
// The expectation is written out literally here so that a change on either side
// has to be a deliberate edit of this table. The two columns are the point: TMDB
// numbers movie and TV genres separately, "action" is 28 on one side and 10759 on
// the other, and a nil tv_id means the genre does not exist in TMDB's TV list at
// all — asking for it on a series must 400 rather than silently return everything.
func TestGenreSeedMatchesTheCodeDictionary(t *testing.T) {
	type want struct {
		movieID   int
		tvID      *int
		labelTR   string
		sortOrder int
	}
	tv := func(n int) *int { return &n }
	wantRows := map[string]want{
		"action":      {28, tv(10759), "Aksiyon", 10},
		"comedy":      {35, tv(35), "Komedi", 20},
		"drama":       {18, tv(18), "Dram", 30},
		"scifi":       {878, tv(10765), "Bilim Kurgu", 40},
		"crime":       {80, tv(80), "Suç", 50},
		"mystery":     {9648, tv(9648), "Gizem", 60},
		"thriller":    {53, nil, "Gerilim", 70},
		"horror":      {27, nil, "Korku", 80},
		"romance":     {10749, nil, "Romantik", 90},
		"animation":   {16, tv(16), "Animasyon", 100},
		"adventure":   {12, nil, "Macera", 110},
		"fantasy":     {14, nil, "Fantastik", 120},
		"family":      {10751, tv(10751), "Aile", 130},
		"documentary": {99, tv(99), "Belgesel", 150},
		"history":     {36, nil, "Tarih", 160},
		"war":         {10752, nil, "Savaş", 170},
		"music":       {10402, nil, "Müzik", 180},
		"western":     {37, tv(37), "Batı", 190},
		"tv_movie":    {10770, nil, "TV Filmi", 200},
	}

	db := openTestDB(t)
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	type row struct {
		Key       string `db:"key"`
		MovieID   int    `db:"movie_id"`
		TVID      *int   `db:"tv_id"`
		LabelTR   string `db:"label_tr"`
		SortOrder int    `db:"sort_order"`
		Enabled   bool   `db:"enabled"`
	}
	var rows []row
	if err := db.Select(&rows, "SELECT key, movie_id, tv_id, label_tr, sort_order, enabled FROM genres"); err != nil {
		t.Fatalf("select genres: %v", err)
	}
	if len(rows) != len(wantRows) {
		t.Fatalf("genres table has %d rows, want %d", len(rows), len(wantRows))
	}
	for _, r := range rows {
		w, ok := wantRows[r.Key]
		if !ok {
			t.Errorf("unexpected genre key %q in the seed", r.Key)
			continue
		}
		if r.MovieID != w.movieID || r.LabelTR != w.labelTR || r.SortOrder != w.sortOrder {
			t.Errorf("genre %q = (%d, %q, %d), want (%d, %q, %d)",
				r.Key, r.MovieID, r.LabelTR, r.SortOrder, w.movieID, w.labelTR, w.sortOrder)
		}
		switch {
		case w.tvID == nil && r.TVID != nil:
			t.Errorf("genre %q tv_id = %d, want NULL: TMDB has no TV id for it", r.Key, *r.TVID)
		case w.tvID != nil && r.TVID == nil:
			t.Errorf("genre %q tv_id is NULL, want %d", r.Key, *w.tvID)
		case w.tvID != nil && *r.TVID != *w.tvID:
			t.Errorf("genre %q tv_id = %d, want %d", r.Key, *r.TVID, *w.tvID)
		}
		if !r.Enabled {
			t.Errorf("genre %q is disabled on a fresh install", r.Key)
		}
	}

	// korean must be gone: it is a language filter in TMDB, not a genre, and a row
	// for it would put a menu entry in front of users that 400s on every click.
	var korean int
	if err := db.Get(&korean, "SELECT COUNT(*) FROM genres WHERE key = 'korean'"); err != nil {
		t.Fatal(err)
	}
	if korean != 0 {
		t.Errorf("genres still contains a korean row; TMDB has no such genre")
	}

	// probe_state went with the probing: TMDB genre lists are fixed, so there is
	// nothing to classify and nothing to remember.
	var probeCols int
	if err := db.Get(&probeCols, "SELECT COUNT(*) FROM pragma_table_info('genres') WHERE name = 'probe_state'"); err != nil {
		t.Fatal(err)
	}
	if probeCols != 0 {
		t.Errorf("genres still has a probe_state column; TMDB genres are always valid")
	}
}

// TestForeignKeysAreEnforcedPerConnection verifies that production database.Open
// enables _foreign_keys=ON per connection: invalid FKs are rejected and deleting a
// user cascades to favorites.
func TestForeignKeysAreEnforcedPerConnection(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "fk.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO users (username, password_hash) VALUES ('u1', 'h')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO favorites (user_id, media_id, media_type) VALUES (1, 'tmdb:movie:1', 'movie')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO favorites (user_id, media_id, media_type) VALUES (999, 'tmdb:movie:1', 'movie')"); err == nil {
		t.Error("a favourite for a non-existent user was accepted; foreign keys are not enforced")
	}
	if _, err := db.Exec("DELETE FROM users WHERE username = 'u1'"); err != nil {
		t.Fatal(err)
	}
	var orphans int
	if err := db.Get(&orphans, "SELECT COUNT(*) FROM favorites"); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Errorf("orphaned favourites after a cascade delete: %d", orphans)
	}
}

// TestOpenKeepsThePoolSmallUnderConcurrentReads keeps the pool from growing
// without bound while still allowing concurrency: a large idle allowance is what
// turns a traffic spike into a pile of dead sockets.
func TestOpenKeepsThePoolSmallUnderConcurrentReads(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "concurrency.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var n int
			_ = db.Get(&n, "SELECT COUNT(*) FROM genres")
		}()
	}
	wg.Wait()

	stats := db.Stats()
	if stats.InUse > 6 {
		t.Errorf("InUse = %d after all queries finished, want <= 6", stats.InUse)
	}
	if stats.OpenConnections > 8 {
		t.Errorf("OpenConnections = %d, want a small bounded pool", stats.OpenConnections)
	}
	t.Logf("after 20 concurrent reads: open=%d in_use=%d", stats.OpenConnections, stats.InUse)
}

// TestOpenFailsLoudlyOnAnUnusablePath keeps a misconfigured volume from looking
// like an empty database later.
func TestOpenFailsLoudlyOnAnUnusablePath(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "no-such-dir", "x.db")); err == nil {
		t.Fatal("Open succeeded on a path inside a non-existent directory")
	}
}

// TestMigrateSurvivesNullableLegacyTimestamps pins the upgrade path for real
// Python/SQLAlchemy databases where visited_at, created_at, started_at,
// bytes_transferred or completed were nullable and contain NULL rows.
func TestMigrateSurvivesNullableLegacyTimestamps(t *testing.T) {
	db := openTestDB(t)

	legacy := []string{
		`CREATE TABLE users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT UNIQUE NOT NULL,
			password_hash TEXT NOT NULL,
			display_name TEXT,
			is_admin INTEGER NOT NULL DEFAULT 0,
			telegram_chat_id TEXT,
			created_at DATETIME
		)`,
		`INSERT INTO users (username, password_hash, is_admin, created_at) VALUES ('admin', '$2a$10$abcdefghijklmnopqrstuv', 1, NULL)`,
		`CREATE TABLE favorites (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			media_id INTEGER NOT NULL,
			media_type TEXT NOT NULL,
			created_at DATETIME
		)`,
		`INSERT INTO favorites (user_id, media_id, media_type, created_at) VALUES (1, 101, 'movie', NULL)`,
		`CREATE TABLE page_visits (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL,
			media_id INTEGER,
			media_type TEXT,
			visited_at DATETIME
		)`,
		`INSERT INTO page_visits (user_id, media_id, media_type, visited_at) VALUES (1, 202, 'movie', NULL)`,
		`INSERT INTO page_visits (user_id, media_id, media_type, visited_at) VALUES (999, 203, 'movie', NULL)`,
		`INSERT INTO page_visits (user_id, media_id, media_type, visited_at) VALUES (1, NULL, 'movie', NULL)`,
		`CREATE TABLE download_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			media_id INTEGER NOT NULL,
			media_type TEXT NOT NULL,
			bytes_transferred INTEGER,
			started_at DATETIME,
			completed INTEGER
		)`,
		`INSERT INTO download_logs (user_id, media_id, media_type, bytes_transferred, started_at, completed) VALUES (1, 303, 'serie', NULL, NULL, NULL)`,
	}
	for _, stmt := range legacy {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed nullable legacy table: %v", err)
		}
	}

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate on nullable legacy rows failed: %v", err)
	}

	var visits, favs, downloads int
	if err := db.Get(&visits, `SELECT COUNT(*) FROM page_visits WHERE media_id = 'legacy:202' AND visited_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&favs, `SELECT COUNT(*) FROM favorites WHERE media_id = 'legacy:101' AND created_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&downloads, `SELECT COUNT(*) FROM download_logs WHERE media_id = 'legacy:303' AND started_at IS NOT NULL AND bytes_transferred = 0 AND completed = 0`); err != nil {
		t.Fatal(err)
	}
	if visits != 1 || favs != 1 || downloads != 1 {
		t.Errorf("migrated rows = (visits:%d, favs:%d, downloads:%d), want (1, 1, 1)", visits, favs, downloads)
	}
}

func TestBeginReservesWriterBeforeReading(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "lock.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTxx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	other, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err = other.ExecContext(t.Context(), "PRAGMA busy_timeout=1"); err != nil {
		t.Fatal(err)
	}
	_, err = other.ExecContext(t.Context(), "BEGIN IMMEDIATE")
	if err == nil {
		_, _ = other.ExecContext(t.Context(), "ROLLBACK")
		t.Fatal("second writer acquired lock")
	}
	var busy sqlite3.Error
	if !errors.As(err, &busy) || busy.Code != sqlite3.ErrBusy {
		t.Fatal(err)
	}
}

// Migration 028 dropped the indexes that repeated these; the lookups must still search an
// index and not scan the table.
func TestLookupsStillUseAnIndex(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "plan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		"SELECT * FROM users WHERE username = 'a'",
		"SELECT * FROM watch_progress WHERE user_id = 1 AND media_id = 'a' ORDER BY updated_at DESC, season DESC, episode DESC",
		"DELETE FROM watch_progress WHERE user_id = 1 AND media_id = 'a'",
		"SELECT * FROM media_cache WHERE media_id = 'a' AND media_type = 'movie' AND language = 'tr'",
		"SELECT * FROM media_cache WHERE media_id IN ('a', 'b') AND language = 'tr'",
	} {
		var plan []struct {
			ID, Parent, Notused int
			Detail              string
		}
		if err := db.Select(&plan, "EXPLAIN QUERY PLAN "+query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if len(plan) == 0 || !strings.HasPrefix(plan[0].Detail, "SEARCH") {
			t.Errorf("%s\nplan: %+v, want an index search", query, plan)
		}
	}
}
