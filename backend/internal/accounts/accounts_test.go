package accounts

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"

	"geekmovievault/internal/database"
	"geekmovievault/internal/kratos"
)

// newDB holds three accounts from before Kratos: user 1 with a legacy subject and a
// library, user 2 known by email only, user 3 still waiting for approval.
func newDB(t *testing.T) *sqlx.DB {
	t.Helper()
	db, err := sqlx.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "a.db")+"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=ON")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(6)
	if err := database.Migrate(db); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO users (id, username, password_hash, display_name) VALUES (1,'user-1','','One'),(2,'user-2','','Two'),(3,'user-3','','Three')`)
	db.MustExec(`INSERT INTO kratos_identities (user_id, legacy_subject, email, approved) VALUES
		(1,'sub-1','user-1@example.com',1),(2,NULL,'user-2@example.com',1),(3,'sub-3','user-3@example.com',0)`)
	db.MustExec(`INSERT INTO favorites (user_id, media_id, media_type) VALUES (1,'tmdb:movie:1','movie'),(1,'tmdb:movie:2','movie')`)
	return db
}

func identity(id, legacy, email string) *kratos.Identity {
	return &kratos.Identity{ID: id, LegacyID: legacy, Email: email, EmailVerified: true}
}

func resolve(t *testing.T, db *sqlx.DB, id *kratos.Identity, admin bool) (userID int, approved, isAdmin bool) {
	t.Helper()
	user, approved, err := Resolve(context.Background(), db, id, admin)
	if err != nil {
		t.Fatal(err)
	}
	return user.ID, approved, user.IsAdmin
}

func count(t *testing.T, db *sqlx.DB, query string, args ...any) (n int) {
	t.Helper()
	if err := db.Get(&n, query, args...); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestExistingAccountsAreLinkedOnceWithTheirData(t *testing.T) {
	db := newDB(t)
	// The legacy id wins even after the address changed.
	if id, approved, _ := resolve(t, db, identity("k-1", "sub-1", "renamed@example.com"), false); id != 1 || !approved {
		t.Errorf("legacy id: user %d approved %v, want 1 true", id, approved)
	}
	if id, approved, _ := resolve(t, db, identity("k-2", "sub-unknown", "user-2@example.com"), false); id != 2 || !approved {
		t.Errorf("email: user %d approved %v, want 2 true", id, approved)
	}
	if id, approved, _ := resolve(t, db, identity("k-3", "sub-3", ""), false); id != 3 || approved {
		t.Errorf("pending account: user %d approved %v, want 3 false", id, approved)
	}
	// From now on the identity id alone decides.
	if id, _, _ := resolve(t, db, identity("k-1", "", "user-2@example.com"), false); id != 1 {
		t.Errorf("a linked identity moved to user %d", id)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM users"); n != 3 {
		t.Errorf("%d users, want 3", n)
	}
	if n := count(t, db, "SELECT COUNT(*) FROM favorites WHERE user_id = 1"); n != 2 {
		t.Errorf("%d favourites left, want 2", n)
	}
	var email string
	if err := db.Get(&email, "SELECT email FROM kratos_identities WHERE user_id = 1"); err != nil || email != "user-2@example.com" {
		t.Errorf("email = %q (%v), want the current address", email, err)
	}
}

// TestAccountsAreNotTakenOver lists the ways one person's address or id could lead
// to another person's library.
func TestAccountsAreNotTakenOver(t *testing.T) {
	unverified := identity("k-x", "", "user-2@example.com")
	unverified.EmailVerified = false
	for name, tc := range map[string]struct {
		prepare  string
		identity *kratos.Identity
	}{
		"unverified address":              {"", unverified},
		"address of another legacy user":  {"", identity("k-x", "sub-9", "user-1@example.com")},
		"already claimed by email":        {"UPDATE kratos_identities SET identity_id = 'k-2' WHERE user_id = 2", identity("k-x", "", "user-2@example.com")},
		"already claimed by legacy id":    {"UPDATE kratos_identities SET identity_id = 'k-1' WHERE user_id = 1", identity("k-x", "sub-1", "")},
		"address shared by two accounts":  {"UPDATE kratos_identities SET email = 'user-2@example.com' WHERE user_id = 3", identity("k-x", "", "user-2@example.com")},
		"username trait of somebody else": {"", &kratos.Identity{ID: "k-x", Username: "user-1", Email: "new@example.com", EmailVerified: true}},
		"empty address":                   {"UPDATE kratos_identities SET email = '' WHERE user_id = 2", identity("k-x", "", "")},
	} {
		t.Run(name, func(t *testing.T) {
			db := newDB(t)
			if tc.prepare != "" {
				db.MustExec(tc.prepare)
			}
			id, approved, admin := resolve(t, db, tc.identity, false)
			if id <= 3 || approved || admin {
				t.Errorf("user %d approved %v admin %v, want a new pending account", id, approved, admin)
			}
			if again, _, _ := resolve(t, db, tc.identity, false); again != id {
				t.Errorf("the second request got user %d, the first %d", again, id)
			}
		})
	}
}

func TestParallelFirstRequestsLinkOnce(t *testing.T) {
	for name, id := range map[string]*kratos.Identity{
		"existing": identity("k-1", "sub-1", "user-1@example.com"),
		"new":      identity("k-new", "", "new@example.com"),
	} {
		t.Run(name, func(t *testing.T) {
			db := newDB(t)
			var wg sync.WaitGroup
			var mu sync.Mutex
			seen := map[int]bool{}
			for range 20 {
				wg.Go(func() {
					user, _, err := Resolve(context.Background(), db, id, false)
					if err != nil {
						t.Error(err)
						return
					}
					mu.Lock()
					defer mu.Unlock()
					seen[user.ID] = true
				})
			}
			wg.Wait()
			if len(seen) != 1 {
				t.Errorf("parallel requests saw users %v, want one", seen)
			}
			if n := count(t, db, "SELECT COUNT(*) FROM kratos_identities WHERE identity_id = ?", id.ID); n != 1 {
				t.Errorf("%d rows for one identity", n)
			}
		})
	}
}

// TestBecomingAdminApprovesOnce: the first administrator has nobody to approve
// them, but a revocation must survive the next request.
func TestBecomingAdminApprovesOnce(t *testing.T) {
	db := newDB(t)
	root := identity("k-root", "", "root@example.com")
	id, approved, admin := resolve(t, db, root, true)
	if !approved || !admin {
		t.Fatalf("approved %v admin %v, want both", approved, admin)
	}
	db.MustExec("UPDATE kratos_identities SET approved = 0 WHERE user_id = ?", id)
	if _, approved, admin := resolve(t, db, root, true); approved || admin {
		t.Errorf("approved %v admin %v after a revocation, want neither", approved, admin)
	}
	db.MustExec("UPDATE kratos_identities SET approved = 1 WHERE user_id = ?", id)
	if _, approved, admin := resolve(t, db, root, false); !approved || admin {
		t.Errorf("approved %v admin %v after losing the role, want an ordinary account", approved, admin)
	}
}

func TestResolveReportsADatabaseFailure(t *testing.T) {
	db := newDB(t)
	_ = db.Close()
	if user, _, err := Resolve(context.Background(), db, identity("k-1", "sub-1", ""), true); err == nil || user != nil {
		t.Errorf("user %v err %v, want an error", user, err)
	}
}
