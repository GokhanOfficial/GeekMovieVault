package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"geekmovievault/internal/provider"
	"geekmovievault/internal/proxy"
)

// TestSharedLinkOpensOnlyWhatWasShared drives a minted token through the middleware
// and each route that resolves a title.
func TestSharedLinkOpensOnlyWhatWasShared(t *testing.T) {
	const source = "stub:1080p:abcdef0123456789"
	upstream := hlsServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("movie bytes"))
	})
	h, fake := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {
		f.candidate = provider.Candidate{Provider: "stub", Quality: "1080p", Format: "mp4", URL: upstream.URL + "/v.mp4"}
	})
	user := newUser(t, h.DB, "alice", false)

	mint := func(identity string) string {
		rec := doGet(h.StreamToken, "/api/auth/stream-token?"+identity, withUser(&user))
		statusIs(t, rec, http.StatusOK)
		return decodeMap(t, rec)["token"].(string)
	}
	open := func(route http.HandlerFunc, path, identity, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path+"?src="+source+"&"+identity+"&token="+url.QueryEscape(token), nil)
		rec := httptest.NewRecorder()
		h.Auth.StreamOptional(route).ServeHTTP(rec, req)
		return rec
	}

	const movie, episode = "media=tmdb:movie:603&type=movie", "media=tmdb:serie:1399&type=serie&season=2&episode=9"
	routes := map[string]http.HandlerFunc{
		"/api/stream/play": h.Play, "/api/stream/direct": h.Direct, "/api/stream/download": h.Download,
	}
	for shared, others := range map[string][]string{
		movie: {"media=tmdb:movie:604&type=movie", "media=tmdb:serie:603&type=serie", episode},
		episode: {
			movie, "media=tmdb:serie:1399&type=serie",
			"media=tmdb:serie:1399&type=serie&season=2&episode=10",
			"media=tmdb:serie:1399&type=serie&season=3&episode=9",
			"media=tmdb:anime:1399&type=anime&season=2&episode=9",
		},
	} {
		token := mint(shared)
		for path, route := range routes {
			if rec := open(route, path, shared, token); rec.Code != http.StatusOK && rec.Code != http.StatusFound {
				t.Errorf("%s refused the shared title %s: %d %s", path, shared, rec.Code, rec.Body)
			}
			before := len(fake.resolvedIDs())
			for _, other := range others {
				rec := open(route, path, other, token)
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "link_forbidden") {
					t.Errorf("%s with a link for %s opened %s: %d", path, shared, other, rec.Code)
				}
			}
			if len(fake.resolvedIDs()) != before {
				t.Errorf("%s asked a provider about a title the link does not cover", path)
			}
		}
	}

	// A channel is not a title, so no link covers it.
	if rec := open(h.LivePlay, "/api/stream/live/card/play", movie, mint(movie)); rec.Code != http.StatusForbidden {
		t.Errorf("live channel with a shared link = %d, want 403", rec.Code)
	}
}
