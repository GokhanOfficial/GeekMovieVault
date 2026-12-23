package integrations

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Tracker credentials are stored as sealedPrefix + base64(nonce || AES-256-GCM output).
// An empty value stays empty, because queries test for it, and a value without the
// prefix is one that an earlier release, or a server without a key, stored as is.

const (
	sealedPrefix = "enc:v1:"
	// secretsKeyPurpose is part of the key: changing it makes every stored value unreadable.
	secretsKeyPurpose = "geekmovievault/integration-secrets/v1"
)

// ErrSecretsKey reports stored credentials that the configured key cannot open.
var ErrSecretsKey = errors.New("stored integration credentials cannot be decrypted with INTEGRATIONS_ENC_KEY")

type secretBox struct{ aead cipher.AEAD }

func newSecretBox(key string) *secretBox {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(secretsKeyPurpose))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		panic(err) // only a wrong key length, and a SHA-256 sum always fits
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err) // only a block size other than AES's
	}
	return &secretBox{aead}
}

// SetEncryptionKey makes the store encrypt credentials from here on. An empty key
// leaves them as they are.
func (s *Store) SetEncryptionKey(key string) {
	s.secrets = nil
	if key != "" {
		s.secrets = newSecretBox(key)
	}
}

// secretContext ties a value to its place, so that a ciphertext copied to another
// account, provider or column does not open there.
func secretContext(userID int, provider, column string) []byte {
	return fmt.Appendf(nil, "%d\n%s\n%s", userID, provider, column)
}

func (s *Store) seal(userID int, provider, column, value string) (string, error) {
	switch {
	case value == "":
		return "", nil
	case s.secrets != nil:
		sealed := s.secrets.aead.Seal(nil, nil, []byte(value), secretContext(userID, provider, column))
		return sealedPrefix + base64.RawStdEncoding.EncodeToString(sealed), nil
	case strings.HasPrefix(value, sealedPrefix):
		// Stored as is, it would read as a ciphertext nobody can open.
		return "", fmt.Errorf("%w: geçersiz anahtar değeri", ErrInvalidInput)
	default:
		return value, nil
	}
}

func (s *Store) open(userID int, provider, column, stored string) (string, error) {
	encoded, sealed := strings.CutPrefix(stored, sealedPrefix)
	if !sealed {
		return stored, nil
	}
	if s.secrets == nil {
		return "", ErrSecretsKey
	}
	raw, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return "", ErrSecretsKey
	}
	value, err := s.secrets.aead.Open(nil, nil, raw, secretContext(userID, provider, column))
	if err != nil {
		return "", ErrSecretsKey
	}
	return string(value), nil
}

// secretColumns names the credential fields of c by their column.
func (c *IntegrationConfig) secretColumns() map[string]*string {
	return map[string]*string{
		"api_key": &c.APIKey, "api_secret": &c.APISecret,
		"access_token": &c.AccessToken, "refresh_token": &c.RefreshToken,
	}
}

// openRow decrypts a row read from the database in place.
func (s *Store) openRow(c *IntegrationConfig) error {
	c.storedRefresh = c.RefreshToken
	for column, field := range c.secretColumns() {
		value, err := s.open(c.UserID, c.Provider, column, *field)
		if err != nil {
			return fmt.Errorf("%s %s: %w", c.Provider, column, err)
		}
		*field = value
	}
	return nil
}

// sealRow returns a copy of c with its credentials ready to be stored.
func (s *Store) sealRow(c IntegrationConfig) (IntegrationConfig, error) {
	for column, field := range c.secretColumns() {
		value, err := s.seal(c.UserID, c.Provider, column, *field)
		if err != nil {
			return IntegrationConfig{}, err
		}
		*field = value
	}
	return c, nil
}

// SealStoredCredentials encrypts what an earlier release stored as plain text and
// returns how many accounts that changed. It must run before anything else uses the
// store: it also proves that the key opens every row, and a server that went on with
// the wrong key would report each account as broken and let users overwrite it.
func (s *Store) SealStoredCredentials(ctx context.Context) (int, error) {
	conn, err := s.db.Connx(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	// Without this the plain text stays readable in the freed parts of the file.
	if _, err := conn.ExecContext(ctx, "PRAGMA secure_delete = ON"); err != nil {
		return 0, err
	}
	tx, err := conn.BeginTxx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var rows []IntegrationConfig
	if err := tx.SelectContext(ctx, &rows, `SELECT user_id, provider, api_key, api_secret, access_token, refresh_token
		FROM user_integrations`); err != nil {
		return 0, fmt.Errorf("read integration credentials: %w", err)
	}
	changed := 0
	for _, row := range rows {
		plain := false
		for _, field := range row.secretColumns() {
			plain = plain || *field != "" && !strings.HasPrefix(*field, sealedPrefix)
		}
		if err := s.openRow(&row); err != nil {
			return 0, fmt.Errorf("user %d: %w", row.UserID, err)
		}
		if s.secrets == nil || !plain {
			continue
		}
		sealed, err := s.sealRow(row)
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE user_integrations SET api_key=?, api_secret=?, access_token=?, refresh_token=?
			WHERE user_id=? AND provider=?`, sealed.APIKey, sealed.APISecret, sealed.AccessToken, sealed.RefreshToken,
			row.UserID, row.Provider); err != nil {
			return 0, fmt.Errorf("encrypt integration credentials: %w", err)
		}
		changed++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if changed > 0 {
		// The old pages are still in the write-ahead log.
		if _, err := conn.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			return changed, err
		}
	}
	return changed, nil
}
