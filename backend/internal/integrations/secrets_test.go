package integrations

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

const testSecretsKey = "integration-test-key-0123456789-abcdefghijk"

type storedSecrets struct {
	APIKey       string `db:"api_key"`
	APISecret    string `db:"api_secret"`
	AccessToken  string `db:"access_token"`
	RefreshToken string `db:"refresh_token"`
}

func rawSecrets(t *testing.T, db *sqlx.DB, userID int, provider string) storedSecrets {
	t.Helper()
	var row storedSecrets
	if err := db.Get(&row, `SELECT api_key, api_secret, access_token, refresh_token FROM user_integrations
		WHERE user_id = ? AND provider = ?`, userID, provider); err != nil {
		t.Fatal(err)
	}
	return row
}

func TestCredentialsAreEncryptedAtRest(t *testing.T) {
	db, uid := openIntegrationTestDB(t)
	s := NewStore(db)
	s.SetEncryptionKey(testSecretsKey)
	soon := time.Now().Add(time.Hour)
	input := IntegrationSaveInput{APIKey: "client", APISecret: "client-secret", AccessToken: "access", RefreshToken: "refresh", TokenExpiresAt: &soon}
	if _, err := s.SaveIntegration(t.Context(), uid, ProviderTrakt, input); err != nil {
		t.Fatal(err)
	}

	raw := rawSecrets(t, db, uid, ProviderTrakt)
	for _, value := range []string{raw.APIKey, raw.APISecret, raw.AccessToken, raw.RefreshToken} {
		if !strings.HasPrefix(value, sealedPrefix) {
			t.Errorf("stored as %q, want it encrypted", value)
		}
	}
	check := func(name string, c IntegrationConfig) {
		t.Helper()
		if c.APIKey != "client" || c.APISecret != "client-secret" || c.AccessToken != "access" || c.RefreshToken != "refresh" {
			t.Errorf("%s returned %+v", name, c)
		}
	}
	one, err := s.GetIntegration(t.Context(), uid, ProviderTrakt)
	if err != nil {
		t.Fatal(err)
	}
	check("GetIntegration", *one)
	enabled, err := s.ListEnabledIntegrations(t.Context(), uid)
	if err != nil || len(enabled) != 1 {
		t.Fatalf("ListEnabledIntegrations = %v, %v", enabled, err)
	}
	check("ListEnabledIntegrations", enabled[0])
	expiring, err := s.ListExpiringIntegrations(t.Context(), 24*time.Hour)
	if err != nil || len(expiring) != 1 {
		t.Fatalf("ListExpiringIntegrations = %v, %v", expiring, err)
	}
	check("ListExpiringIntegrations", expiring[0])
	statuses, err := s.ListIntegrations(t.Context(), uid)
	if err != nil || !statuses[0].Connected || strings.Contains(statuses[0].AccessTokenMasked, "enc") {
		t.Errorf("ListIntegrations = %+v, %v", statuses, err)
	}

	// Queries test these columns for the empty string.
	if _, err := s.SaveIntegration(t.Context(), uid, ProviderMDBList, IntegrationSaveInput{APIKey: "key"}); err != nil {
		t.Fatal(err)
	}
	if raw := rawSecrets(t, db, uid, ProviderMDBList); raw.AccessToken != "" || raw.RefreshToken != "" {
		t.Errorf("empty tokens stored as %+v", raw)
	}
}

