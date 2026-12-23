package integrations

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// Service orchestrates local tracking persistence and Trakt / SIMKL / MDBList
// synchronization, OAuth2 authorization, token auto-refresh, and push operations.
type Service struct {
	tasks         *tasks
	AfterPull     func(int)
	SeriesChanged func(context.Context, int, map[string]ListItem)
	// SyncBase is cancelled on server shutdown, independently of HTTP callers.
	SyncBase      context.Context
	Store         *Store
	Trakt         *TraktClient
	Simkl         *SimklClient
	MDBList       *MDBListClient
	OAuthStates   *OAuthStateStore
	refreshLocker *tokenRefreshLocker
}

// NewService creates a Service backed by db with default bounded HTTP clients
// and shared OAuth state store / per-user token refresh locker.
func NewService(db *sqlx.DB) *Service {
	return &Service{tasks: &tasks{},
		Store:         NewStore(db),
		Trakt:         NewTraktClient(),
		Simkl:         NewSimklClient(),
		MDBList:       NewMDBListClient(),
		OAuthStates:   defaultOAuthStateStore,
		refreshLocker: defaultTokenRefreshLocker,
	}
}

func (s *Service) oauthStates() *OAuthStateStore {
	if s != nil && s.OAuthStates != nil {
		return s.OAuthStates
	}
	return defaultOAuthStateStore
}

func (s *Service) locker() *tokenRefreshLocker {
	if s != nil && s.refreshLocker != nil {
		return s.refreshLocker
	}
	return defaultTokenRefreshLocker
}

// EnsureValidToken checks whether the user's token for provider needs renewal
// (either because forceRefresh is true or token_expires_at is within 15 minutes).
// Calls are serialized per (userID, provider) and re-read DB state under lock so
// concurrent goroutines never double-spend Trakt's rotating refresh tokens.
func (s *Service) EnsureValidToken(ctx context.Context, userID int, provider string, forceRefresh bool) (IntegrationConfig, error) {
	lock := s.Store.appLock(userID, provider)
	lock.RLock()
	defer lock.RUnlock()
	return s.ensureToken(ctx, userID, provider, forceRefresh, nil)
}

func (s *Service) ensureToken(ctx context.Context, userID int, provider string, forceRefresh bool, keeper *IntegrationConfig) (IntegrationConfig, error) {
	ctx = s.Store.quotaContext(ctx, userID, provider)
	if !ValidProvider(provider) {
		return IntegrationConfig{}, ErrInvalidProvider
	}

	unlock := s.locker().Lock(userID, provider)
	defer unlock()

	cfg, err := s.Store.GetIntegration(ctx, userID, provider)
	if err != nil {
		return IntegrationConfig{}, err
	}
	if cfg == nil {
		return IntegrationConfig{}, fmt.Errorf("%w: %s yapılandırılmamış", ErrNotConfigured, provider)
	}
	if provider != ProviderTrakt && provider != ProviderSimkl {
		return *cfg, nil
	}

	// Another caller may have already rotated the pair since the keeper scan.
	if keeper != nil && (!cfg.Enabled || cfg.RefreshToken != keeper.RefreshToken || cfg.AccessToken != keeper.AccessToken) {
		return *cfg, nil
	}
	needsRefresh := forceRefresh || (cfg.TokenExpiresAt != nil && cfg.TokenExpiresAt.Sub(s.Store.now()) <= min(tokenProactiveRefreshWindow, cfg.refreshWindow()))
	if !needsRefresh {
		return *cfg, nil
	}

	if cfg.RefreshToken == "" || cfg.APIKey == "" || (provider == ProviderSimkl && cfg.APISecret == "") {
		if forceRefresh {
			return *cfg, fmt.Errorf("%w: yenileme belirteci veya istemci anahtarı eksik", ErrUnauthorized)
		}
		return *cfg, nil
	}

	var tok OAuthTokenResponse
	switch provider {
	case ProviderSimkl:
		tok, err = s.Simkl.RefreshToken(ctx, cfg.APIKey, cfg.APISecret, cfg.RefreshToken)
	case ProviderTrakt:
		tok, err = s.Trakt.RefreshToken(ctx, cfg.APIKey, cfg.APISecret, cfg.RedirectURI, cfg.RefreshToken)
	}
	if err != nil {
		_ = s.Store.RecordSyncResult(ctx, userID, provider, "", err, cfg.APIKey, cfg.APISecret, cfg.AccessToken, cfg.RefreshToken)
		return *cfg, err
	}

	newRefresh := tok.RefreshToken
	if newRefresh == "" {
		newRefresh = cfg.RefreshToken
	}

	// A rotating refresh token has already been spent. Persist its replacement
	// even if the request was cancelled, without recreating a disconnected account.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	sealed, err := s.Store.sealRow(IntegrationConfig{UserID: userID, Provider: provider, AccessToken: tok.AccessToken, RefreshToken: newRefresh})
	if err != nil {
		return *cfg, err
	}
	res, err := s.Store.db.ExecContext(saveCtx, `UPDATE user_integrations SET access_token=?,refresh_token=?,token_expires_at=?,token_lifetime_seconds=?,last_error='',updated_at=CURRENT_TIMESTAMP
 WHERE user_id=? AND provider=? AND refresh_token=?`, sealed.AccessToken, sealed.RefreshToken, tok.ExpiresAt, tok.ExpiresIn, userID, provider, cfg.storedRefresh)
	if err != nil {
		return *cfg, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return *cfg, ErrNotConfigured
	}
	updated, err := s.Store.GetIntegration(ctx, userID, provider)
	if err != nil || updated == nil {
		cfg.AccessToken = tok.AccessToken
		cfg.RefreshToken = newRefresh
		cfg.TokenExpiresAt = tok.ExpiresAt
		cfg.LastError = ""
		return *cfg, err
	}
	return *updated, nil
}

