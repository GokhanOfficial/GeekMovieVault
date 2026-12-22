package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"golang.org/x/sync/errgroup"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/integrations"
	"geekmovievault/internal/middleware"
)

const (
	trackingNextEpisodeBudget      = 3 * time.Second
	trackingNextEpisodeCallTimeout = 2 * time.Second
	trackingListHydrateBudget      = 3500 * time.Millisecond
	trackingListHydrateCallTimeout = 2500 * time.Millisecond
	trackingListHydrateMaxSync     = 36
	trackingBgHydrateTimeout       = 60 * time.Second
	trackingBgHydrateCallTimeout   = 3 * time.Second
	trackingBgHydrateMaxItems      = 300
	trackingBgHydrateMaxProgress   = 50
	trackingOAuthCallbackTimeout   = 20 * time.Second

	trackingDefaultContinueLimit = 20
	// trackingContinueMinBatch keeps a nearly full page behind a run of finished
	// series from resolving them one request round at a time.
	trackingContinueMinBatch = 8
	trackingMaxContinueLimit = 50
)

var (
	trackingServiceFactoryMu sync.RWMutex
	trackingServiceFactory   = func(db *sqlx.DB) *integrations.Service {
		return integrations.NewService(db)
	}
)

func (h *Handler) TrackingService() *integrations.Service {
	if h.Tracking != nil {
		return h.Tracking
	}
	trackingServiceFactoryMu.RLock()
	fn := trackingServiceFactory
	trackingServiceFactoryMu.RUnlock()
	svc := *fn(h.DB)
	svc.SyncBase = h.SyncBase
	store := *svc.Store
	svc.Store = &store
	if c := h.Config; c != nil {
		svc.Store.SetClients(integrations.ClientCredentials{ID: c.TraktClientID, Secret: c.TraktClientSecret}, integrations.ClientCredentials{ID: c.SimklClientID, Secret: c.SimklClientSecret})
	}
	svc.AfterPull = h.enqueueMetadataHydration
	svc.SeriesChanged = func(_ context.Context, userID int, changed map[string]integrations.ListItem) {
		pool := h.background()
		pool.submit("tracking_reconcile_series", 10*time.Minute, func(ctx context.Context) error {
			h.reconcilePulledSeries(ctx, userID, changed, &store, pool)
			return nil
		})
	}
	return &svc
}

func (h *Handler) trackingReady(w http.ResponseWriter) bool {
	if h == nil || h.DB == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeTrackingUnavailable, "Tracking storage unavailable")
		return false
	}
	return true
}

func pathParam(r *http.Request, names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(r.PathValue(n)); v != "" {
			return v
		}
	}
	return ""
}

// GetContinueWatching handles GET /api/user/continue-watching.
// ListIntegrations handles GET /api/user/integrations.
// Returns masked statuses for trakt, simkl, and mdblist — never raw secrets.
func (h *Handler) ListIntegrations(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	svc := h.TrackingService()
	statuses, err := svc.Views(r.Context(), user.ID)
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"integrations": statuses,
	})
}

// SaveIntegration handles PUT /api/user/integrations/{provider}.
// Empty secret fields preserve any existing stored secrets.
func (h *Handler) SaveIntegration(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	if !integrations.ValidProvider(provider) {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidProvider, "Provider must be trakt, simkl, or mdblist")
		return
	}

	var req struct {
		APIKey       string `json:"api_key"`
		APISecret    string `json:"api_secret"`
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		RedirectURI  string `json:"redirect_uri"`
		Username     string `json:"username"`
		Enabled      *bool  `json:"enabled"`
	}
	if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil {
		httputil.BadRequest(w, r, err)
		return
	}

	svc := h.TrackingService()
	save := svc.Store.SaveApplication
	if req.Enabled != nil && req.APIKey == "" && req.APISecret == "" {
		save = svc.Store.SaveIntegration
	}
	status, err := save(r.Context(), user.ID, provider, integrations.IntegrationSaveInput{
		APIKey:       req.APIKey,
		APISecret:    req.APISecret,
		AccessToken:  req.AccessToken,
		RefreshToken: req.RefreshToken,
		RedirectURI:  req.RedirectURI,
		Username:     req.Username,
		Enabled:      req.Enabled,
	})
	if errors.Is(err, integrations.ErrInvalidInput) {
		writeIntegrationError(w, 400, strings.TrimPrefix(err.Error(), integrations.ErrInvalidInput.Error()+": "))
		return
	}
	if err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	view, err := svc.View(r.Context(), user.ID, status)
	if err != nil {
		httputil.ErrorCode(w, 500, httputil.CodeDatabaseError, "Database error")
		return
	}
	httputil.JSON(w, http.StatusOK, map[string]any{
		"integration": view,
	})
}

