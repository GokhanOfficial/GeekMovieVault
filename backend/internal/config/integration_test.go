package config

import (
	"strings"
	"testing"
)

func TestIntegrationCredentials(t *testing.T) {
	for _, test := range []struct {
		id, secret, simkl, key string
		bad                    bool
	}{
		{}, {"client", "", "", "", false}, {"client", "private", "app", "private", false}, {"", "private", "", "", true}, {"", "", "app", "", true}, {"", "", "", "private", true},
	} {
		t.Setenv("TRAKT_CLIENT_ID", test.id)
		t.Setenv("TRAKT_CLIENT_SECRET", test.secret)
		t.Setenv("SIMKL_CLIENT_ID", test.simkl)
		t.Setenv("SIMKL_CLIENT_SECRET", test.key)
		c := Load()
		c.JWTSecret = strongTestSecret
		c.TMDBAPIKey = "test"
		if err := c.Validate(); (err != nil) != test.bad || err != nil && strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
}