// RefreshExpiringTokens proactively refreshes all enabled integrations whose
// token_expires_at falls within the given window (for background token keeping).
func (s *Service) RefreshExpiringTokens(ctx context.Context, within time.Duration) (refreshed int, failed int) {
	if s == nil || s.Store == nil {
		return 0, 0
	}
	expiring, err := s.Store.ListExpiringIntegrations(ctx, within)
	if err != nil {
		slog.Warn("list expiring integrations failed", "err", err)
		return 0, 0
	}
	for _, cfg := range expiring {
		if ctx.Err() != nil {
			break
		}
		if cfg.Provider != ProviderTrakt && cfg.Provider != ProviderSimkl {
			continue
		}
		lock := s.Store.appLock(cfg.UserID, cfg.Provider)
		lock.RLock()
		_, refreshErr := s.ensureToken(ctx, cfg.UserID, cfg.Provider, true, &cfg)
		lock.RUnlock()
		if refreshErr != nil {
			failed++
			slog.Warn("background token refresh failed",
				"user_id", cfg.UserID,
				"provider", cfg.Provider,
				"err", SanitizeError(refreshErr, cfg.APIKey, cfg.APISecret, cfg.AccessToken, cfg.RefreshToken))
			continue
		}
		refreshed++
	}
	return refreshed, failed
}

// StartOAuth persists supplied per-user client credentials and redirect_uri,
// generates a single-use state token (+ PKCE S256), and returns the
// provider's OAuth2 authorization URL.
func (s *Service) StartOAuth(ctx context.Context, userID int, provider, clientID, clientSecret, redirectURI string) (OAuthStartResponse, error) {
	if provider != ProviderTrakt && provider != ProviderSimkl {
		return OAuthStartResponse{}, fmt.Errorf("%w: OAuth yalnızca trakt ve simkl için desteklenir", ErrInvalidProvider)
	}

	lock := s.Store.appLock(userID, provider)
	lock.Lock()
	defer lock.Unlock()
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	redirectURI = strings.TrimSpace(redirectURI)

	action := saveFields
	if clientID != "" || clientSecret != "" {
		action = saveApp
	}
	if clientID != "" || clientSecret != "" || redirectURI != "" {
		if _, err := s.Store.save(ctx, userID, provider, IntegrationSaveInput{
			APIKey:      clientID,
			APISecret:   clientSecret,
			RedirectURI: redirectURI,
		}, action); err != nil {
			return OAuthStartResponse{}, err
		}
	}

	cfg, err := s.Store.GetIntegration(ctx, userID, provider)
	if err != nil {
		return OAuthStartResponse{}, err
	}
	if cfg != nil {
		clientID, clientSecret = cfg.APIKey, cfg.APISecret
		if redirectURI == "" {
			redirectURI = cfg.RedirectURI
		}
	}

	if clientID == "" || (provider == ProviderSimkl && clientSecret == "") {
		return OAuthStartResponse{}, fmt.Errorf("%w: OAuth başlatmak için Client ID ve Client Secret gerekli", ErrNotConfigured)
	}
	if redirectURI == "" {
		return OAuthStartResponse{}, fmt.Errorf("%w: geçerli bir redirect_uri gerekli", ErrInvalidInput)
	}

	state, codeChallenge, err := s.oauthStates().create(userID, provider, redirectURI, true, clientID)
	if err != nil {
		return OAuthStartResponse{}, err
	}

	var authorizeURL string
	switch provider {
	case ProviderSimkl:
		authorizeURL = SimklAuthorizeURL(clientID, redirectURI, state, codeChallenge)
	case ProviderTrakt:
		authorizeURL = TraktAuthorizeURL(clientID, redirectURI, state, codeChallenge)
	}

	return OAuthStartResponse{
		Provider:     provider,
		AuthorizeURL: authorizeURL,
		RedirectURI:  redirectURI,
	}, nil
}