// DeleteIntegrationCredentials reverts to the server application.
func (h *Handler) DeleteIntegrationCredentials(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, 401, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}
	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	svc := h.TrackingService()
	status, err := svc.Store.RemoveCredentials(r.Context(), user.ID, provider)
	if errors.Is(err, integrations.ErrInvalidProvider) {
		httputil.ErrorCode(w, 400, httputil.CodeUnsupportedIntegration, "Yalnızca Trakt ve SIMKL desteklenir")
		return
	}
	if err != nil {
		httputil.ErrorCode(w, 500, httputil.CodeDatabaseError, "Database error")
		return
	}
	view, err := svc.View(r.Context(), user.ID, status)
	if err != nil {
		httputil.ErrorCode(w, 500, httputil.CodeDatabaseError, "Database error")
		return
	}
	httputil.JSON(w, 200, view)
}

// DeleteIntegration handles DELETE /api/user/integrations/{provider}.
// Best-effort revokes upstream tokens and preserves personal OAuth application credentials.
func (h *Handler) DeleteIntegration(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	if !integrations.ValidProvider(provider) {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidProvider, "Provider must be trakt, simkl, or mdblist")
		return
	}

	svc := h.TrackingService()
	if err := svc.RevokeAndDeleteIntegration(r.Context(), user.ID, provider); err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Database error")
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// SyncIntegration handles POST /api/user/integrations/{provider}/sync.
func (h *Handler) SyncIntegration(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	if !integrations.ValidProvider(provider) {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidProvider, "Provider must be trakt, simkl, or mdblist")
		return
	}

	status, retry, err := h.TrackingService().Kick(r.Context(), user.ID, provider, integrations.Manual)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeServerShutdown, "Sunucu kapanıyor")
		} else if errors.Is(err, integrations.ErrNotConfigured) {
			httputil.ErrorCode(w, 400, httputil.CodeIntegrationInactive, "Integration not connected or disabled")
		} else {
			httputil.ErrorCode(w, 500, httputil.CodeSyncStartFailed, "Could not start sync")
		}
		return
	}
	if retry > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		httputil.JSON(w, 429, map[string]any{"code": httputil.CodeSyncCooldown, "error": "Yeniden eşitlemek için bekleyin", "retry_after": retry})
		return
	}
	httputil.JSON(w, 202, map[string]string{"status": status})
}

func (h *Handler) TouchIntegrations(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, 401, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if h.DB != nil {
		if err := h.TrackingService().TouchUser(user.ID); err != nil {
			httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeServerShutdown, "Sunucu kapanıyor")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) IntegrationUnmatched(w http.ResponseWriter, r *http.Request) {
	h.integrationData(w, r, false)
}
func (h *Handler) RetryIntegrationOutbox(w http.ResponseWriter, r *http.Request) {
	h.integrationData(w, r, true)
}
func (h *Handler) integrationData(w http.ResponseWriter, r *http.Request, retry bool) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, 401, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}
	p := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	if !integrations.ValidProvider(p) {
		httputil.ErrorCode(w, 400, httputil.CodeInvalidProvider, "Invalid provider")
		return
	}
	store := h.TrackingService().Store
	if retry {
		count, err := store.RetryDead(r.Context(), user.ID, p)
		if err != nil {
			httputil.ErrorCode(w, 500, httputil.CodeDatabaseError, "Database error")
			return
		}
		httputil.JSON(w, 200, map[string]int64{"retried": count})
		return
	}
	items, err := store.Unmatched(r.Context(), user.ID, p)
	if err != nil {
		httputil.ErrorCode(w, 500, httputil.CodeDatabaseError, "Database error")
		return
	}
	httputil.JSON(w, 200, items)
}

