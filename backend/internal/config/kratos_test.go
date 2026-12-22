package config

import (
	"net/http/httptest"
	"testing"

	"geekmovievault/internal/kratos"
)

func TestKratosDefaultsFitTheBundledContainer(t *testing.T) {
	for _, key := range []string{"KRATOS_PUBLIC_URL", "KRATOS_INTERNAL_URL", "PORTAL_SETTINGS_URL", "ADMIN_ROLE_NAME", "ADMIN_EMAILS"} {
		t.Setenv(key, "")
	}
	got := Load().Kratos
	want := KratosConfig{PublicURL: "/_auth", InternalURL: "http://kratos:4433", AdminRole: "admin"}
	if got != want {
		t.Errorf("defaults = %+v, want %+v", got, want)
	}
	if err := got.Validate(); err != nil {
		t.Errorf("defaults rejected: %v", err)
	}

	t.Setenv("KRATOS_PUBLIC_URL", " https://id.example.com/ ")
	t.Setenv("KRATOS_INTERNAL_URL", "http://ory-kratos:4433/")
	t.Setenv("ADMIN_ROLE_NAME", "movie-admin")
	got = Load().Kratos
	if got.PublicURL != "https://id.example.com" || got.InternalURL != "http://ory-kratos:4433" || got.AdminRole != "movie-admin" {
		t.Errorf("central config = %+v", got)
	}
}

func TestKratosValidateRejectsUnusableAddresses(t *testing.T) {
	sane := KratosConfig{PublicURL: "https://id.example.com", InternalURL: "http://kratos:4433", PortalSettingsURL: "https://auth.example.com/settings?tab=keys"}
	if err := sane.Validate(); err != nil {
		t.Fatalf("a sane configuration was rejected: %v", err)
	}
	for name, mutate := range map[string]func(*KratosConfig){
		"public without scheme":   func(c *KratosConfig) { c.PublicURL = "id.example.com" },
		"public protocol-less":    func(c *KratosConfig) { c.PublicURL = "//id.example.com" },
		"public with query":       func(c *KratosConfig) { c.PublicURL = "/_auth?x=1" },
		"public with password":    func(c *KratosConfig) { c.PublicURL = "https://user:pass@id.example.com" },
		"public empty":            func(c *KratosConfig) { c.PublicURL = "" },
		"internal path":           func(c *KratosConfig) { c.InternalURL = "/_auth" },
		"internal empty":          func(c *KratosConfig) { c.InternalURL = "" },
		"portal script":           func(c *KratosConfig) { c.PortalSettingsURL = "javascript:alert(1)" },
		"portal without a scheme": func(c *KratosConfig) { c.PortalSettingsURL = "auth.example.com/settings" },
	} {
		cfg := sane
		mutate(&cfg)
		if cfg.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// TestIsAdminFailsClosed: every way of not being an administrator, including an
// installation where nobody is configured.
func TestIsAdminFailsClosed(t *testing.T) {
	verified := kratos.Identity{ID: "i", Email: "root@example.com", EmailVerified: true}
	with := func(mutate func(*kratos.Identity)) *kratos.Identity {
		id := verified
		mutate(&id)
		return &id
	}
	listed := KratosConfig{AdminRole: "admin", AdminEmails: "other@example.com, ROOT@example.com ,"}
	for name, tc := range map[string]struct {
		cfg      KratosConfig
		identity *kratos.Identity
		want     bool
	}{
		"role":                     {KratosConfig{AdminRole: "admin"}, with(func(i *kratos.Identity) { i.Role = "admin" }), true},
		"custom role":              {KratosConfig{AdminRole: "movie-admin"}, with(func(i *kratos.Identity) { i.Role = "movie-admin" }), true},
		"listed email":             {listed, &verified, true},
		"another role":             {KratosConfig{AdminRole: "admin"}, with(func(i *kratos.Identity) { i.Role = "user" }), false},
		"role in another case":     {KratosConfig{AdminRole: "admin"}, with(func(i *kratos.Identity) { i.Role = "Admin" }), false},
		"nothing configured":       {KratosConfig{}, &verified, false},
		"empty role on both sides": {KratosConfig{}, with(func(i *kratos.Identity) { i.Role = "" }), false},
		"unverified listed email":  {listed, with(func(i *kratos.Identity) { i.EmailVerified = false }), false},
		"empty email, stray comma": {listed, with(func(i *kratos.Identity) { i.Email = "" }), false},
		"unlisted email":           {listed, with(func(i *kratos.Identity) { i.Email = "guest@example.com" }), false},
		"nobody":                   {listed, nil, false},
	} {
		if got := tc.cfg.IsAdmin(tc.identity); got != tc.want {
			t.Errorf("%s: IsAdmin = %v, want %v", name, got, tc.want)
		}
	}
}

func TestTrustedOrigin(t *testing.T) {
	cfg := &Config{CORSOrigins: "https://vault.example.com"}
	for name, tc := range map[string]struct {
		origin, site string
		want         bool
	}{
		"own page":                     {"http://localhost:5050", "same-origin", true},
		"configured origin":            {"https://vault.example.com", "same-origin", true},
		"configured, other subdomain":  {"https://vault.example.com", "same-site", true},
		"no browser":                   {"", "", true},
		"another site":                 {"https://attacker.example", "cross-site", false},
		"another site, no fetch meta":  {"https://attacker.example", "", false},
		"sibling subdomain":            {"https://blog.example.com", "same-site", false},
		"sibling without origin":       {"", "same-site", false},
		"same host, another port":      {"http://localhost:9999", "same-site", false},
		"another port, no fetch meta":  {"http://localhost:9999", "", false},
		"sandboxed frame":              {"null", "cross-site", false},
		"sandboxed frame, no metadata": {"null", "", false},
	} {
		r := httptest.NewRequest("POST", "http://localhost:5050/api/favorites", nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if tc.site != "" {
			r.Header.Set("Sec-Fetch-Site", tc.site)
		}
		if got := cfg.TrustedOrigin(r); got != tc.want {
			t.Errorf("%s: TrustedOrigin = %v, want %v", name, got, tc.want)
		}
	}
}