// CompleteOAuthCallback consumes the single-use OAuth state, exchanges the
// authorization code for access/refresh tokens, verifies the upstream user
// best-effort, and saves the connected integration.
func (s *Service) CompleteOAuthCallback(ctx context.Context, provider, code, state string) (IntegrationStatus, error) {
	if provider != ProviderTrakt && provider != ProviderSimkl {
		return EmptyStatus(provider), fmt.Errorf("%w: OAuth yalnızca trakt ve simkl için desteklenir", ErrInvalidProvider)
	}
	code = strings.TrimSpace(code)
	state = strings.TrimSpace(state)
	if code == "" || state == "" {
		return EmptyStatus(provider), fmt.Errorf("%w: yetkilendirme kodu veya state eksik", ErrInvalidInput)
	}

	pending, err := s.oauthStates().Consume(state, provider)
	if err != nil {
		return EmptyStatus(provider), err
	}

	lock := s.Store.appLock(pending.UserID, provider)
	lock.Lock()
	defer lock.Unlock()
	ctx = s.Store.quotaContext(ctx, pending.UserID, provider)
	cfg, err := s.Store.GetIntegration(ctx, pending.UserID, provider)
	if err != nil {
		return EmptyStatus(provider), err
	}
	if cfg == nil || cfg.APIKey == "" || (provider == ProviderSimkl && cfg.APISecret == "") {
		return EmptyStatus(provider), fmt.Errorf("%w: %s için Client ID ve Client Secret kayıtlı değil", ErrNotConfigured, provider)
	}

	if pending.clientID != cfg.APIKey {
		return EmptyStatus(provider), ErrInvalidOAuthState
	}
	var tok OAuthTokenResponse
	switch provider {
	case ProviderSimkl:
		tok, err = s.Simkl.ExchangeCode(ctx, cfg.APIKey, cfg.APISecret, pending.RedirectURI, code, pending.CodeVerifier)
	case ProviderTrakt:
		tok, err = s.Trakt.ExchangeCode(ctx, cfg.APIKey, cfg.APISecret, pending.RedirectURI, code, pending.CodeVerifier)
	}
	if err != nil {
		_ = s.Store.RecordSyncResult(ctx, pending.UserID, provider, "", err, cfg.APIKey, cfg.APISecret, code, pending.CodeVerifier)
		return cfg.Status(), fmt.Errorf("%s", SanitizeError(err, cfg.APIKey, cfg.APISecret, code, pending.CodeVerifier))
	}

	tempCfg := IntegrationConfig{
		UserID:         pending.UserID,
		Provider:       provider,
		APIKey:         cfg.APIKey,
		APISecret:      cfg.APISecret,
		AccessToken:    tok.AccessToken,
		RefreshToken:   tok.RefreshToken,
		TokenExpiresAt: tok.ExpiresAt,
		Lifetime:       tok.ExpiresIn,
		RedirectURI:    pending.RedirectURI,
	}
	username, _ := s.settings(ctx, tempCfg)

	enabled := true
	status, err := s.Store.save(ctx, pending.UserID, provider, IntegrationSaveInput{
		AccessToken:    tok.AccessToken,
		RefreshToken:   tok.RefreshToken,
		TokenExpiresAt: tok.ExpiresAt,
		Lifetime:       tok.ExpiresIn,
		RedirectURI:    pending.RedirectURI,
		Username:       username,
		Enabled:        &enabled,
	}, saveFields)
	if err != nil {
		return EmptyStatus(provider), err
	}
	s.startInitialPull(pending.UserID, provider)
	return status, nil
}

