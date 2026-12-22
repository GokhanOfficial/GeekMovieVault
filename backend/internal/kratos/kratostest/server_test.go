package kratostest

import (
	"net/http"
	"testing"
)

// TestUnknownCookiesAreRefused keeps the fake strict: one that answered 200 by
// default would make every "signed out" test pass for the wrong reason.
func TestUnknownCookiesAreRefused(t *testing.T) {
	fake := New(t)
	fake.Set("known", Session{IdentityID: "id"})
	for token, want := range map[string]int{"known": http.StatusOK, "unknown": http.StatusUnauthorized} {
		req, err := http.NewRequest(http.MethodGet, fake.URL+"/sessions/whoami", nil)
		if err != nil {
			t.Fatal(err)
		}
		AddCookie(req, token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s = %d, want %d", token, resp.StatusCode, want)
		}
	}
}
