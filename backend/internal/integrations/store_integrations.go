package integrations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// --- External Integrations ---

// GetIntegration returns the raw IntegrationConfig for (userID, provider),
// or (nil, nil) if the user has not configured this provider.
func (s *Store) GetIntegration(ctx context.Context, userID int, provider string) (*IntegrationConfig, error) {
	cfg, err := s.stored(ctx, userID, provider)
	if cfg != nil {
		s.resolve(cfg)
	}
	return cfg, err
}

func (s *Store) stored(ctx context.Context, userID int, provider string) (*IntegrationConfig, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("database not initialized")
	}
	if !ValidProvider(provider) {
		return nil, ErrInvalidProvider
	}
	return s.storedIntegration(ctx, s.db, userID, provider)
}

func (s *Store) storedIntegration(ctx context.Context, q sqlx.QueryerContext, userID int, provider string) (*IntegrationConfig, error) {
	var cfg IntegrationConfig
	err := sqlx.GetContext(ctx, q, &cfg, `
		SELECT user_id, provider, api_key, api_secret, access_token, refresh_token,
		       token_lifetime_seconds,token_expires_at, redirect_uri, username, enabled, last_sync_at, last_error, updated_at
		FROM user_integrations
		WHERE user_id = ? AND provider = ?`,
		userID, provider,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get integration %s: %w", provider, err)
	}
	if err := s.openRow(&cfg); err != nil {
		return nil, fmt.Errorf("get integration: %w", err)
	}
	return &cfg, nil
}

// ListIntegrations returns masked IntegrationStatus for all supported providers
// (trakt, simkl, mdblist) in stable order. Raw secrets are NEVER returned.
func (s *Store) ListIntegrations(ctx context.Context, userID int) ([]IntegrationStatus, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("database not initialized")
	}
	var rows []IntegrationConfig
	err := s.db.SelectContext(ctx, &rows, `
		SELECT user_id, provider, api_key, api_secret, access_token, refresh_token,
		       token_lifetime_seconds,token_expires_at, redirect_uri, username, enabled, last_sync_at, last_error, updated_at
		FROM user_integrations
		WHERE user_id = ?`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list integrations: %w", err)
	}
	byProvider := make(map[string]IntegrationConfig, len(rows))
	for _, r := range rows {
		if err := s.openRow(&r); err != nil {
			return nil, fmt.Errorf("list integrations: %w", err)
		}
		s.resolve(&r)
		byProvider[r.Provider] = r
	}
	out := make([]IntegrationStatus, 0, len(AllProviders))
	for _, p := range AllProviders {
		if cfg, ok := byProvider[p]; ok {
			out = append(out, cfg.Status())
		} else {
			cfg := IntegrationConfig{Provider: p, Enabled: true}
			s.resolve(&cfg)
			out = append(out, cfg.Status())
		}
	}
	return out, nil
}

// ListEnabledIntegrations returns raw configs for all enabled providers owned by userID.
func (s *Store) ListEnabledIntegrations(ctx context.Context, userID int) ([]IntegrationConfig, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("database not initialized")
	}
	var rows []IntegrationConfig
	err := s.db.SelectContext(ctx, &rows, `
		SELECT user_id, provider, api_key, api_secret, access_token, refresh_token,
		       token_lifetime_seconds,token_expires_at, redirect_uri, username, enabled, last_sync_at, last_error, updated_at
		FROM user_integrations
		WHERE user_id = ? AND enabled = 1`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list enabled integrations: %w", err)
	}
	for i := range rows {
		if err := s.openRow(&rows[i]); err != nil {
			return nil, fmt.Errorf("list enabled integrations: %w", err)
		}
		s.resolve(&rows[i])
	}
	return rows, nil
}

// ListExpiringIntegrations returns all enabled integrations across all users
// that have a refresh_token, client credentials, and a token_expires_at within
// the provided duration (including already expired tokens).
func (s *Store) ListExpiringIntegrations(ctx context.Context, within time.Duration) ([]IntegrationConfig, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("database not initialized")
	}
	var rows []IntegrationConfig
	err := s.db.SelectContext(ctx, &rows, `
		SELECT user_id, provider, api_key, api_secret, access_token, refresh_token,
		       token_lifetime_seconds,token_expires_at, redirect_uri, username, enabled, last_sync_at, last_error, updated_at
		FROM user_integrations
		WHERE enabled = 1
		  AND refresh_token != ''
		  AND provider IN ('trakt','simkl')
		  AND token_expires_at IS NOT NULL`,
	)
	if err != nil {
		return nil, fmt.Errorf("list expiring integrations: %w", err)
	}
	now := s.now()
	out := make([]IntegrationConfig, 0, len(rows))
	for _, r := range rows {
		if err := s.openRow(&r); err != nil {
			// One damaged account must not stop the others from being refreshed.
			slog.Warn("integration skipped", "user_id", r.UserID, "err", err)
			continue
		}
		s.resolve(&r)
		if r.APIKey != "" && r.TokenExpiresAt != nil && !r.TokenExpiresAt.After(now.Add(min(within, r.refreshWindow()))) {
			out = append(out, r)
		}
	}
	return out, nil
}

// SaveIntegration merges internal token and settings updates. Blank secrets
// preserve the previous secret only while the application stays the same.
func (s *Store) SaveIntegration(ctx context.Context, userID int, provider string, input IntegrationSaveInput) (IntegrationStatus, error) {
	lock := s.appLock(userID, provider)
	lock.Lock()
	defer lock.Unlock()
	return s.save(ctx, userID, provider, input, saveFields)
}