// RevokeAndDeleteIntegration best-effort revokes the upstream OAuth token before
// clearing the connection. Keep personal OAuth apps for reconnects.
func (s *Service) RevokeAndDeleteIntegration(ctx context.Context, userID int, provider string) error {
	ctx = s.Store.quotaContext(ctx, userID, provider)
	if !ValidProvider(provider) {
		return ErrInvalidProvider
	}

	lock := s.Store.appLock(userID, provider)
	lock.Lock()
	defer lock.Unlock()
	cfg, err := s.Store.GetIntegration(ctx, userID, provider)
	if err == nil && cfg != nil && cfg.APIKey != "" {
		tok := cfg.AccessToken
		if tok == "" {
			tok = cfg.RefreshToken
		}
		if tok != "" {
			revokeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			var revokeErr error
			switch provider {
			case ProviderSimkl:
				revokeErr = s.Simkl.RevokeToken(revokeCtx, cfg.APIKey, cfg.APISecret, tok)
			case ProviderTrakt:
				revokeErr = s.Trakt.RevokeToken(revokeCtx, cfg.APIKey, cfg.APISecret, tok)
			}
			cancel()
			if revokeErr != nil {
				slog.Warn("upstream token revoke failed during disconnect",
					"user_id", userID,
					"provider", provider,
					"err", SanitizeError(revokeErr, cfg.APIKey, cfg.APISecret, cfg.AccessToken, cfg.RefreshToken))
			}
		}
	}

	_, err = s.Store.save(ctx, userID, provider, IntegrationSaveInput{}, disconnect)
	return err
}

