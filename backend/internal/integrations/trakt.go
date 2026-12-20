package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultTraktBaseURL      = "https://api.trakt.tv"
	defaultTraktAuthorizeURL = "https://auth.trakt.tv/oauth/authorize"
	traktOOBRedirectURI      = "urn:ietf:wg:oauth:2.0:oob"
)

// TraktAuthorizeURL constructs the Trakt API v2 authorization URL.
func TraktAuthorizeURL(clientID, redirectURI, state, challenge string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", strings.TrimSpace(clientID))
	q.Set("redirect_uri", strings.TrimSpace(redirectURI))
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	return defaultTraktAuthorizeURL + "?" + q.Encode()
}

// TraktClient talks to the Trakt API v2.
type TraktClient struct {
	BaseURL    string
	HTTPClient *http.Client
}

// NewTraktClient returns a TraktClient with bounded timeouts.
func NewTraktClient() *TraktClient {
	return &TraktClient{
		BaseURL:    defaultTraktBaseURL,
		HTTPClient: &http.Client{Timeout: defaultHTTPTimeout},
	}
}

func (c *TraktClient) baseURL() string {
	if c != nil && strings.TrimSpace(c.BaseURL) != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return defaultTraktBaseURL
}

func (c *TraktClient) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: defaultHTTPTimeout}
}

func (c *TraktClient) openJSON(ctx context.Context, method, path string, cfg IntegrationConfig, payload any) (*http.Response, error) {
	var bodyReader *bytes.Reader
	if payload != nil {
		if fields, ok := payload.(map[string]string); ok && fields["client_secret"] == "" {
			delete(fields, "client_secret")
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("trakt encode request: %w", err)
		}
		bodyReader = bytes.NewReader(raw)
	} else {
		bodyReader = bytes.NewReader(nil)
	}

	base := c.baseURL()
	if strings.HasPrefix(path, "/oauth/") && base == defaultTraktBaseURL {
		base = "https://auth.trakt.tv"
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("trakt build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("trakt-api-version", "2")
	req.Header.Set("User-Agent", "GeekMovieVault/1.0")
	if cfg.APIKey != "" {
		req.Header.Set("trakt-api-key", cfg.APIKey)
	}
	if cfg.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.AccessToken)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("trakt request failed: %s", SanitizeError(err, cfg.APIKey, cfg.APISecret, cfg.AccessToken, cfg.RefreshToken))
	}
	captureQuota(ctx, resp.Header)
	return resp, nil
}

func (c *TraktClient) doJSON(ctx context.Context, method, path string, cfg IntegrationConfig, payload any, out any) (int, []byte, error) {
	resp, err := c.openJSON(ctx, method, path, cfg, payload)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if method == http.MethodGet && resp.StatusCode == http.StatusTooManyRequests {
		return resp.StatusCode, nil, rateLimitError(resp.Header)
	}
	body, err := readBoundedBody(resp.Body, maxExternalBodyBytes)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("trakt read response: %w", err)
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 && out != nil && len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return resp.StatusCode, body, fmt.Errorf("trakt decode response: %w", err)
		}
	}
	return resp.StatusCode, body, nil
}

type traktIDs struct {
	Trakt int     `json:"trakt"`
	Slug  string  `json:"slug"`
	IMDb  string  `json:"imdb"`
	TMDB  flexInt `json:"tmdb"`
}

type traktMedia struct {
	Title string   `json:"title"`
	Year  flexInt  `json:"year"`
	IDs   traktIDs `json:"ids"`
}

// GetCustomLists pulls all user custom lists via GET /users/me/lists and
// GET /users/me/lists/{id}/items.
func (c *TraktClient) GetCustomLists(ctx context.Context, cfg IntegrationConfig) ([]ExternalList, error) {
	var rawLists []struct {
		Name string `json:"name"`
		IDs  struct {
			Trakt int    `json:"trakt"`
			Slug  string `json:"slug"`
		} `json:"ids"`
	}
	status, _, err := c.doJSON(ctx, http.MethodGet, "/users/me/lists", cfg, nil, &rawLists)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized {
		return nil, fmt.Errorf("%w: Trakt /users/me/lists HTTP 401", ErrUnauthorized)
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("Trakt /users/me/lists HTTP %d", status)
	}

	if len(rawLists) > maxCustomLists {
		rawLists = rawLists[:maxCustomLists]
	}

	out := make([]ExternalList, 0, len(rawLists))
	for _, l := range rawLists {
		listKey := strings.TrimSpace(l.IDs.Slug)
		if listKey == "" && l.IDs.Trakt > 0 {
			listKey = strconv.Itoa(l.IDs.Trakt)
		}
		if listKey == "" {
			continue
		}

		var rawItems []struct {
			Type  string      `json:"type"`
			Movie *traktMedia `json:"movie"`
			Show  *traktMedia `json:"show"`
		}
		itemStatus, _, err := c.doJSON(ctx, http.MethodGet, "/users/me/lists/"+listKey+"/items", cfg, nil, &rawItems)
		if itemStatus == http.StatusUnauthorized {
			return nil, fmt.Errorf("%w: Trakt /users/me/lists/%s/items HTTP 401", ErrUnauthorized, listKey)
		}
		if err != nil {
			return nil, err
		}
		if itemStatus < 200 || itemStatus >= 300 {
			return nil, fmt.Errorf("Trakt list items HTTP %d", itemStatus)
		}

		items := make([]ListItem, 0, len(rawItems))
		seen := make(map[string]struct{}, len(rawItems))
		for _, entry := range rawItems {
			item, ok := traktEntryToListItem(entry.Type, entry.Movie, entry.Show)
			if !ok {
				continue
			}
			if _, dup := seen[item.MediaID]; dup {
				continue
			}
			seen[item.MediaID] = struct{}{}
			items = append(items, item)
		}

		extID := strconv.Itoa(l.IDs.Trakt)
		if l.IDs.Trakt == 0 {
			extID = listKey
		}
		out = append(out, ExternalList{
			ExternalID: extID,
			Slug:       Slugify(l.IDs.Slug),
			Name:       l.Name,
			Items:      items,
		})
	}
	return out, nil
}

