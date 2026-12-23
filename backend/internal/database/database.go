// Package database handles SQLite connection and migration management.
// Uses WAL mode and busy_timeout to eliminate lock contention under concurrent load.
package database

import (
	"embed"
	"fmt"
	"log"
	"net/url"
	"sort"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// buildDSN assembles the SQLite DSN for a database file.
//
// The DSN is built as a URL rather than by pasting the path into a format
// string, because in a "file:" DSN the path and the parameters are separated by
// a '?' and the parameters by '&' — and dbPath comes from DATA_DIR, which is
// operator-supplied configuration. Concatenating it meant a directory whose name
// contained one of those characters silently changed how the database was
// opened:
//
//   - DATA_DIR='./data#backup' — SQLite reads everything after the first '#' as a
//     URI *fragment* and opens "./data" instead. No error, no log line, and a
//     brand new empty database file: every user, favourite and download log
//     written to it is invisible, and the real one looks untouched.
//   - DATA_DIR='./data?_foreign_keys=OFF' — the pragma is parsed out of the
//     *path*, so the file is opened as "./data" with foreign keys disabled
//     (orphaned favourites) or not at all.
//
// url.URL escapes the path for the URI form (a '?' becomes %3F, a '#' becomes
// %23) and url.Values encodes the parameters, so the file the DSN names is
// always exactly dbPath and the pragmas below are always in force. It also
// removes the copy-paste hazard of hand-maintaining a pragma list: a value that
// could be a second "assignment" is a query *value*, not query text.
//
// OmitHost is what keeps the relative form working: with no host and no
// authority, String() emits "file:./data/geekmovie.db" (and "file:/app/…") rather
// than the "file:///…" triple slash, so SQLite still resolves a relative path
// against the working directory exactly as the old hand-built DSN did.
func buildDSN(dbPath string) string {
	q := url.Values{}
	q.Set("_journal_mode", "WAL")
	q.Set("_busy_timeout", "5000")
	// Reserve the writer before a transaction reads its snapshot.
	q.Set("_txlock", "immediate")
	q.Set("_synchronous", "NORMAL")
	// Per-connection, applied by the driver to every pooled connection. Without
	// it deleting a user can leave orphaned favourites.
	q.Set("_foreign_keys", "ON")

	u := url.URL{Scheme: "file", Path: dbPath, OmitHost: true, RawQuery: q.Encode()}
	return u.String()
}

// Open creates a new SQLite connection with WAL mode and optimal settings
// for concurrent read/write workloads.
func Open(dbPath string) (*sqlx.DB, error) {
	dsn := buildDSN(dbPath)

	db, err := sqlx.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	// Connection pool sizing.
	//
	// The previous setting was SetMaxOpenConns(1) with SetMaxIdleConns(10). Two
	// problems: (a) a single connection serialized *everything* — media browsing,
	// favourite writes, the per-request auth lookup and the download-log update
	// that runs at the end of every stream all queued behind one socket; (b)
	// MaxIdleConns(10) > MaxOpenConns(1) is a no-op, so the extra idle
	// allowance it appeared to grant never existed.
	//
	// SQLite in WAL mode allows many concurrent readers alongside a single
	// writer, so the useful configuration is a small pool: several connections so
	// reads and auth lookups do not block each other, small enough that write
	// contention stays rare. Writers are still serialized by SQLite itself, and
	// _busy_timeout=5000 (see the DSN) makes a contended write wait instead of
	// failing. _foreign_keys=ON is applied per connection by the driver, so every
	// pooled connection enforces foreign keys.
	db.SetMaxOpenConns(6)
	db.SetMaxIdleConns(6)
	db.SetConnMaxLifetime(time.Hour)

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping database: %w", err)
	}

	log.Printf("Database opened: %s (WAL mode)", dbPath)
	return db, nil
}

// Migrate applies all pending SQL migrations in order.
// Tracks applied migrations in a _migrations meta-table.
//
// A database that already holds data is copied first (see snapshotBefore), and without
// that copy nothing is migrated.
func Migrate(db *sqlx.DB) error {
	// Ensure the migrations tracking table exists.
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS _migrations (
		name       TEXT PRIMARY KEY,
		applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return fmt.Errorf("create _migrations table: %w", err)
	}

	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}

	// Sort to guarantee lexicographic execution order.
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	var pending []string
	for _, entry := range entries {
		name := entry.Name()

		var count int
		if err := db.Get(&count, "SELECT COUNT(*) FROM _migrations WHERE name = ?", name); err != nil {
			return fmt.Errorf("check migration %s: %w", name, err)
		}
		if count == 0 {
			pending = append(pending, name)
		}
	}
	if len(pending) > 0 {
		if err := snapshotBefore(db, pending[0]); err != nil {
			return fmt.Errorf("snapshot the database before migration %s: %w", pending[0], err)
		}
	}

	for _, name := range pending {
		content, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}

		// Run the DDL and the bookkeeping INSERT inside one transaction.
		//
		// Previously the two statements were separate db.Exec calls: a crash
		// between them left a half-applied schema with no record of it, so the
		// next start retried the same file against a schema that may already
		// contain some of its statements and failed hard. With the transaction,
		// a failure rolls the DDL back and the migration is retried from a clean
		// state on the next boot.
		tx, err := db.Beginx()
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", name, err)
		}

		if _, err := tx.Exec(string(content)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", name, err)
		}

		if _, err := tx.Exec("INSERT INTO _migrations (name) VALUES (?)", name); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %s: %w", name, err)
		}

		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", name, err)
		}

		log.Printf("Applied migration: %s", name)
	}

	return nil
}
