package database

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

// newestMigration is the last embedded file, so these tests survive new ones.
func newestMigration(t *testing.T) string {
	t.Helper()
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	return entries[len(entries)-1].Name()
}

func snapshotNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, "snapshots"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestMigrateSnapshotsAnExistingDatabaseFirst(t *testing.T) {
	// A directory whose name would end a naive DSN or SQL string.
	dir := filepath.Join(t.TempDir(), "it's #1")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := Open(filepath.Join(dir, "vault.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	newest := newestMigration(t)
	migrateBefore(t, db, newest)
	db.MustExec("INSERT INTO users (username, password_hash) VALUES ('alice', 'x')")

	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	want := "vault-before-" + strings.TrimSuffix(newest, ".sql") + ".db"
	if names := snapshotNames(t, dir); len(names) != 1 || names[0] != want {
		t.Fatalf("snapshots = %v, want only %s", names, want)
	}
	path := filepath.Join(dir, "snapshots", want)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("snapshot mode = %v (%v), want 0600", info.Mode(), err)
	}

	// The copy is the state before the upgrade, and the upgrade can be run on it again.
	copied, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	var users, applied int
	if err := copied.Get(&users, "SELECT COUNT(*) FROM users WHERE username = 'alice'"); err != nil || users != 1 {
		t.Errorf("users in the snapshot = %d (%v), want 1", users, err)
	}
	if err := copied.Get(&applied, "SELECT COUNT(*) FROM _migrations WHERE name = ?", newest); err != nil || applied != 0 {
		t.Errorf("the snapshot already contains %s (%v)", newest, err)
	}
	if err := Migrate(copied); err != nil {
		t.Errorf("migrating the snapshot: %v", err)
	}

	// Nothing pending, nothing copied.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	for _, name := range snapshotNames(t, dir) {
		if name == want {
			t.Error("a boot without pending migrations took a snapshot")
		}
	}
}

func TestMigrateDoesNotSnapshotANewDatabase(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "vault.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	if names := snapshotNames(t, dir); names != nil {
		t.Errorf("snapshots = %v, want none", names)
	}
	memory := sqlx.MustOpen("sqlite3", ":memory:")
	defer memory.Close()
	memory.SetMaxOpenConns(1)
	memory.MustExec("CREATE TABLE users (id INTEGER)")
	if err := snapshotBefore(memory, "x.sql"); err != nil {
		t.Errorf("in-memory database: %v", err)
	}
}

func TestMigrateStopsWithoutASnapshot(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "vault.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	newest := newestMigration(t)
	migrateBefore(t, db, newest)
	if err := os.WriteFile(filepath.Join(dir, "snapshots"), nil, 0o600); err != nil { // in the way
		t.Fatal(err)
	}
	if err := Migrate(db); err == nil || !strings.Contains(err.Error(), "snapshot") {
		t.Fatalf("Migrate = %v, want a snapshot error", err)
	}
	var applied int
	if err := db.Get(&applied, "SELECT COUNT(*) FROM _migrations WHERE name = ?", newest); err != nil || applied != 0 {
		t.Errorf("%s ran without a snapshot (%v)", newest, err)
	}
}

func TestSnapshotsAreBounded(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "vault.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.MustExec("CREATE TABLE users (id INTEGER)")
	snapshots := filepath.Join(dir, "snapshots")
	take := func(migration string, age time.Duration) {
		t.Helper()
		if err := snapshotBefore(db, migration+".sql"); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(filepath.Join(snapshots, "vault-before-"+migration+".db"), at, at); err != nil {
			t.Fatal(err)
		}
	}
	foreign := filepath.Join(dir, "snapshots", "my-own-copy.db")
	take("001", 5*time.Hour)
	if err := os.WriteFile(foreign, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	take("002", 4*time.Hour)
	take("003", 3*time.Hour)
	// A failing migration retried at every restart must not push out the others.
	for range 5 {
		take("004", time.Hour)
	}
	got := strings.Join(snapshotNames(t, dir), " ")
	if want := "my-own-copy.db vault-before-002.db vault-before-003.db vault-before-004.db"; got != want {
		t.Errorf("snapshots = %s, want %s", got, want)
	}
}
