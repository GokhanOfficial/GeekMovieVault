// Package accounts maps Kratos identities to local user rows.
package accounts

import (
	"context"
	"database/sql"
	"errors"
	"log"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/kratos"
	"geekmovievault/internal/models"
)

type account struct {
	models.User
	Email    string `db:"email"`
	Approved bool   `db:"approved"`
	WasAdmin bool   `db:"was_admin"`
}

const selectAccount = `SELECT users.*, k.email, k.approved, k.is_admin AS was_admin
	FROM users JOIN kratos_identities k ON k.user_id = users.id WHERE k.identity_id = ?`

// Resolve returns the local user behind an identity and whether an administrator
// has approved it. isAdmin is the live decision for this session.
//
// An identity seen for the first time takes over the account it belonged to
// before Kratos, so its library, history and approval stay; otherwise it gets a
// new account that waits for approval.
func Resolve(ctx context.Context, db *sqlx.DB, identity *kratos.Identity, isAdmin bool) (*models.User, bool, error) {
	var acc account
	err := db.GetContext(ctx, &acc, selectAccount, identity.ID)
	if errors.Is(err, sql.ErrNoRows) {
		acc, err = link(ctx, db, identity)
	}
	if err != nil {
		return nil, false, err
	}

	if acc.Email != identity.Email || acc.WasAdmin != isAdmin {
		// Becoming an administrator approves the account: nobody else may be left to
		// do it. Only the change counts, so a later revocation stays in force.
		promoted := isAdmin && !acc.WasAdmin
		if _, err := db.ExecContext(ctx, `UPDATE kratos_identities SET email = ?, is_admin = ?, approved = approved OR ?
			WHERE identity_id = ?`, identity.Email, isAdmin, promoted, identity.ID); err != nil {
			return nil, false, err
		}
		acc.Approved = acc.Approved || promoted
	}

	user := acc.User
	user.IsAdmin = isAdmin && acc.Approved
	return &user, acc.Approved, nil
}

// link binds the identity to an existing account, or creates one, in a single
// transaction.
func link(ctx context.Context, db *sqlx.DB, identity *kratos.Identity) (account, error) {
	var acc account
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return acc, err
	}
	defer func() { _ = tx.Rollback() }()

	// The first statement is a write on purpose: SQLite then serialises the
	// parallel requests of a first page load. Only unclaimed rows can match, and
	// an ambiguous match claims nothing.
	bind := func(match string, arg any) (bool, error) {
		result, err := tx.ExecContext(ctx, `UPDATE kratos_identities SET identity_id = ?, linked_at = CURRENT_TIMESTAMP
			WHERE identity_id IS NULL AND `+match+` = ?
			AND NOT EXISTS (SELECT 1 FROM kratos_identities WHERE identity_id = ?)
			AND (SELECT COUNT(*) FROM kratos_identities WHERE identity_id IS NULL AND `+match+` = ?) = 1`,
			identity.ID, arg, identity.ID, arg)
		if err != nil {
			return false, err
		}
		count, err := result.RowsAffected()
		return count == 1, err
	}
	bound, err := bind("legacy_subject", sql.NullString{String: identity.LegacyID, Valid: identity.LegacyID != ""})
	if err != nil {
		return acc, err
	}
	if !bound && identity.Email != "" {
		// An address can be reassigned. A row that names another legacy identity than
		// this one therefore stays with its owner.
		var conflicting bool
		if identity.LegacyID != "" {
			if err := tx.GetContext(ctx, &conflicting, `SELECT EXISTS (SELECT 1 FROM kratos_identities
				WHERE identity_id IS NULL AND lower(email) = ? AND legacy_subject <> ?)`, identity.Email, identity.LegacyID); err != nil {
				return acc, err
			}
		}
		if identity.EmailVerified && !conflicting {
			if bound, err = bind("lower(email)", identity.Email); err != nil {
				return acc, err
			}
		}
	}

	err = tx.GetContext(ctx, &acc, selectAccount, identity.ID)
	created := errors.Is(err, sql.ErrNoRows)
	if created {
		display := identity.Email
		for _, name := range []string{identity.Name, identity.Username} {
			if name != "" {
				display = name
				break
			}
		}
		// The identity id keeps the local username unique; a trait could collide with
		// an account that belongs to somebody else.
		var userID int
		if err := tx.GetContext(ctx, &userID, `INSERT INTO users (username, password_hash, display_name, created_at)
			VALUES (?, '', ?, CURRENT_TIMESTAMP) RETURNING id`, "kratos-"+identity.ID, display); err != nil {
			return acc, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO kratos_identities (user_id, identity_id, email, linked_at)
			VALUES (?, ?, ?, CURRENT_TIMESTAMP)`, userID, identity.ID, identity.Email); err != nil {
			return acc, err
		}
		err = tx.GetContext(ctx, &acc, selectAccount, identity.ID)
	}
	if err != nil {
		return acc, err
	}
	if err := tx.Commit(); err != nil {
		return acc, err
	}
	switch {
	case created:
		log.Printf("accounts: created user %d for a new identity", acc.ID)
	case bound:
		log.Printf("accounts: linked existing user %d to its Kratos identity", acc.ID)
	}
	return acc, nil
}
