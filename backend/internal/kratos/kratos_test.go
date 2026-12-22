package kratos

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"geekmovievault/internal/kratos/kratostest"
)

func requestWith(token string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if token != "" {
		kratostest.AddCookie(r, token)
	}
	return r
}

func TestWhoamiReadsTheIdentity(t *testing.T) {
	fake := kratostest.New(t)
	client := NewClient(fake.URL + "/")
	fake.Set("full", kratostest.Session{
		IdentityID: "id-1", Email: "User-1@Example.com", Username: "user-1", Name: "User One",
		Metadata: map[string]any{"role": "admin", "legacy_casdoor_id": "sub-1"},
	})
	got, err := client.Whoami(requestWith("full"))
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "id-1" || got.Email != "user-1@example.com" || !got.EmailVerified || got.Username != "user-1" ||
		got.Name != "User One" || got.Role != "admin" || got.LegacyID != "sub-1" {
		t.Errorf("identity = %+v", got)
	}

	fake.Set("odd", kratostest.Session{IdentityID: "id-2", Email: "b@example.com", Unverified: true,
		Metadata: map[string]any{"role": []string{"admin"}, "legacy_casdoor_id": 7}})
	got, err = client.Whoami(requestWith("odd"))
	if err != nil {
		t.Fatal(err)
	}
	if got.EmailVerified || got.Role != "" || got.LegacyID != "" {
		t.Errorf("identity = %+v; unverified address or malformed metadata was trusted", got)
	}
}

func TestWhoamiRefusesEverythingButAnActiveSession(t *testing.T) {
	fake := kratostest.New(t)
	client := NewClient(fake.URL)
	fake.Set("inactive", kratostest.Session{IdentityID: "id", Inactive: true})
	fake.Set("expired", kratostest.Session{IdentityID: "id", ExpiresAt: time.Now().Add(-time.Second)})
	fake.Set("no-identity", kratostest.Session{})
	fake.Set("aal1", kratostest.Session{IdentityID: "id", NeedsAAL2: true})
	for token, want := range map[string]error{
		"": ErrNoSession, "unknown": ErrNoSession, "inactive": ErrNoSession, "expired": ErrNoSession,
		"no-identity": ErrNoSession, "aal1": ErrSecondFactor,
	} {
		if _, err := client.Whoami(requestWith(token)); !errors.Is(err, want) {
			t.Errorf("%q: err = %v, want %v", token, err, want)
		}
	}

	fake.FailWith(http.StatusInternalServerError)
	if _, err := client.Whoami(requestWith("unknown")); !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v, want ErrUnavailable", err)
	}
	fake.FailWith(http.StatusFound)
	if _, err := client.Whoami(requestWith("unknown")); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a redirect: err = %v, want ErrUnavailable", err)
	}
	if _, err := NewClient("http://127.0.0.1:1").Whoami(requestWith("x")); !errors.Is(err, ErrUnavailable) {
		t.Errorf("connection refused: err = %v, want ErrUnavailable", err)
	}
}

func TestWhoamiCache(t *testing.T) {
	fake := kratostest.New(t)
	client := NewClient(fake.URL)
	now := time.Now()
	client.now = func() time.Time { return now }
	fake.Set("a", kratostest.Session{IdentityID: "id-a", ExpiresAt: now.Add(time.Hour)})
	fake.Set("b", kratostest.Session{IdentityID: "id-b", ExpiresAt: now.Add(CacheTTL / 2)})
	calls := func(token string, want int, wantErr error) {
		t.Helper()
		if _, err := client.Whoami(requestWith(token)); !errors.Is(err, wantErr) {
			t.Fatalf("%s: err = %v, want %v", token, err, wantErr)
		}
		if got := fake.Calls(); got != want {
			t.Fatalf("%s: %d whoami calls, want %d", token, got, want)
		}
	}
	calls("a", 1, nil)
	calls("a", 1, nil)
	calls("b", 2, nil) // another cookie never sees a's answer
	fake.Remove("a")
	now = now.Add(CacheTTL - time.Second)
	calls("a", 2, nil)
	calls("b", 3, ErrNoSession) // the session ended before the cache entry would have
	now = now.Add(2 * time.Second)
	calls("a", 4, ErrNoSession)
	calls("a", 5, ErrNoSession) // refusals are not cached: signing in works at once
}