func TestSealStoredCredentialsMigratesPlainText(t *testing.T) {
	db, uid := openIntegrationTestDB(t)
	old := NewStore(db)
	const token = "plain-text-access-token-of-an-older-release"
	for _, p := range []string{ProviderTrakt, ProviderSimkl} {
		if _, err := old.SaveIntegration(t.Context(), uid, p, IntegrationSaveInput{APIKey: "client", APISecret: "s", AccessToken: token, RefreshToken: "refresh"}); err != nil {
			t.Fatal(err)
		}
	}
	if rawSecrets(t, db, uid, ProviderTrakt).AccessToken != token {
		t.Fatal("without a key the store must keep working as before")
	}

	s := NewStore(db)
	s.SetEncryptionKey(testSecretsKey)
	// A row nobody migrated yet is still readable.
	if c, err := s.GetIntegration(t.Context(), uid, ProviderTrakt); err != nil || c.AccessToken != token {
		t.Fatalf("plain text row = %+v, %v", c, err)
	}
	if n, err := s.SealStoredCredentials(t.Context()); err != nil || n != 2 {
		t.Fatalf("SealStoredCredentials = %d, %v, want 2", n, err)
	}
	for _, p := range []string{ProviderTrakt, ProviderSimkl} {
		if raw := rawSecrets(t, db, uid, p); !strings.HasPrefix(raw.AccessToken, sealedPrefix) || !strings.HasPrefix(raw.APIKey, sealedPrefix) {
			t.Errorf("%s still holds %+v", p, raw)
		}
		if c, err := s.GetIntegration(t.Context(), uid, p); err != nil || c.AccessToken != token || c.RefreshToken != "refresh" {
			t.Errorf("%s = %+v, %v", p, c, err)
		}
	}
	if n, err := s.SealStoredCredentials(t.Context()); err != nil || n != 0 {
		t.Errorf("second run = %d, %v, want nothing to do", n, err)
	}

	var path string
	if err := db.Get(&path, "SELECT file FROM pragma_database_list WHERE name = 'main'"); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(path + "*")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(content, []byte(token)) {
			t.Errorf("%s still contains the plain text token", filepath.Base(file))
		}
	}
}

func TestStoredCredentialsNeedTheirKeyAndPlace(t *testing.T) {
	db, uid := openIntegrationTestDB(t)
	s := NewStore(db)
	s.SetEncryptionKey(testSecretsKey)
	if _, err := s.SaveIntegration(t.Context(), uid, ProviderTrakt, IntegrationSaveInput{APIKey: "client", AccessToken: "access", RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}
	before := rawSecrets(t, db, uid, ProviderTrakt)
	for name, key := range map[string]string{"another key": "x" + testSecretsKey, "no key": ""} {
		other := NewStore(db)
		other.SetEncryptionKey(key)
		if _, err := other.SealStoredCredentials(t.Context()); !errors.Is(err, ErrSecretsKey) {
			t.Errorf("%s: SealStoredCredentials = %v, want ErrSecretsKey", name, err)
		}
		if _, err := other.SaveIntegration(t.Context(), uid, ProviderTrakt, IntegrationSaveInput{Username: "x"}); !errors.Is(err, ErrSecretsKey) {
			t.Errorf("%s: SaveIntegration = %v, want ErrSecretsKey", name, err)
		}
	}
	if after := rawSecrets(t, db, uid, ProviderTrakt); after != before {
		t.Error("a server with the wrong key changed the stored credentials")
	}

	// Moved to another column, a ciphertext is worthless.
	db.MustExec("UPDATE user_integrations SET access_token = refresh_token")
	if _, err := s.GetIntegration(t.Context(), uid, ProviderTrakt); !errors.Is(err, ErrSecretsKey) {
		t.Errorf("a swapped ciphertext opened: %v", err)
	}
	db.MustExec("UPDATE user_integrations SET access_token = ?", sealedPrefix+"not base64!")
	if _, err := s.GetIntegration(t.Context(), uid, ProviderTrakt); !errors.Is(err, ErrSecretsKey) {
		t.Errorf("a damaged value = %v", err)
	}
}

// A user could otherwise store a value that stops the server from starting later.
func TestPlainTextStoreRefusesValuesThatLookEncrypted(t *testing.T) {
	db, uid := openIntegrationTestDB(t)
	s := NewStore(db)
	if _, err := s.SaveApplication(t.Context(), uid, ProviderMDBList, IntegrationSaveInput{APIKey: sealedPrefix + "x"}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("SaveApplication = %v, want ErrInvalidInput", err)
	}
	if n, err := s.SealStoredCredentials(t.Context()); err != nil || n != 0 {
		t.Errorf("SealStoredCredentials = %d, %v", n, err)
	}
	s.SetEncryptionKey(testSecretsKey)
	if _, err := s.SaveApplication(t.Context(), uid, ProviderMDBList, IntegrationSaveInput{APIKey: sealedPrefix + "x"}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.GetIntegration(t.Context(), uid, ProviderMDBList); err != nil || c.APIKey != sealedPrefix+"x" {
		t.Errorf("with a key = %+v, %v", c, err)
	}
}
