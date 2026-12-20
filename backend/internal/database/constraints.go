package database

import (
	"errors"

	"github.com/mattn/go-sqlite3"
)

// IsUniqueViolation reports whether err is SQLite's UNIQUE/PRIMARY KEY
// constraint failure, as opposed to any other database error.
//
// The distinction is the point. A caller that answers "this username is already
// taken" for *every* INSERT/UPDATE error also answers it for a full disk, a
// read-only filesystem, an exhausted connection pool and a foreign-key
// violation — all of which arrive at the operator as a naming conflict, with the
// obvious next action (rename the user), which changes nothing.
//
// sqlite3.Error is matched on the *extended* code, because the primary one
// (SQLITE_CONSTRAINT) is shared by every constraint: UNIQUE is 2067 and
// SQLITE_CONSTRAINT_FOREIGNKEY is 787, so checking only the primary code
// reintroduces exactly the conflation this removes.
//
// It lives in package database rather than in the HTTP layer because two
// unrelated callers need it, and a second copy of this function is a second
// thing to keep in sync: the admin API (on user creation and rename) and the
// startup admin reconciliation in cmd/server, which renames the sole
// administrator when ADMIN_USERNAME changes.
func IsUniqueViolation(err error) bool {
	var serr sqlite3.Error
	if !errors.As(err, &serr) {
		return false
	}
	if serr.Code != sqlite3.ErrConstraint {
		return false
	}
	return serr.ExtendedCode == sqlite3.ErrConstraintUnique ||
		serr.ExtendedCode == sqlite3.ErrConstraintPrimaryKey
}
