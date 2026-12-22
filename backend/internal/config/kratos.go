package config

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"geekmovievault/internal/kratos"
)

// KratosConfig locates Ory Kratos and says who administers this installation.
type KratosConfig struct {
	// PublicURL is where the browser reaches the Kratos public API: an absolute URL
	// for a central Kratos, or a path on this origin (/_auth) for the bundled one.
	PublicURL string
	// InternalURL is where this server reaches the same API.
	InternalURL string
	// PortalSettingsURL optionally replaces the in-app account security screen.
	PortalSettingsURL string
	// AdminRole is the metadata_public.role value that grants admin access.
	AdminRole string
	// AdminEmails is a comma-separated fallback list; only verified addresses count.
	AdminEmails string
}

func loadKratosConfig() KratosConfig {
	return KratosConfig{
		PublicURL:         strings.TrimRight(strings.TrimSpace(envStr("KRATOS_PUBLIC_URL", "/_auth")), "/"),
		InternalURL:       strings.TrimRight(strings.TrimSpace(envStr("KRATOS_INTERNAL_URL", "http://kratos:4433")), "/"),
		PortalSettingsURL: strings.TrimSpace(envStr("PORTAL_SETTINGS_URL", "")),
		AdminRole:         strings.TrimSpace(envStr("ADMIN_ROLE_NAME", "admin")),
		AdminEmails:       envStr("ADMIN_EMAILS", ""),
	}
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" &&
		u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

// Validate refuses addresses that would fail on the first sign-in.
func (c KratosConfig) Validate() error {
	samePath := strings.HasPrefix(c.PublicURL, "/") && !strings.HasPrefix(c.PublicURL, "//") &&
		!strings.ContainsAny(c.PublicURL, "?#\\")
	if !samePath && !isHTTPURL(c.PublicURL) {
		return errors.New("KRATOS_PUBLIC_URL must be an http(s) URL or a path such as /_auth")
	}
	if !isHTTPURL(c.InternalURL) {
		return errors.New("KRATOS_INTERNAL_URL must be an http(s) URL such as http://kratos:4433")
	}
	if c.PortalSettingsURL != "" {
		// Rendered as a link, so no other scheme may get through.
		if u, err := url.Parse(c.PortalSettingsURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return errors.New("PORTAL_SETTINGS_URL must be an http(s) URL")
		}
	}
	return nil
}

// IsAdmin reports whether a live identity administers this installation. It fails
// closed: without the role or a verified address on the list the answer is no.
func (c KratosConfig) IsAdmin(identity *kratos.Identity) bool {
	if identity == nil {
		return false
	}
	if c.AdminRole != "" && identity.Role == c.AdminRole {
		return true
	}
	if identity.Email == "" || !identity.EmailVerified {
		return false
	}
	return slices.ContainsFunc(strings.Split(c.AdminEmails, ","), func(entry string) bool {
		return strings.EqualFold(strings.TrimSpace(entry), identity.Email)
	})
}

// TrustedOrigin reports whether a state-changing request comes from this
// application's own pages or an origin in CORS_ORIGINS.
//
// The Kratos cookie can be shared by every subdomain, so SameSite=Lax alone would
// let a sibling site act for the visitor. Clients that are not browsers send
// neither header and pass.
func (c *Config) TrustedOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin != "" && slices.ContainsFunc(c.ParseCORSOrigins(), func(allowed string) bool {
		return strings.EqualFold(allowed, origin)
	}) {
		return true
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site", "same-site":
		return false
	}
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}