func TestWhoamiSharesOneCall(t *testing.T) {
	fake := kratostest.New(t)
	fake.Set("a", kratostest.Session{IdentityID: "id-a"})
	client := NewClient(fake.URL)
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			if id, err := client.Whoami(requestWith("a")); err != nil || id.ID != "id-a" {
				t.Errorf("identity %v, err %v", id, err)
			}
		})
	}
	wg.Wait()
	if got := fake.Calls(); got > 5 {
		t.Errorf("40 parallel requests made %d whoami calls", got)
	}
}

func TestForgetRefusesTheSessionUntilNoAnswerCanBeStale(t *testing.T) {
	fake := kratostest.New(t)
	client := NewClient(fake.URL)
	now := time.Now()
	client.now = func() time.Time { return now }
	fake.Set("a", kratostest.Session{IdentityID: "id", ExpiresAt: now.Add(time.Hour)})
	fake.Set("other-device", kratostest.Session{IdentityID: "id", ExpiresAt: now.Add(time.Hour)})
	for _, token := range []string{"a", "other-device"} {
		if _, err := client.Whoami(requestWith(token)); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.Forget(requestWith("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Whoami(requestWith("a")); !errors.Is(err, ErrNoSession) {
		t.Errorf("err = %v right after the logout, want ErrNoSession", err)
	}
	if _, err := client.Whoami(requestWith("other-device")); err != nil {
		t.Errorf("another device was signed out too: %v", err)
	}
	if err := client.Forget(requestWith("")); err != nil {
		t.Errorf("signing out without a session: %v", err)
	}
	fake.FailWith(http.StatusBadGateway)
	if err := client.Forget(requestWith("never-seen")); !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v, want the outage reported", err)
	}
}

// TestSlowOutageFailsFast: every request passes through whoami, so a Kratos that
// swallows packets must not cost each of them the full timeout.
func TestSlowOutageFailsFast(t *testing.T) {
	calls := 0
	now := time.Now()
	client := NewClient("http://kratos.invalid")
	client.now = func() time.Time { return now }
	client.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		now = now.Add(whoamiTimeout)
		return nil, errors.New("timeout")
	})
	for range 3 {
		if _, err := client.Whoami(requestWith("a")); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	}
	if calls != 1 {
		t.Errorf("%d calls during the pause, want 1", calls)
	}
	now = now.Add(failurePause)
	_, _ = client.Whoami(requestWith("a"))
	if calls != 2 {
		t.Errorf("%d calls after the pause, want a retry", calls)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCacheIsBounded(t *testing.T) {
	fake := kratostest.New(t)
	fake.Set("a", kratostest.Session{IdentityID: "id"})
	client := NewClient(fake.URL)
	for i := range maxCacheEntries {
		client.cache[cacheKey{byte(i), byte(i >> 8), 1}] = cacheEntry{identity: &Identity{}, until: time.Now().Add(time.Hour)}
	}
	if _, err := client.Whoami(requestWith("a")); err != nil {
		t.Fatal(err)
	}
	if len(client.cache) > maxCacheEntries {
		t.Errorf("%d cache entries, want at most %d", len(client.cache), maxCacheEntries)
	}
}

func TestDisplayName(t *testing.T) {
	for want, value := range map[string]any{
		"User One": map[string]any{"first": "User", "last": "One"},
		"User":     " User ",
		"":         42,
	} {
		if got := displayName(value); got != want {
			t.Errorf("displayName(%v) = %q, want %q", value, got, want)
		}
	}
}