func traktEntryToListItem(kind string, movie, show *traktMedia) (ListItem, bool) {
	switch kind {
	case "movie":
		if movie == nil || int(movie.IDs.TMDB) <= 0 {
			return ListItem{}, false
		}
		tmdbID := int(movie.IDs.TMDB)
		mid := CanonicalMediaID("movie", tmdbID)
		if mid == "" {
			return ListItem{}, false
		}
		year := ""
		if int(movie.Year) > 0 {
			year = strconv.Itoa(int(movie.Year))
		}
		return ListItem{
			MediaID:   mid,
			MediaType: "movie",
			IMDbID:    movie.IDs.IMDb,
			TMDBID:    tmdbID,
			Title:     movie.Title,
			Year:      year,
		}, true
	case "show", "episode":
		if show == nil || int(show.IDs.TMDB) <= 0 {
			return ListItem{}, false
		}
		tmdbID := int(show.IDs.TMDB)
		mid := CanonicalMediaID("serie", tmdbID)
		if mid == "" {
			return ListItem{}, false
		}
		year := ""
		if int(show.Year) > 0 {
			year = strconv.Itoa(int(show.Year))
		}
		return ListItem{
			MediaID:   mid,
			MediaType: "serie",
			IMDbID:    show.IDs.IMDb,
			TMDBID:    tmdbID,
			Title:     show.Title,
			Year:      year,
		}, true
	default:
		return ListItem{}, false
	}
}

// ExchangeCode exchanges a Trakt API v2 authorization code for access and
// refresh tokens via POST /oauth/token.
func (c *TraktClient) ExchangeCode(ctx context.Context, clientID, clientSecret, redirectURI, code, verifier string) (OAuthTokenResponse, error) {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	redirectURI = strings.TrimSpace(redirectURI)
	code = strings.TrimSpace(code)
	if clientID == "" {
		return OAuthTokenResponse{}, fmt.Errorf("%w: Trakt Client ID gerekli", ErrNotConfigured)
	}
	if redirectURI == "" || code == "" || verifier == "" {
		return OAuthTokenResponse{}, fmt.Errorf("%w: Trakt yetkilendirme kodu ve redirect_uri gerekli", ErrInvalidInput)
	}

	payload := map[string]string{
		"grant_type":    "authorization_code",
		"code":          code,
		"code_verifier": verifier,
		"client_id":     clientID,
		"client_secret": clientSecret,
		"redirect_uri":  redirectURI,
	}
	return c.postOAuthToken(ctx, clientID, clientSecret, "", payload)
}

// RefreshToken renews a Trakt API v2 token pair via POST /oauth/token.
// Note that Trakt rotates refresh tokens on every refresh; callers must
// serialize calls per user and persist the returned refresh_token atomically.
func (c *TraktClient) RefreshToken(ctx context.Context, clientID, clientSecret, redirectURI, refreshToken string) (OAuthTokenResponse, error) {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	redirectURI = strings.TrimSpace(redirectURI)
	refreshToken = strings.TrimSpace(refreshToken)
	if clientID == "" || refreshToken == "" {
		return OAuthTokenResponse{}, fmt.Errorf("%w: Trakt yenileme bilgileri eksik", ErrNotConfigured)
	}
	if redirectURI == "" {
		redirectURI = traktOOBRedirectURI
	}

	payload := map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": refreshToken,
		"client_id":     clientID,
		"client_secret": clientSecret,
		"redirect_uri":  redirectURI,
	}
	return c.postOAuthToken(ctx, clientID, clientSecret, refreshToken, payload)
}

