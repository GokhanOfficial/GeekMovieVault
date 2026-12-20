package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const oidcAttemptTTL = 5 * time.Minute

type OIDCAttempt struct {
	State, Nonce, Verifier, ReturnTo string
	expires                          time.Time
}

type OIDCLogin struct {
	issuer string
	oauth  oauth2.Config
	client *http.Client

	discovery     sync.Mutex
	configuration *oidcProvider

	mu       sync.Mutex
	attempts map[string]OIDCAttempt
}

type oidcProvider struct {
	provider      *oidc.Provider
	endSessionURL string
	oauth         oauth2.Config
	verifier      *oidc.IDTokenVerifier
}

func NewOIDCLogin(issuer, clientID, secret, redirectURI string) *OIDCLogin {
	return &OIDCLogin{
		issuer: issuer,
		oauth: oauth2.Config{
			ClientID: clientID, ClientSecret: secret, RedirectURL: redirectURI,
			Scopes: []string{oidc.ScopeOpenID, "email"},
		},
		client: &http.Client{
			Timeout:       8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		attempts: make(map[string]OIDCAttempt),
	}
}

// Issuer returns the configured OIDC issuer URL.
func (l *OIDCLogin) Issuer() string {
	if l == nil {
		return ""
	}
	return l.issuer
}

// Discovery is lazy so the server still starts and serves existing sessions during an IdP outage.
func (l *OIDCLogin) discover(ctx context.Context) (*oidcProvider, error) {
	l.discovery.Lock()
	defer l.discovery.Unlock()
	if l.configuration != nil {
		return l.configuration, nil
	}
	ctx = oidc.ClientContext(ctx, l.client)
	issuer, clientID := l.issuer, l.oauth.ClientID
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, err
	}
	endpoint := provider.Endpoint()
	var metadata struct {
		JWKSURI       string `json:"jwks_uri"`
		EndSessionURL string `json:"end_session_endpoint"`
		UserInfoURL   string `json:"userinfo_endpoint"`
	}
	if err := provider.Claims(&metadata); err != nil {
		return nil, err
	}
	origin, err := url.Parse(issuer)
	if err != nil {
		return nil, err
	}
	endpoints := []string{endpoint.AuthURL, endpoint.TokenURL, metadata.JWKSURI}
	for _, optional := range []string{metadata.UserInfoURL, metadata.EndSessionURL} {
		if optional != "" {
			endpoints = append(endpoints, optional)
		}
	}
	for _, raw := range endpoints {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host != origin.Host || u.User != nil || u.Fragment != "" {
			return nil, errors.New("OIDC endpoint must be HTTPS on the issuer origin")
		}
	}
	endpoint.AuthStyle = oauth2.AuthStyleInHeader
	var endSessionURL string
	if metadata.EndSessionURL != "" {
		logout, _ := url.Parse(metadata.EndSessionURL)
		back, _ := url.Parse(l.oauth.RedirectURL)
		back.Path = "/login"
		values := logout.Query()
		values.Set("client_id", clientID)
		values.Set("post_logout_redirect_uri", back.String())
		logout.RawQuery = values.Encode()
		endSessionURL = logout.String()
	}
	oauth := l.oauth
	oauth.Endpoint = endpoint
	l.configuration = &oidcProvider{
		provider:      provider,
		endSessionURL: endSessionURL,
		oauth:         oauth,
		verifier: provider.VerifierContext(oidc.ClientContext(context.Background(), l.client), &oidc.Config{
			ClientID: clientID, SupportedSigningAlgs: []string{oidc.RS256, oidc.ES256},
		}),
	}
	return l.configuration, nil
}

func (l *OIDCLogin) EndSessionURL(ctx context.Context) string {
	if provider, err := l.discover(ctx); err == nil {
		return provider.endSessionURL
	}
	return ""
}

func (l *OIDCLogin) Start(ctx context.Context, returnTo string) (string, string, error) {
	provider, err := l.discover(ctx)
	if err != nil {
		return "", "", err
	}
	state := oauth2.GenerateVerifier()
	binding := oauth2.GenerateVerifier()
	now := time.Now()
	attempt := OIDCAttempt{
		State: state, Nonce: oauth2.GenerateVerifier(), Verifier: oauth2.GenerateVerifier(),
		ReturnTo: returnTo, expires: now.Add(oidcAttemptTTL),
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, pending := range l.attempts {
		if !now.Before(pending.expires) {
			delete(l.attempts, key)
		}
	}
	if len(l.attempts) >= 2048 {
		return "", "", errors.New("OIDC attempt limit reached")
	}
	// The cookie binding is never sent to the provider.
	l.attempts[binding] = attempt
	return binding, provider.oauth.AuthCodeURL(state, oidc.Nonce(attempt.Nonce),
		oauth2.S256ChallengeOption(attempt.Verifier)), nil
}

func (l *OIDCLogin) Consume(binding, state string) (OIDCAttempt, bool) {
	if len(binding) != 43 || len(state) != 43 {
		return OIDCAttempt{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	attempt, ok := l.attempts[binding]
	if !ok || subtle.ConstantTimeCompare([]byte(attempt.State), []byte(state)) != 1 {
		return OIDCAttempt{}, false
	}
	delete(l.attempts, binding)
	return attempt, time.Now().Before(attempt.expires)
}

func (l *OIDCLogin) Cancel(binding string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, binding)
}

type OIDCIdentity struct {
	Issuer, Subject, Email string
	EmailVerified          bool
}

func (l *OIDCLogin) Exchange(ctx context.Context, code string, attempt OIDCAttempt) (OIDCIdentity, error) {
	provider, err := l.discover(ctx)
	if err != nil {
		return OIDCIdentity{}, err
	}
	ctx = oidc.ClientContext(ctx, l.client)
	token, err := provider.oauth.Exchange(ctx, code, oauth2.VerifierOption(attempt.Verifier))
	if err != nil {
		return OIDCIdentity{}, err
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok || raw == "" {
		return OIDCIdentity{}, errors.New("OIDC token response omitted ID token")
	}
	id, err := provider.verifier.Verify(ctx, raw)
	if err != nil {
		return OIDCIdentity{}, err
	}
	var claims struct {
		Email           string `json:"email"`
		EmailVerified   bool   `json:"email_verified"`
		AuthorizedParty string `json:"azp"`
	}
	if err := id.Claims(&claims); err != nil {
		return OIDCIdentity{}, err
	}
	if id.Issuer != l.issuer || id.Subject == "" || len(id.Subject) > 255 ||
		id.IssuedAt.IsZero() || id.IssuedAt.After(time.Now().Add(time.Minute)) ||
		subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(attempt.Nonce)) != 1 ||
		((len(id.Audience) != 1 || claims.AuthorizedParty != "") && claims.AuthorizedParty != l.oauth.ClientID) {
		return OIDCIdentity{}, errors.New("invalid OIDC identity claims")
	}
	if id.AccessTokenHash != "" {
		if err := id.VerifyAccessToken(token.AccessToken); err != nil {
			return OIDCIdentity{}, err
		}
	}
	if !claims.EmailVerified {
		userInfo, err := provider.provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
		if err == nil && userInfo.Subject == id.Subject && userInfo.EmailVerified && userInfo.Email != "" {
			claims.Email, claims.EmailVerified = userInfo.Email, true
		}
	}
	return OIDCIdentity{l.issuer, id.Subject, claims.Email, claims.EmailVerified}, nil
}