// StartIntegrationOAuth handles POST /api/user/integrations/{provider}/oauth/start.
// Initiates the per-user OAuth2 Authorization Code flow (with PKCE S256)
// using a server-derived callback redirect_uri on the request's own host.
func (h *Handler) StartIntegrationOAuth(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	if provider != integrations.ProviderTrakt && provider != integrations.ProviderSimkl {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeUnsupportedOauthProvider, "OAuth flow is only supported for trakt and simkl")
		return
	}

	var req struct {
		APIKey      string `json:"api_key"`
		APISecret   string `json:"api_secret"`
		RedirectURI string `json:"redirect_uri"`
	}
	if r.Body != nil {
		if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
			httputil.BadRequest(w, r, err)
			return
		}
	}

	redirectURI, err := h.resolveOAuthCallbackURL(r, provider, req.RedirectURI)
	if err != nil {
		writeIntegrationError(w, http.StatusBadRequest, err.Error())
		return
	}

	svc := h.TrackingService()
	resp, err := svc.StartOAuth(r.Context(), user.ID, provider, req.APIKey, req.APISecret, redirectURI)
	if err != nil {
		if errors.Is(err, integrations.ErrNotConfigured) || errors.Is(err, integrations.ErrInvalidInput) {
			writeIntegrationError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeIntegrationError(w, http.StatusBadGateway, err.Error())
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]any{
		"authorize_url": resp.AuthorizeURL,
		"redirect_uri":  resp.RedirectURI,
		"provider":      resp.Provider,
	})
}

// IntegrationOAuthCallback handles GET /api/auth/callback/{provider}.
// Public endpoint authenticated by the single-use OAuth2 state token. Always
// redirects to /settings with status=connected or status=error (never leaks secrets).
func (h *Handler) IntegrationOAuthCallback(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	if provider != integrations.ProviderTrakt && provider != integrations.ProviderSimkl {
		redirectOAuthError(w, r, provider, httputil.CodeInvalidProvider, httputil.CodeInvalidProvider)
		return
	}
	if h == nil || h.DB == nil {
		redirectOAuthError(w, r, provider, "storage_unavailable", httputil.CodeTrackingUnavailable)
		return
	}

	q := r.URL.Query()
	if errCode := strings.TrimSpace(q.Get("error")); errCode != "" {
		reason := strings.TrimSpace(q.Get("error_description"))
		if reason == "" {
			reason = errCode
		}
		redirectOAuthError(w, r, provider, reason, httputil.CodeOauthFailed)
		return
	}

	code := strings.TrimSpace(q.Get("code"))
	state := strings.TrimSpace(q.Get("state"))
	if code == "" || state == "" {
		redirectOAuthError(w, r, provider, httputil.CodeMissingCodeOrState, httputil.CodeMissingCodeOrState)
		return
	}

	cbCtx, cancel := context.WithTimeout(r.Context(), trackingOAuthCallbackTimeout)
	defer cancel()

	svc := h.TrackingService()
	if _, err := svc.CompleteOAuthCallback(cbCtx, provider, code, state); err != nil {
		reason := httputil.CodeOauthExchangeFailed
		reasonCode := reason
		switch {
		case errors.Is(err, integrations.ErrInvalidOAuthState):
			reason = httputil.CodeInvalidOrExpiredState
			reasonCode = reason
		case errors.Is(err, integrations.ErrNotConfigured):
			reason = "not_configured"
			reasonCode = httputil.CodeIntegrationNotConfigured
		default:
			if safe := sanitizeOAuthRedirectReason(err.Error()); safe != "" {
				reason = safe
			}
		}
		redirectOAuthError(w, r, provider, reason, reasonCode)
		return
	}

	http.Redirect(w, r, "/settings?integration="+url.QueryEscape(provider)+"&status=connected", http.StatusFound)
}