func (c *TraktClient) postOAuthToken(ctx context.Context, clientID, clientSecret, refreshToken string, payload map[string]string) (OAuthTokenResponse, error) {
	var resp rawOAuthTokenResponse
	status, body, err := c.doJSON(ctx, http.MethodPost, "/oauth/token",
		IntegrationConfig{APIKey: clientID, APISecret: clientSecret, RefreshToken: refreshToken},
		payload, &resp,
	)
	if err != nil {
		return OAuthTokenResponse{}, err
	}
	return parseOAuthTokenResponse("Trakt /oauth/token", status, body, resp, traktDefaultTokenTTL, clientID, clientSecret, refreshToken)
}

// RevokeToken performs a best-effort Trakt token revocation via POST /oauth/revoke.
func (c *TraktClient) RevokeToken(ctx context.Context, clientID, clientSecret, token string) error {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	token = strings.TrimSpace(token)
	if clientID == "" || token == "" {
		return nil
	}
	payload := map[string]string{
		"token":         token,
		"client_id":     clientID,
		"client_secret": clientSecret,
	}
	status, _, err := c.doJSON(ctx, http.MethodPost, "/oauth/revoke",
		IntegrationConfig{APIKey: clientID, APISecret: clientSecret, AccessToken: token},
		payload, nil,
	)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("Trakt /oauth/revoke HTTP %d", status)
	}
	return nil
}

// RequestDeviceCode starts Trakt Device OAuth via POST /oauth/device/code.
func (c *TraktClient) RequestDeviceCode(ctx context.Context, clientID string) (DeviceCodeResponse, error) {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return DeviceCodeResponse{}, fmt.Errorf("%w: Trakt Client ID gerekli", ErrNotConfigured)
	}
	var resp struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURL string `json:"verification_url"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	status, _, err := c.doJSON(ctx, http.MethodPost, "/oauth/device/code",
		IntegrationConfig{APIKey: clientID},
		map[string]string{"client_id": clientID},
		&resp,
	)
	if err != nil {
		return DeviceCodeResponse{}, err
	}
	if status < 200 || status >= 300 {
		return DeviceCodeResponse{}, fmt.Errorf("Trakt /oauth/device/code HTTP %d", status)
	}
	return DeviceCodeResponse{
		Provider:        ProviderTrakt,
		DeviceCode:      resp.DeviceCode,
		UserCode:        resp.UserCode,
		VerificationURL: resp.VerificationURL,
		ExpiresIn:       resp.ExpiresIn,
		Interval:        resp.Interval,
	}, nil
}

// PollDeviceToken checks whether the user approved the Trakt Device Code via
// POST /oauth/device/token.
func (c *TraktClient) PollDeviceToken(ctx context.Context, clientID, clientSecret, deviceCode string) (DevicePollResult, error) {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	deviceCode = strings.TrimSpace(deviceCode)
	if clientID == "" || deviceCode == "" {
		return DevicePollResult{}, fmt.Errorf("%w: Trakt Client ID ve device_code gerekli", ErrInvalidInput)
	}

	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		CreatedAt    int64  `json:"created_at"`
	}
	status, _, err := c.doJSON(ctx, http.MethodPost, "/oauth/device/token",
		IntegrationConfig{APIKey: clientID, APISecret: clientSecret},
		map[string]string{
			"code":          deviceCode,
			"client_id":     clientID,
			"client_secret": clientSecret,
		},
		&tok,
	)
	if err != nil {
		return DevicePollResult{}, err
	}

	switch status {
	case http.StatusOK:
		expiresIn := tok.ExpiresIn
		if expiresIn <= 0 {
			expiresIn = int(traktDefaultTokenTTL.Seconds())
		}
		base := time.Now().UTC()
		if tok.CreatedAt > 0 {
			base = time.Unix(tok.CreatedAt, 0).UTC()
		}
		exp := base.Add(time.Duration(expiresIn) * time.Second)
		return DevicePollResult{
			Status:       "authorized",
			Lifetime:     expiresIn,
			AccessToken:  tok.AccessToken,
			RefreshToken: tok.RefreshToken,
			ExpiresAt:    &exp,
			Message:      "Trakt hesabı bağlandı",
		}, nil
	case http.StatusBadRequest:
		return DevicePollResult{Status: "pending", Message: "Kullanıcı onayı bekleniyor"}, nil
	case http.StatusGone:
		return DevicePollResult{Status: "expired", Message: "Cihaz kodunun süresi doldu"}, nil
	case http.StatusTeapot:
		return DevicePollResult{}, fmt.Errorf("%w: Trakt hesabın bu uygulamaya üye değil; uygulama sahibinden Members listesine eklenmesini iste", ErrInvalidInput)
	case http.StatusTooManyRequests:
		return DevicePollResult{Status: "slow_down", Message: "Lütfen biraz yavaşlayın"}, nil
	default:
		return DevicePollResult{}, fmt.Errorf("Trakt /oauth/device/token HTTP %d", status)
	}
}
