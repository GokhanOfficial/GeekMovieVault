package database

import (
	"cmp"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jmoiron/sqlx"
)

// keepSnapshots is how many pre-migration copies stay on disk, one per upgrade.
const keepSnapshots = 3

// snapshotBefore copies the database to snapshots/ beside it, so that an upgrade that
// goes wrong can be undone by putting one file back. A database without tables of its
// own, or without a file, has nothing to lose and is skipped.
//
// The name carries the migration and not the time. A migration that keeps failing under
// `restart: unless-stopped` then rewrites its own snapshot on every attempt instead of
// pushing out the one taken before the upgrade began.
func snapshotBefore(db *sqlx.DB, migration string) error {
	var path string
	if err := db.Get(&path, "SELECT file FROM pragma_database_list WHERE name = 'main'"); err != nil {
		return err
	}
	var tables int
	if err := db.Get(&tables, `SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' AND name != '_migrations'`); err != nil {
		return err
	}
	if path == "" || tables == 0 {
		return nil
	}

	dir := filepath.Join(filepath.Dir(path), "snapshots")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	prefix := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)) + "-before-"
	target := filepath.Join(dir, prefix+strings.TrimSuffix(migration, ".sql")+".db")
	partial := target + ".partial"

	// VACUUM INTO accepts an existing file only if it is empty. Creating it here is what
	// keeps a copy of every account and token from being world-readable.
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(partial) }() // gone already once renamed
	defer file.Close()
	if _, err := db.Exec("VACUUM INTO ?", partial); err != nil {
		return err
	}
	// SQLite does not flush the copy itself.
	if err := file.Sync(); err != nil {
		return err
	}
	if err := os.Rename(partial, target); err != nil {
		return err
	}
	log.Printf("Database snapshot before %s: %s", migration, target)
	pruneSnapshots(dir, prefix)
	return nil
}

// pruneSnapshots removes all but the newest snapshots of this database. Failing to
// delete an old copy is no reason to stop an upgrade.
func pruneSnapshots(dir, prefix string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Printf("Database snapshots not pruned: %v", err)
		return
	}
	var infos []os.FileInfo
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), prefix) || filepath.Ext(entry.Name()) != ".db" {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			infos = append(infos, info)
		}
	}
	slices.SortFunc(infos, func(a, b os.FileInfo) int {
		return cmp.Or(b.ModTime().Compare(a.ModTime()), strings.Compare(b.Name(), a.Name()))
	})
	for _, info := range infos[min(keepSnapshots, len(infos)):] {
		if err := os.Remove(filepath.Join(dir, info.Name())); err != nil {
			log.Printf("Old database snapshot not removed: %v", err)
		}
	}
}
