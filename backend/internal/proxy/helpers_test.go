package proxy

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"

	"geekmovievault/internal/database"
)

// openStreamerTestDB returns a migrated, file-backed database. A file is
// mandatory (not ":memory:") because the pool has several connections and
// SQLite gives every connection its own empty in-memory database.
//
// The directory is removed with a retry loop: updateDownloadLog runs in a
// background goroutine at the end of every stream, so a write can land a few
// milliseconds after the test body returns and recreate the -wal/-shm files.
func openStreamerTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dir, err := os.MkdirTemp("", "gmv-streamer-test-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	dsn := "file:" + filepath.Join(dir, "streamer.db") +
		"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=ON"
	db, err := sqlx.Open("sqlite3", dsn)
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatalf("open: %v", err)
	}
	db.SetMaxOpenConns(4)
	if err := database.Migrate(db); err != nil {
		_ = db.Close()
		_ = os.RemoveAll(dir)
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		for i := 0; i < 50; i++ {
			if err := os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return db
}
