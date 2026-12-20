package config

import (
	"slices"
	"testing"
)

func TestOIDCConfigValidate(t *testing.T) {
	valid := OIDCConfig{
		Issuer:       "https://auth.example.com",
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		RedirectURI:  "https://app.example.com" + OIDCCallbackPath,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid config without ADMIN_EMAILS/ADMIN_SUBS failed: %v", err)
	}

	cases := []struct {
		name string
		cfg  OIDCConfig
	}{
		{"missing issuer", OIDCConfig{ClientID: "c", ClientSecret: "s", RedirectURI: valid.RedirectURI}},
		{"http issuer", OIDCConfig{Issuer: "http://auth.example.com", ClientID: "c", ClientSecret: "s", RedirectURI: valid.RedirectURI}},
		{"missing client id", OIDCConfig{Issuer: valid.Issuer, ClientSecret: "s", RedirectURI: valid.RedirectURI}},
		{"missing client secret", OIDCConfig{Issuer: valid.Issuer, ClientID: "c", RedirectURI: valid.RedirectURI}},
		{"http redirect uri", OIDCConfig{Issuer: valid.Issuer, ClientID: "c", ClientSecret: "s", RedirectURI: "http://app.example.com" + OIDCCallbackPath}},
		{"wrong callback path", OIDCConfig{Issuer: valid.Issuer, ClientID: "c", ClientSecret: "s", RedirectURI: "https://app.example.com/callback"}},
		{"query in redirect uri", OIDCConfig{Issuer: valid.Issuer, ClientID: "c", ClientSecret: "s", RedirectURI: valid.RedirectURI + "?a=1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.cfg.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestOIDCConfigAdminAllowlist(t *testing.T) {
	t.Run("fail-closed when empty or whitespace", func(t *testing.T) {
		for _, cfg := range []OIDCConfig{
			{},
			{AdminEmails: "  , ,  ", AdminSubs: " , "},
		} {
			if cfg.HasAdmins() {
				t.Errorf("HasAdmins() = true for %+v, want false", cfg)
			}
			if cfg.IsAdmin("", "") || cfg.IsAdmin("admin@example.com", "sub-1") {
				t.Errorf("IsAdmin() matched with empty allowlist %+v", cfg)
			}
		}
	})

	t.Run("ADMIN_EMAILS is comma-separated and case-insensitive", func(t *testing.T) {
		cfg := OIDCConfig{AdminEmails: " Admin@Example.COM , , second@example.org "}
		want := []string{"admin@example.com", "second@example.org"}
		if got := cfg.ParseAdminEmails(); !slices.Equal(got, want) {
			t.Fatalf("ParseAdminEmails() = %v, want %v", got, want)
		}
		if !cfg.HasAdmins() {
			t.Fatal("HasAdmins() = false, want true")
		}
		if !cfg.IsAdmin("admin@example.com", "") {
			t.Error("lowercase email should match")
		}
		if !cfg.IsAdmin("  ADMIN@EXAMPLE.COM ", "") {
			t.Error("uppercase/padded email should match")
		}
		if !cfg.IsAdmin("second@example.org", "any-sub") {
			t.Error("second allowlisted email should match")
		}
		if cfg.IsAdmin("other@example.com", "any-sub") {
			t.Error("unlisted email must not match")
		}
		if cfg.IsAdmin("", "") {
			t.Error("empty identity must not match")
		}
	})

	t.Run("ADMIN_SUBS is comma-separated and case-sensitive", func(t *testing.T) {
		cfg := OIDCConfig{AdminSubs: " casdoor-Sub-1 , casdoor-sub-2 "}
		want := []string{"casdoor-Sub-1", "casdoor-sub-2"}
		if got := cfg.ParseAdminSubs(); !slices.Equal(got, want) {
			t.Fatalf("ParseAdminSubs() = %v, want %v", got, want)
		}
		if !cfg.IsAdmin("", "casdoor-Sub-1") {
			t.Error("exact sub should match")
		}
		if cfg.IsAdmin("", "casdoor-sub-1") {
			t.Error("different-case sub must not match")
		}
		if cfg.IsAdmin("admin@example.com", "other-sub") {
			t.Error("unlisted sub must not match")
		}
	})

	t.Run("Load reads OIDC_ISSUER, ADMIN_EMAILS and ADMIN_SUBS from env", func(t *testing.T) {
		t.Setenv("OIDC_ISSUER", "https://auth.example.com/")
		t.Setenv("ADMIN_EMAILS", "admin@example.com")
		t.Setenv("ADMIN_SUBS", "sub-42")
		cfg := Load()
		if cfg.OIDC.EffectiveIssuer() != "https://auth.example.com" {
			t.Errorf("EffectiveIssuer = %q", cfg.OIDC.EffectiveIssuer())
		}
		if cfg.OIDC.AdminEmails != "admin@example.com" {
			t.Errorf("AdminEmails = %q", cfg.OIDC.AdminEmails)
		}
		if cfg.OIDC.AdminSubs != "sub-42" {
			t.Errorf("AdminSubs = %q", cfg.OIDC.AdminSubs)
		}
		if !cfg.OIDC.IsAdmin("ADMIN@example.com", "") || !cfg.OIDC.IsAdmin("", "sub-42") {
			t.Error("loaded allowlists did not match expected admin identities")
		}
	})
}
