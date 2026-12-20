package database

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuildDSNEscapesThePath is the DSN fix.
//
// The DSN was assembled with fmt.Sprintf("file:%s?..."), and in a SQLite "file:"
// DSN the path and the parameters are separated by '?' and the parameters from
// each other by '&'. dbPath comes from DATA_DIR, i.e. from operator-supplied
// configuration, so a directory name carrying one of those characters silently
// changed how the database was opened:
//
//   - "./data#backup" — SQLite reads everything after the first '#' as a URI
//     fragment, so the file opened is "./data": a brand new empty database, with
//     no error and nothing in the log. Every user, favourite and download log
//     written to it is invisible, and the real one looks untouched.
//   - "./data?_foreign_keys=OFF" — the pragma is parsed out of the *path*, so
//     foreign keys are off (orphaned favourites) or the file is not found at all.
//   - "./data&x" — harmless today only by luck of the split.
//
// The path must therefore be escaped as a URI path, and the pragmas must be
// query *values* rather than query text.
func TestBuildDSNEscapesThePath(t *testing.T) {
	// The path separators that matter in a "file:" DSN, plus one that is only a
	// problem because the query string is parsed as a form.
	paths := []string{
		"/app/data/geekmovie.db",
		"./data/geekmovie.db",
		"data/geekmovie.db",
		`./data#backup/geekmovie.db`,
		`./data?_foreign_keys=OFF/geekmovie.db`,
		`./data&_foreign_keys=OFF/geekmovie.db`,
		`./data&mode=memory/geekmovie.db`,
		`./data dir/geekmovie.db`,
		`./data%20literal/geekmovie.db`,
	}

	for _, p := range paths {
		dsn := buildDSN(p)

		// Split the DSN the way SQLite's URI parser does: everything after the
		// first '?' is the query, and the '#' fragment must not exist because the
		// path was escaped.
		beforeFragment, _, hasFragment := strings.Cut(dsn, "#")
		if hasFragment {
			t.Errorf("buildDSN(%q) = %q still contains a raw '#'; SQLite would truncate the path there", p, dsn)
		}
		pathPart, query, hasQuery := strings.Cut(beforeFragment, "?")
		if !hasQuery {
			t.Fatalf("buildDSN(%q) = %q has no query", p, dsn)
		}
		if !strings.HasPrefix(pathPart, "file:") {
			t.Errorf("buildDSN(%q) = %q does not use the file: scheme", p, dsn)
		}

		// The path must decode back to exactly the input.
		decodedPath, err := url.PathUnescape(strings.TrimPrefix(pathPart, "file:"))
		if err != nil {
			t.Errorf("buildDSN(%q) = %q has an unparsable escaped path: %v", p, dsn, err)
		} else if decodedPath != p {
			t.Errorf("buildDSN(%q) = %q, whose path decodes to %q", p, dsn, decodedPath)
		}

		// And the query must be only the expected connection settings, in every case.
		values, err := url.ParseQuery(query)
		if err != nil {
			t.Fatalf("buildDSN(%q) = %q: query does not parse: %v", p, dsn, err)
		}
		want := map[string]string{
			"_journal_mode": "WAL",
			"_busy_timeout": "5000",
			"_txlock":       "immediate",
			"_synchronous":  "NORMAL",
			"_foreign_keys": "ON",
		}
		if len(values) != len(want) {
			t.Errorf("buildDSN(%q) has parameters %v, want exactly %v", p, values, want)
		}
		for k, v := range want {
			if values.Get(k) != v {
				t.Errorf("buildDSN(%q): %s = %q, want %q", p, k, values.Get(k), v)
			}
		}
	}
}

// TestBuildDSNKeepsRelativePathsRelative guards the compatibility half: a
// relative DATA_DIR has always been resolved against the working directory, and
// the "file:///" form that a naive url.URL would produce turns it into an
// absolute path at the filesystem root.
func TestBuildDSNKeepsRelativePathsRelative(t *testing.T) {
	if got := buildDSN("./data/geekmovie.db"); !strings.HasPrefix(got, "file:./data/") {
		t.Errorf("buildDSN(./data/geekmovie.db) = %q; a relative path must stay relative", got)
	}
	if got := buildDSN("/app/data/geekmovie.db"); !strings.HasPrefix(got, "file:/app/data/") {
		t.Errorf("buildDSN(/app/data/geekmovie.db) = %q; want the classic single-slash absolute form", got)
	}
}

// TestOpenHonoursAPathThatContainsDSNSeparators is the end-to-end proof: the file
// the DSN names is the file that is opened, and the security pragmas are in
// force. The old string-concatenated DSN opened "./data" instead of
// "./data#backup" here, without an error.
func TestOpenHonoursAPathThatContainsDSNSeparators(t *testing.T) {
	base := t.TempDir()
	dirs := []string{
		"plain",
		"data#backup",
		"data?_foreign_keys=OFF",
		"data&mode=memory",
		"data&_foreign_keys=OFF",
	}

	for _, d := range dirs {
		t.Run(d, func(t *testing.T) {
			path := filepath.Join(base, d, "geekmovie.db")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}

			db, err := Open(path)
			if err != nil {
				t.Fatalf("Open(%q): %v", path, err)
			}
			defer db.Close()

			if _, err := db.Exec(`CREATE TABLE probe (id INTEGER PRIMARY KEY)`); err != nil {
				t.Fatalf("write: %v", err)
			}

			// The database really is the one we asked for: the file exists, and it
			// is the one holding the row. With the old DSN a '#' in the directory
			// name silently opened base/plain instead, and this file would not
			// exist at all.
			if _, err := os.Stat(path); err != nil {
				t.Errorf("the database file is not where it was asked for: %v", err)
			}

			// Foreign keys are per-connection, so this only proves something if
			// the pragma is actually applied by the DSN we build.
			var fk int
			if err := db.Get(&fk, "PRAGMA foreign_keys"); err != nil {
				t.Fatalf("read foreign_keys: %v", err)
			}
			if fk != 1 {
				t.Errorf("PRAGMA foreign_keys = %d, want 1: the DSN must not let the path swallow the pragma", fk)
			}

			// And it is not an in-memory database wearing the file's name.
			var journal string
			if err := db.Get(&journal, "PRAGMA journal_mode"); err != nil {
				t.Fatalf("read journal_mode: %v", err)
			}
			if !strings.EqualFold(journal, "wal") {
				t.Errorf("PRAGMA journal_mode = %q, want wal", journal)
			}
		})
	}
}