func (h *Handler) resolveOAuthCallbackURL(r *http.Request, provider, clientRedirectURI string) (string, error) {
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return "", errors.New("request host is required to build OAuth redirect_uri")
	}

	expectedPath := "/api/auth/callback/" + provider
	clientRedirectURI = strings.TrimSpace(clientRedirectURI)
	if clientRedirectURI != "" {
		u, err := url.Parse(clientRedirectURI)
		if err != nil {
			return "", errors.New("invalid redirect_uri")
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", errors.New("redirect_uri must be a clean http(s) callback URL")
		}
		if !strings.EqualFold(u.Host, host) || u.Path != expectedPath {
			return "", fmt.Errorf("redirect_uri must match this host and path %s", expectedPath)
		}
		return u.String(), nil
	}

	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if h != nil && h.Config != nil && h.Config.TrustProxy {
		if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto != "" {
			if idx := strings.IndexByte(proto, ','); idx >= 0 {
				proto = strings.TrimSpace(proto[:idx])
			}
			switch strings.ToLower(proto) {
			case "https":
				scheme = "https"
			case "http":
				scheme = "http"
			}
		}
	}
	return fmt.Sprintf("%s://%s%s", scheme, host, expectedPath), nil
}

func redirectOAuthError(w http.ResponseWriter, r *http.Request, provider, reason, reasonCode string) {
	safeReason := sanitizeOAuthRedirectReason(reason)
	if safeReason == "" {
		safeReason = httputil.CodeOauthFailed
	}
	target := "/settings?integration=" + url.QueryEscape(provider) + "&status=error&reason=" + url.QueryEscape(safeReason) + "&reason_code=" + url.QueryEscape(reasonCode)
	http.Redirect(w, r, target, http.StatusFound)
}

func sanitizeOAuthRedirectReason(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 120 {
		s = s[:120]
	}
	return strings.TrimSpace(s)
}

// enqueueMetadataHydration runs a bounded background job to fill missing TMDB
// posters, backdrops, ratings, and years for a user's synced list items and
// watch_progress rows.
func (h *Handler) enqueueMetadataHydration(userID int) {
	if h == nil || h.DB == nil || h.Catalog == nil || userID <= 0 {
		return
	}
	svc := h.TrackingService()
	pool := h.background()
	pool.submit("tracking_hydrate_metadata", trackingBgHydrateTimeout, func(ctx context.Context) error {
		missingItems, _ := svc.Store.ListMissingMetadataListItems(ctx, userID, trackingBgHydrateMaxItems)
		missingProg, _ := svc.Store.ListMissingArtworkProgress(ctx, userID, trackingBgHydrateMaxProgress)
		if len(missingItems) == 0 && len(missingProg) == 0 {
			return nil
		}

		type mediaTargets struct {
			mediaID   string
			mediaType string
			listItems []integrations.ListItem
			progItems []integrations.ProgressItem
		}
		byMedia := make(map[string]*mediaTargets)
		order := make([]string, 0, len(missingItems)+len(missingProg))
		for _, it := range missingItems {
			t, ok := byMedia[it.MediaID]
			if !ok {
				t = &mediaTargets{mediaID: it.MediaID, mediaType: it.MediaType}
				byMedia[it.MediaID] = t
				order = append(order, it.MediaID)
			}
			t.listItems = append(t.listItems, it)
		}
		for _, pr := range missingProg {
			t, ok := byMedia[pr.MediaID]
			if !ok {
				t = &mediaTargets{mediaID: pr.MediaID, mediaType: pr.MediaType}
				byMedia[pr.MediaID] = t
				order = append(order, pr.MediaID)
			}
			t.progItems = append(t.progItems, pr)
		}

		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(4)
		for _, mid := range order {
			if gctx.Err() != nil {
				break
			}
			target := byMedia[mid]
			g.Go(func() error {
				parsedID, ok := catalog.ParseID(target.mediaID)
				if !ok {
					return nil
				}
				var item catalog.MediaItem
				var have bool
				if cached, hit := h.cachedMedia(target.mediaID, target.mediaType); hit {
					needBackdrop := len(target.progItems) > 0 && cached.Backdrop == ""
					if cached.Poster != "" && cached.VoteAverage > 0 && !needBackdrop {
						item = cached
						have = true
					}
				}
				if !have {
					if !pool.acquireLookup(gctx) {
						return nil
					}
					callCtx, callCancel := context.WithTimeout(gctx, trackingBgHydrateCallTimeout)
					detail, derr := h.Catalog.Detail(callCtx, parsedID)
					callCancel()
					pool.releaseLookup()
					if derr != nil {
						return nil
					}
					item = detail.MediaItem
					if item.ID == "" {
						item.ID = parsedID.String()
					}
					if !item.Type.Valid() {
						item.Type = parsedID.Type
					}
					h.cacheMedia(item)
				}
				if err := svc.Store.HydrateMetadata(gctx, userID, target.listItems, target.progItems, item); err != nil && gctx.Err() == nil {
					slog.Warn("could not hydrate tracking metadata", "media_id", target.mediaID, "err", err)
				}
				return nil
			})
		}
		_ = g.Wait()
		return nil
	})
}

