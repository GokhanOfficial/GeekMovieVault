package config

import (
	"errors"
	"net/url"
	"slices"
	"strings"
)

const OIDCCallbackPath = "/api/auth/oidc/callback"

type OIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURI  string
	AdminEmails  string
	AdminSubs    string
}

// EffectiveIssuer returns the normalized OIDC issuer URL with surrounding
// whitespace and trailing slashes trimmed.
func (c OIDCConfig) EffectiveIssuer() string {
	return strings.TrimRight(strings.TrimSpace(c.Issuer), "/")
}

func (c OIDCConfig) Validate() error {
	iss := c.EffectiveIssuer()
	iu, err := url.Parse(iss)
	if err != nil || iu.Scheme != "https" || iu.Hostname() == "" || iu.User != nil ||
		iu.RawQuery != "" || iu.ForceQuery || iu.Fragment != "" {
		return errors.New("OIDC_ISSUER must be an HTTPS URL")
	}
	if strings.TrimSpace(c.ClientID) == "" || strings.TrimSpace(c.ClientSecret) == "" {
		return errors.New("OIDC_CLIENT_ID and OIDC_CLIENT_SECRET are required")
	}
	u, err := url.Parse(c.RedirectURI)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.EscapedPath() != OIDCCallbackPath || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("OIDC_REDIRECT_URI must be an HTTPS URL ending in " + OIDCCallbackPath)
	}
	return nil
}

// ParseAdminEmails returns the normalised (trimmed, lower-cased) list of
// allowlisted admin email addresses from ADMIN_EMAILS.
func (c OIDCConfig) ParseAdminEmails() []string {
	var emails []string
	for _, entry := range strings.Split(c.AdminEmails, ",") {
		email := strings.ToLower(strings.TrimSpace(entry))
		if email == "" {
			continue
		}
		emails = append(emails, email)
	}
	return emails
}

// ParseAdminSubs returns the trimmed list of allowlisted immutable OIDC
// subject identifiers from ADMIN_SUBS (case-sensitive per OIDC Core 1.0).
func (c OIDCConfig) ParseAdminSubs() []string {
	var subs []string
	for _, entry := range strings.Split(c.AdminSubs, ",") {
		sub := strings.TrimSpace(entry)
		if sub == "" {
			continue
		}
		subs = append(subs, sub)
	}
	return subs
}

// HasAdmins reports whether at least one admin email or subject is configured.
// When false, admin access fails closed (nobody is considered an admin).
func (c OIDCConfig) HasAdmins() bool {
	return len(c.ParseAdminEmails()) > 0 || len(c.ParseAdminSubs()) > 0
}

// IsAdmin reports whether an OIDC identity matches ADMIN_EMAILS (case-insensitive)
// or ADMIN_SUBS (exact match). Fails closed when both allowlists are empty.
func (c OIDCConfig) IsAdmin(email, sub string) bool {
	if !c.HasAdmins() {
		return false
	}
	if normalizedEmail := strings.ToLower(strings.TrimSpace(email)); normalizedEmail != "" {
		if slices.Contains(c.ParseAdminEmails(), normalizedEmail) {
			return true
		}
	}
	if trimmedSub := strings.TrimSpace(sub); trimmedSub != "" {
		if slices.Contains(c.ParseAdminSubs(), trimmedSub) {
			return true
		}
	}
	return false
}
