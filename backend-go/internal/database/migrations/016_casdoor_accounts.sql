CREATE TABLE oidc_accounts (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    issuer TEXT NOT NULL,
    subject TEXT,
    email TEXT NOT NULL,
    approved INTEGER NOT NULL DEFAULT 0 CHECK (approved IN (0, 1)),
    UNIQUE (issuer, subject)
);

CREATE UNIQUE INDEX oidc_unclaimed_email ON oidc_accounts (issuer, email)
    WHERE subject IS NULL;

UPDATE users SET is_admin = 0 WHERE is_admin <> 0;