// IntegrationDeviceCode handles POST /api/user/integrations/{provider}/device-code.
func (h *Handler) IntegrationDeviceCode(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	if provider != integrations.ProviderTrakt && provider != integrations.ProviderSimkl {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeUnsupportedDeviceProvider, "Device code flow is only supported for trakt and simkl")
		return
	}

	var req struct {
		APIKey    string `json:"api_key"`
		APISecret string `json:"api_secret"`
	}
	if r.Body != nil {
		if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
			httputil.BadRequest(w, r, err)
			return
		}
	}

	svc := h.TrackingService()
	resp, err := svc.StartDeviceAuth(r.Context(), user.ID, provider, req.APIKey, req.APISecret)
	if err != nil {
		if errors.Is(err, integrations.ErrNotConfigured) || errors.Is(err, integrations.ErrInvalidInput) {
			writeIntegrationError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeIntegrationError(w, http.StatusBadGateway, err.Error())
		return
	}

	httputil.JSON(w, http.StatusOK, resp)
}

// IntegrationDevicePoll handles POST /api/user/integrations/{provider}/device-poll.
func (h *Handler) IntegrationDevicePoll(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Not authenticated")
		return
	}
	if !h.trackingReady(w) {
		return
	}

	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	if provider != integrations.ProviderTrakt && provider != integrations.ProviderSimkl {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeUnsupportedDeviceProvider, "Device poll flow is only supported for trakt and simkl")
		return
	}

	var req struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		APIKey     string `json:"api_key"`
		APISecret  string `json:"api_secret"`
	}
	if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil {
		httputil.BadRequest(w, r, err)
		return
	}

	code := strings.TrimSpace(req.DeviceCode)
	if code == "" {
		code = strings.TrimSpace(req.UserCode)
	}
	if code == "" {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeDeviceCodeRequired, "device_code or user_code is required")
		return
	}

	svc := h.TrackingService()
	result, status, err := svc.PollDeviceAuth(r.Context(), user.ID, provider, code, req.APIKey, req.APISecret)
	if err != nil {
		if errors.Is(err, integrations.ErrInvalidInput) || errors.Is(err, integrations.ErrNotConfigured) {
			writeIntegrationError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeIntegrationError(w, http.StatusBadGateway, err.Error())
		return
	}

	view, err := svc.View(r.Context(), user.ID, status)
	if err != nil {
		httputil.ErrorCode(w, 500, httputil.CodeDatabaseError, "Database error")
		return
	}
	httputil.JSON(w, http.StatusOK, map[string]any{
		"status":      result.Status,
		"username":    result.Username,
		"message":     result.Message,
		"integration": view,
	})
}

func writeIntegrationError(w http.ResponseWriter, status int, message string) {
	code, params := integrations.ErrorInfo(message)
	httputil.ErrorParams(w, status, code, message, params)
}