func (s *Store) save(ctx context.Context, userID int, provider string, input IntegrationSaveInput, action credentialAction) (IntegrationStatus, error) {
	if s == nil || s.db == nil {
		return IntegrationStatus{}, errors.New("database not initialized")
	}
	if !ValidProvider(provider) {
		return IntegrationStatus{}, ErrInvalidProvider
	}

	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return IntegrationStatus{}, err
	}
	defer func() { _ = tx.Rollback() }()
	// Acquire the SQLite write lock before reading credentials to avoid a stale snapshot.
	if _, err = tx.ExecContext(ctx, "UPDATE user_integrations SET enabled=enabled WHERE 0"); err != nil {
		return IntegrationStatus{}, err
	}
	existing, err := s.storedIntegration(ctx, tx, userID, provider)
	if err != nil {
		return IntegrationStatus{}, err
	}

	cfg := IntegrationConfig{
		UserID:   userID,
		Provider: provider,
		Enabled:  true,
	}
	if existing != nil {
		cfg = *existing
	}

	changed, err := cfg.applyClient(input, action)
	if err != nil {
		return IntegrationStatus{}, err
	}
	if action == disconnect || changed && existing != nil {
		// Reuse the disconnect triggers and foreign-key cascades atomically.
		if _, err = tx.ExecContext(ctx, "DELETE FROM user_integrations WHERE user_id=? AND provider=?", userID, provider); err != nil {
			return IntegrationStatus{}, err
		}
		if action == disconnect && (cfg.APIKey == "" || provider == ProviderMDBList) {
			return EmptyStatus(provider), tx.Commit()
		}
		if existing != nil && (existing.AccessToken != "" || existing.RefreshToken != "") {
			input.AccessToken, input.RefreshToken, input.Username = "", "", ""
			input.TokenExpiresAt = nil
		}
		cfg = IntegrationConfig{UserID: userID, Provider: provider, Enabled: cfg.Enabled, APIKey: cfg.APIKey, APISecret: cfg.APISecret, RedirectURI: cfg.RedirectURI}
	}
	if v := strings.TrimSpace(input.AccessToken); v != "" {
		cfg.AccessToken = v
	}
	if v := strings.TrimSpace(input.RefreshToken); v != "" {
		cfg.RefreshToken = v
	}
	if input.TokenExpiresAt != nil {
		t := input.TokenExpiresAt.UTC()
		cfg.TokenExpiresAt = &t
		if input.Lifetime > 0 {
			cfg.Lifetime = input.Lifetime
		}
	}
	if v := strings.TrimSpace(input.RedirectURI); v != "" {
		cfg.RedirectURI = v
	}
	if v := strings.TrimSpace(input.Username); v != "" {
		cfg.Username = v
	}
	if input.Enabled != nil {
		cfg.Enabled = *input.Enabled
	}

	enabledInt := 0
	if cfg.Enabled {
		enabledInt = 1
	}

	sealed, err := s.sealRow(cfg)
	if err != nil {
		return IntegrationStatus{}, err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO user_integrations (
			user_id, provider, api_key, api_secret, access_token, refresh_token,
			token_lifetime_seconds,token_expires_at, redirect_uri, username, enabled, last_error, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, provider) DO UPDATE SET
			api_key          = excluded.api_key,
			api_secret       = excluded.api_secret,
			access_token     = excluded.access_token,
			refresh_token    = excluded.refresh_token,
			token_lifetime_seconds=excluded.token_lifetime_seconds,token_expires_at = excluded.token_expires_at,
			redirect_uri     = excluded.redirect_uri,
			username         = excluded.username,
			enabled          = excluded.enabled,
			last_error       = '',
			updated_at       = CURRENT_TIMESTAMP`,
		userID, provider, sealed.APIKey, sealed.APISecret, sealed.AccessToken, sealed.RefreshToken,
		cfg.Lifetime, cfg.TokenExpiresAt, cfg.RedirectURI, cfg.Username, enabledInt,
	)
	if err != nil {
		return IntegrationStatus{}, fmt.Errorf("save integration %s: %w", provider, err)
	}

	saved, err := s.storedIntegration(ctx, tx, userID, provider)
	if err != nil {
		return IntegrationStatus{}, err
	}
	if err = tx.Commit(); err != nil {
		return IntegrationStatus{}, err
	}
	s.resolve(saved)
	return saved.Status(), nil
}

// RecordSyncResult updates last_sync_at, username, and last_error after a sync run.
func (s *Store) RecordSyncResult(ctx context.Context, userID int, provider, username string, syncErr error, secrets ...string) error {
	if s == nil || s.db == nil {
		return errors.New("database not initialized")
	}
	if syncErr != nil {
		errText := SanitizeError(syncErr, secrets...)
		_, err := s.db.ExecContext(ctx, `
			UPDATE user_integrations
			SET last_error = ?, updated_at = CURRENT_TIMESTAMP
			WHERE user_id = ? AND provider = ?`,
			errText, userID, provider,
		)
		return err
	}

	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		UPDATE user_integrations
		SET username     = CASE WHEN ? != '' THEN ? ELSE username END,
		    last_sync_at = ?,
		    last_error   = '',
		    updated_at   = CURRENT_TIMESTAMP
		WHERE user_id = ? AND provider = ?`,
		username, username, now, userID, provider,
	)
	return err
}

// DeleteIntegration removes credentials for (userID, provider).
func (s *Store) DeleteIntegration(ctx context.Context, userID int, provider string) error {
	if s == nil || s.db == nil {
		return errors.New("database not initialized")
	}
	if !ValidProvider(provider) {
		return ErrInvalidProvider
	}
	_, err := s.db.ExecContext(ctx,
		"DELETE FROM user_integrations WHERE user_id = ? AND provider = ?",
		userID, provider,
	)
	return err
}
