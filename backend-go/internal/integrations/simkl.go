package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultSimklBaseURL      = "https://api.simkl.com"
	defaultSimklAuthorizeURL = "https://simkl.com/oauth2/authorize"
	defaultSimklOAuthScope   = "media:read media:write"
	defaultSimklUserAgent    = "GeekMovieArsivi/1.0"
)

// SimklAuthorizeURL constructs the SIMKL Auth V2 authorization URL with PKCE S256.
func SimklAuthorizeURL(clientID, redirectURI, state, codeChallenge string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", strings.TrimSpace(clientID))
	q.Set("redirect_uri", strings.TrimSpace(redirectURI))
	q.Set("scope", defaultSimklOAuthScope)
	q.Set("state", state)
	if strings.TrimSpace(codeChallenge) != "" {
		q.Set("code_challenge", strings.TrimSpace(codeChallenge))
		q.Set("code_challenge_method", "S256")
	}
	return defaultSimklAuthorizeURL + "?" + q.Encode()
}

// SimklClient talks to the SIMKL API.
type SimklClient struct {
	BaseURL    string
	HTTPClient *http.Client
}

// NewSimklClient returns a SimklClient with bounded timeouts.
func NewSimklClient() *SimklClient {
	return &SimklClient{
		BaseURL:    defaultSimklBaseURL,
		HTTPClient: &http.Client{Timeout: defaultHTTPTimeout},
	}
}

func (c *SimklClient) baseURL() string {
	if c != nil && strings.TrimSpace(c.BaseURL) != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return defaultSimklBaseURL
}

func (c *SimklClient) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: defaultHTTPTimeout}
}

func (c *SimklClient) openJSON(ctx context.Context, method, path string, cfg IntegrationConfig, payload any) (*http.Response, error) {
	var bodyReader *bytes.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("simkl encode request: %w", err)
		}
		bodyReader = bytes.NewReader(raw)
	} else {
		bodyReader = bytes.NewReader(nil)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL()+path, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("simkl build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", defaultSimklUserAgent)
	if cfg.APIKey != "" {
		req.Header.Set("simkl-api-key", cfg.APIKey)
	}
	if cfg.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.AccessToken)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("simkl request failed: %s", SanitizeError(err, cfg.APIKey, cfg.APISecret, cfg.AccessToken, cfg.RefreshToken))
	}
	captureQuota(ctx, resp.Header)
	return resp, nil
}

// doForm sends an RFC 6749/7009/8628 application/x-www-form-urlencoded POST
// request to SIMKL Auth V2 endpoints (/oauth2/token, /oauth2/revoke, /oauth2/device).
func (c *SimklClient) doForm(ctx context.Context, path string, form url.Values, out any, secrets ...string) (int, []byte, error) {
	encoded := ""
	if form != nil {
		encoded = form.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL()+path, strings.NewReader(encoded))
	if err != nil {
		return 0, nil, fmt.Errorf("simkl build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", defaultSimklUserAgent)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("simkl request failed: %s", SanitizeError(err, secrets...))
	}
	defer resp.Body.Close()
	captureQuota(ctx, resp.Header)

	body, err := readBoundedBody(resp.Body, maxExternalBodyBytes)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("simkl read response: %w", err)
	}

	trimmed := bytes.TrimSpace(body)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && out != nil && len(trimmed) > 0 && string(trimmed) != "null" {
		if err := json.Unmarshal(trimmed, out); err != nil {
			return resp.StatusCode, body, fmt.Errorf("simkl decode response: %w", err)
		}
	}
	return resp.StatusCode, body, nil
}

// ExchangeCode exchanges a SIMKL Auth V2 authorization code (+ PKCE verifier)
// for access and refresh tokens via POST /oauth2/token.
func (c *SimklClient) ExchangeCode(ctx context.Context, clientID, clientSecret, redirectURI, code, codeVerifier string) (OAuthTokenResponse, error) {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	redirectURI = strings.TrimSpace(redirectURI)
	code = strings.TrimSpace(code)
	codeVerifier = strings.TrimSpace(codeVerifier)
	if clientID == "" || clientSecret == "" {
		return OAuthTokenResponse{}, fmt.Errorf("%w: SIMKL Client ID ve Client Secret gerekli", ErrNotConfigured)
	}
	if redirectURI == "" || code == "" {
		return OAuthTokenResponse{}, fmt.Errorf("%w: SIMKL yetkilendirme kodu ve redirect_uri gerekli", ErrInvalidInput)
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("redirect_uri", redirectURI)
	form.Set("code", code)
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}

	return c.postOAuth2Token(ctx, form, clientID, clientSecret, code, codeVerifier)
}