func (s *Service) syncProvider(ctx context.Context, userID int, provider string) (IntegrationStatus, SyncSummary, error) {
	lock := s.Store.appLock(userID, provider)
	lock.RLock()
	defer lock.RUnlock()
	cfg, err := s.Store.GetIntegration(ctx, userID, provider)
	if err != nil {
		return EmptyStatus(provider), SyncSummary{}, err
	}
	if cfg == nil || !cfg.Status().Connected {
		return EmptyStatus(provider), SyncSummary{}, fmt.Errorf("%w: %s yapılandırılmamış", ErrNotConfigured, provider)
	}

	// Retain the attempt time on failures without moving the successful cursor.
	if _, err = s.Store.db.ExecContext(ctx, `INSERT INTO integration_sync_state(user_id,provider,last_attempt_at)
 VALUES(?,?,?) ON CONFLICT(user_id,provider) DO UPDATE SET last_attempt_at=excluded.last_attempt_at`, userID, provider, s.Store.now().UTC().Format(time.RFC3339Nano)); err != nil {
		return cfg.Status(), SyncSummary{}, err
	}
	activeCfg := *cfg
	secrets := []string{activeCfg.APIKey, activeCfg.APISecret, activeCfg.AccessToken, activeCfg.RefreshToken}

	if provider == ProviderTrakt || provider == ProviderSimkl {
		if refreshed, rerr := s.ensureToken(ctx, userID, provider, false, nil); rerr == nil {
			activeCfg = refreshed
			secrets = append(secrets, activeCfg.AccessToken, activeCfg.RefreshToken)
		} else if activeCfg.TokenExpiresAt != nil && !time.Now().UTC().Before(*activeCfg.TokenExpiresAt) {
			updatedCfg, _ := s.Store.GetIntegration(ctx, userID, provider)
			status := activeCfg.Status()
			if updatedCfg != nil {
				status = updatedCfg.Status()
			}
			return status, SyncSummary{Provider: provider, SyncedAt: time.Now().UTC()}, fmt.Errorf("%s", SanitizeError(rerr, secrets...))
		}
	}

	watchlist, _, err := s.Store.EnsureDefaultLists(ctx, userID)
	if err != nil {
		return activeCfg.Status(), SyncSummary{}, err
	}

	runSync := func(runCfg IntegrationConfig) (SyncSummary, error) {
		sum := SyncSummary{
			Provider: provider,
			SyncedAt: s.Store.now().UTC(),
		}
		var runErr error
		switch provider {
		case ProviderTrakt, ProviderSimkl:
			runErr = s.pull(ctx, runCfg, watchlist.ID, &sum)
		case ProviderMDBList:
			runErr = s.syncMDBList(ctx, userID, runCfg, watchlist.ID, &sum)
			if runErr == nil {
				runErr = s.Store.savePullState(ctx, s.Store.db, runCfg, nil, true, pullResult{Added: sum.Watchlist}, sum.SyncedAt)
			}
		}
		return sum, runErr
	}

	summary, syncErr := runSync(activeCfg)
	if errors.Is(syncErr, ErrUnauthorized) && (provider == ProviderTrakt || provider == ProviderSimkl) && activeCfg.RefreshToken != "" {
		if refreshed, rerr := s.ensureToken(ctx, userID, provider, true, nil); rerr == nil {
			activeCfg = refreshed
			secrets = append(secrets, activeCfg.AccessToken, activeCfg.RefreshToken)
			summary, syncErr = runSync(activeCfg)
		}
	}

	if errors.Is(syncErr, errNoActivity) {
		_, err = s.Store.db.ExecContext(ctx, "UPDATE integration_sync_state SET last_checked_at=? WHERE user_id=? AND provider=?", s.Store.now().UTC().Format(time.RFC3339Nano), userID, provider)
		return activeCfg.Status(), summary, err
	}
	if recordErr := s.Store.RecordSyncResult(ctx, userID, provider, summary.Username, syncErr, secrets...); recordErr != nil && syncErr == nil {
		syncErr = recordErr
	}

	updatedCfg, getErr := s.Store.GetIntegration(ctx, userID, provider)
	status := activeCfg.Status()
	if getErr == nil && updatedCfg != nil {
		status = updatedCfg.Status()
	}

	if syncErr != nil {
		return status, summary, fmt.Errorf("%s", SanitizeError(syncErr, secrets...))
	}
	return status, summary, nil
}

func (s *Service) syncMDBList(ctx context.Context, userID int, cfg IntegrationConfig, watchlistID int, summary *SyncSummary) error {
	ctx = WithWatchImport(ctx, ProviderMDBList)
	username, err := s.MDBList.VerifyUser(ctx, cfg.APIKey)
	if err != nil {
		return err
	}
	summary.Username = username

	wl, err := s.MDBList.GetWatchlist(ctx, cfg.APIKey)
	if err != nil {
		return err
	}
	for _, item := range wl {
		if uerr := s.Store.UpsertListItem(ctx, watchlistID, item); uerr == nil {
			summary.Watchlist++
		}
	}

	lists, err := s.MDBList.GetUserLists(ctx, cfg.APIKey)
	if err != nil {
		return err
	}
	for _, ext := range lists {
		ul, uerr := s.Store.UpsertExternalList(ctx, userID, SourceMDBList, KindCollection, ext.ExternalID, ext.Slug, ext.Name)
		if uerr != nil {
			continue
		}
		if rerr := s.Store.ReplaceListItems(ctx, ul.ID, ext.Items); rerr != nil {
			continue
		}
		summary.Collections++
		summary.CollectionItems += len(ext.Items)
	}
	return nil
}

