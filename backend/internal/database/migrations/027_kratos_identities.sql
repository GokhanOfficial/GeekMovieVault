-- Ory Kratos replaces the OIDC client. Every account row is carried over with its
-- approval; identity_id is filled in once, on the owner's first Kratos sign-in,
-- by legacy_subject or by verified email (see internal/accounts).
CREATE TABLE kratos_identities (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    identity_id TEXT UNIQUE,
    legacy_subject TEXT,
    email TEXT NOT NULL,
    approved INTEGER NOT NULL DEFAULT 0 CHECK (approved IN (0, 1)),
    -- As of the last sign-in, for display in the admin panel only. Access is always
    -- decided from the live session.
    is_admin INTEGER NOT NULL DEFAULT 0 CHECK (is_admin IN (0, 1)),
    linked_at DATETIME
);

INSERT INTO kratos_identities (user_id, legacy_subject, email, approved)
SELECT user_id, subject, lower(trim(email)), approved FROM oidc_accounts;

DROP TABLE oidc_accounts;

-- Local password sign-in is gone, so its hashes only add risk.
UPDATE users SET password_hash = '' WHERE password_hash <> '';