// RefreshToken renews a SIMKL Auth V2 session via POST /oauth2/token.
func (c *SimklClient) RefreshToken(ctx context.Context, clientID, clientSecret, refreshToken string) (OAuthTokenResponse, error) {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	refreshToken = strings.TrimSpace(refreshToken)
	if clientID == "" || clientSecret == "" || refreshToken == "" {
		return OAuthTokenResponse{}, fmt.Errorf("%w: SIMKL yenileme bilgileri eksik", ErrNotConfigured)
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("refresh_token", refreshToken)
	return c.postOAuth2Token(ctx, form, clientID, clientSecret, refreshToken)
}

func (c *SimklClient) postOAuth2Token(ctx context.Context, form url.Values, secrets ...string) (OAuthTokenResponse, error) {
	var resp rawOAuthTokenResponse
	status, body, err := c.doForm(ctx, "/oauth2/token", form, &resp, secrets...)
	if err != nil {
		return OAuthTokenResponse{}, err
	}
	return parseOAuthTokenResponse("SIMKL /oauth2/token", status, body, resp, simklDefaultTokenTTL, secrets...)
}

// RevokeToken performs a best-effort SIMKL token revocation via POST /oauth2/revoke.
func (c *SimklClient) RevokeToken(ctx context.Context, clientID, clientSecret, token string) error {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	token = strings.TrimSpace(token)
	if clientID == "" || token == "" {
		return nil
	}
	form := url.Values{}
	form.Set("token", token)
	form.Set("client_id", clientID)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	status, _, err := c.doForm(ctx, "/oauth2/revoke", form, nil, clientID, clientSecret, token)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("SIMKL /oauth2/revoke HTTP %d", status)
	}
	return nil
}

// RequestDeviceCodeV2 starts SIMKL Auth V2 device authorization via POST /oauth2/device.
func (c *SimklClient) RequestDeviceCodeV2(ctx context.Context, clientID string) (DeviceCodeResponse, error) {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return DeviceCodeResponse{}, fmt.Errorf("%w: SIMKL Client ID gerekli", ErrNotConfigured)
	}
	var resp struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		VerificationURL string `json:"verification_url"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("scope", defaultSimklOAuthScope)
	status, _, err := c.doForm(ctx, "/oauth2/device", form, &resp, clientID)
	if err != nil {
		return DeviceCodeResponse{}, err
	}
	if status < 200 || status >= 300 {
		return DeviceCodeResponse{}, fmt.Errorf("SIMKL /oauth2/device HTTP %d", status)
	}
	verificationURL := strings.TrimSpace(resp.VerificationURI)
	if verificationURL == "" {
		verificationURL = strings.TrimSpace(resp.VerificationURL)
	}
	return DeviceCodeResponse{
		Provider:        ProviderSimkl,
		DeviceCode:      resp.DeviceCode,
		UserCode:        resp.UserCode,
		VerificationURL: verificationURL,
		ExpiresIn:       resp.ExpiresIn,
		Interval:        resp.Interval,
	}, nil
}

// PollDeviceTokenV2 polls SIMKL Auth V2 device authorization via POST /oauth2/token.
func (c *SimklClient) PollDeviceTokenV2(ctx context.Context, clientID, clientSecret, deviceCode string) (DevicePollResult, error) {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	deviceCode = strings.TrimSpace(deviceCode)
	if clientID == "" || deviceCode == "" {
		return DevicePollResult{}, fmt.Errorf("%w: SIMKL Client ID ve device_code gerekli", ErrInvalidInput)
	}
	form := url.Values{}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
	form.Set("client_id", clientID)
	form.Set("device_code", deviceCode)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}

	var resp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Error        string `json:"error"`
	}
	status, body, err := c.doForm(ctx, "/oauth2/token", form, &resp, clientID, clientSecret, deviceCode)
	if err != nil {
		return DevicePollResult{}, err
	}
	if status >= 200 && status < 300 && strings.TrimSpace(resp.AccessToken) != "" {
		expiresIn := resp.ExpiresIn
		if expiresIn <= 0 {
			expiresIn = int(simklDefaultTokenTTL.Seconds())
		}
		exp := time.Now().UTC().Add(time.Duration(expiresIn) * time.Second)
		return DevicePollResult{
			Status:       "authorized",
			Lifetime:     expiresIn,
			AccessToken:  strings.TrimSpace(resp.AccessToken),
			RefreshToken: strings.TrimSpace(resp.RefreshToken),
			ExpiresAt:    &exp,
			Message:      "SIMKL hesabı bağlandı",
		}, nil
	}
	_ = json.Unmarshal(body, &resp)
	switch strings.ToLower(strings.TrimSpace(resp.Error)) {
	case "authorization_pending":
		return DevicePollResult{Status: "pending", Message: "Kullanıcı onayı bekleniyor"}, nil
	case "slow_down":
		return DevicePollResult{Status: "slow_down", Message: "Lütfen biraz yavaşlayın"}, nil
	case "expired_token":
		return DevicePollResult{Status: "expired", Message: "Cihaz kodunun süresi doldu"}, nil
	case "access_denied":
		return DevicePollResult{Status: "denied", Message: "Yetkilendirme reddedildi"}, nil
	default:
		return DevicePollResult{}, fmt.Errorf("SIMKL /oauth2/token HTTP %d", status)
	}
}