// StartDeviceAuth starts Trakt Device Code or SIMKL PIN linking.
func (s *Service) StartDeviceAuth(ctx context.Context, userID int, provider, clientID, clientSecret string) (DeviceCodeResponse, error) {
	ctx = s.Store.quotaContext(ctx, userID, provider)
	if provider != ProviderTrakt && provider != ProviderSimkl {
		return DeviceCodeResponse{}, fmt.Errorf("%w: cihaz kodu yalnızca trakt ve simkl için desteklenir", ErrInvalidProvider)
	}

	lock := s.Store.appLock(userID, provider)
	lock.Lock()
	defer lock.Unlock()
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)

	// Persist provided client ID/secret or load stored values.
	if clientID != "" || clientSecret != "" {
		if _, err := s.Store.save(ctx, userID, provider, IntegrationSaveInput{
			APIKey:    clientID,
			APISecret: clientSecret,
		}, saveApp); err != nil {
			return DeviceCodeResponse{}, err
		}
	}

	cfg, err := s.Store.GetIntegration(ctx, userID, provider)
	if err != nil {
		return DeviceCodeResponse{}, err
	}
	if clientID == "" {
		clientID = s.Store.clients[provider].ID
		if cfg != nil {
			clientID = cfg.APIKey
		}
	}
	if clientID == "" {
		return DeviceCodeResponse{}, fmt.Errorf("%w: önce Client ID kaydedin veya istek gövdesinde gönderin", ErrNotConfigured)
	}

	if provider == ProviderTrakt {
		return s.Trakt.RequestDeviceCode(ctx, clientID)
	}
	return s.Simkl.RequestDeviceCodeV2(ctx, clientID)
}

// PollDeviceAuth checks device/PIN authorization status and persists OAuth
// tokens on success.
func (s *Service) PollDeviceAuth(ctx context.Context, userID int, provider, code, clientID, clientSecret string) (DevicePollResult, IntegrationStatus, error) {
	ctx = s.Store.quotaContext(ctx, userID, provider)
	if provider != ProviderTrakt && provider != ProviderSimkl {
		return DevicePollResult{}, EmptyStatus(provider), fmt.Errorf("%w: cihaz kodu yalnızca trakt ve simkl için desteklenir", ErrInvalidProvider)
	}

	lock := s.Store.appLock(userID, provider)
	lock.Lock()
	defer lock.Unlock()
	cfg, err := s.Store.GetIntegration(ctx, userID, provider)
	if err != nil {
		return DevicePollResult{}, EmptyStatus(provider), err
	}
	if cfg == nil {
		cfg = &IntegrationConfig{Provider: provider}
		s.Store.resolve(cfg)
	}
	id, secret := strings.TrimSpace(clientID), strings.TrimSpace(clientSecret)
	if cfg.APIKey == "" && id != "" {
		if _, err = s.Store.save(ctx, userID, provider, IntegrationSaveInput{APIKey: id, APISecret: secret}, saveApp); err != nil {
			return DevicePollResult{}, EmptyStatus(provider), err
		}
		cfg.APIKey, cfg.APISecret = id, secret
	}
	if id != "" && id != cfg.APIKey {
		return DevicePollResult{}, EmptyStatus(provider), ErrInvalidInput
	}
	clientID, clientSecret = cfg.APIKey, cfg.APISecret
	if clientID == "" || (provider == ProviderSimkl && clientSecret == "") {
		return DevicePollResult{}, EmptyStatus(provider), ErrNotConfigured
	}
	var res DevicePollResult
	if provider == ProviderTrakt {
		res, err = s.Trakt.PollDeviceToken(ctx, clientID, clientSecret, code)
	} else {
		res, err = s.Simkl.PollDeviceTokenV2(ctx, clientID, clientSecret, code)
	}
	if err != nil {
		return DevicePollResult{}, cfg.Status(), err
	}

	if res.Status == "authorized" && res.AccessToken != "" {
		tempCfg := IntegrationConfig{
			UserID:         userID,
			Provider:       provider,
			APIKey:         clientID,
			APISecret:      clientSecret,
			AccessToken:    res.AccessToken,
			RefreshToken:   res.RefreshToken,
			TokenExpiresAt: res.ExpiresAt,
			Lifetime:       res.Lifetime,
		}
		username, _ := s.settings(ctx, tempCfg)
		res.Username = username

		enabled := true
		status, saveErr := s.Store.save(ctx, userID, provider, IntegrationSaveInput{
			AccessToken:    res.AccessToken,
			RefreshToken:   res.RefreshToken,
			TokenExpiresAt: res.ExpiresAt,
			Lifetime:       res.Lifetime,
			Username:       username,
			Enabled:        &enabled,
		}, saveFields)
		if saveErr != nil {
			return res, EmptyStatus(provider), saveErr
		}
		s.startInitialPull(userID, provider)
		return res, status, nil
	}

	return res, cfg.Status(), nil
}
