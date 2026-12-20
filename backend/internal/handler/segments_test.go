package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"geekmovievault/internal/models"
	"geekmovievault/internal/segments"
)

func TestSegmentsRequestValidation(t *testing.T) {
	h := &Handler{}
	viewer := &models.User{ID: 1}
	for _, tc := range []struct {
		name, id, query string
		user            *models.User
		status          int
	}{
		{"requires authentication", "tmdb:movie:603", "", nil, http.StatusUnauthorized},
		{"invalid ID", "123", "", viewer, http.StatusBadRequest},
		{"legacy ID", "legacy:123", "", viewer, http.StatusGone},
		{"invalid type", "tmdb:movie:603", "type=tv", viewer, http.StatusBadRequest},
		{"type mismatch", "tmdb:serie:603", "type=anime&season=1&episode=1", viewer, http.StatusBadRequest},
		{"missing season", "tmdb:serie:603", "episode=1", viewer, http.StatusBadRequest},
		{"missing episode", "tmdb:anime:603", "season=0", viewer, http.StatusBadRequest},
		{"noninteger season", "tmdb:serie:603", "season=one&episode=1", viewer, http.StatusBadRequest},
		{"negative season", "tmdb:anime:603", "season=-1&episode=1", viewer, http.StatusBadRequest},
		{"zero episode", "tmdb:serie:603", "season=0&episode=0", viewer, http.StatusBadRequest},
		{"noninteger episode", "tmdb:anime:603", "season=1&episode=1.5", viewer, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := []reqOpt{withPathValue("mediaID", tc.id)}
			if tc.user != nil {
				opts = append(opts, withUser(tc.user))
			}
			rec := doGet(h.Segments, "/api/media/media/"+tc.id+"/segments?"+tc.query, opts...)
			statusIs(t, rec, tc.status)
		})
	}
}

func TestSegmentsReturnsEmptyArraysWhenRequestIsCanceled(t *testing.T) {
	h := &Handler{}
	r := httptest.NewRequest(http.MethodGet, "/api/media/media/tmdb:movie:603/segments?season=nope&episode=-1", nil)
	r.SetPathValue("mediaID", "tmdb:movie:603")
	withUser(&models.User{ID: 1})(r)
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	r = r.WithContext(ctx)
	rec := httptest.NewRecorder()
	h.Segments(rec, r)
	statusIs(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"segments":[],"sources":[]}` {
		t.Errorf("response = %s", got)
	}
}

type segmentTestTransport func(*http.Request) (*http.Response, error)

func (f segmentTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestSegmentsAcceptsSeasonZeroAndSerializesOpenEnd(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/v4/media" || q.Get("tmdb_id") != "603" || q.Get("season") != "0" || q.Get("episode") != "1" {
			t.Errorf("unexpected upstream path or query: %s", r.URL)
		}
		fmt.Fprint(w, `{"credits":[{"start_ms":1260250,"end_ms":null}]}`)
	}))
	defer upstream.Close()
	localURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	httpClient := upstream.Client()
	transport := http.DefaultTransport
	httpClient.Transport = segmentTestTransport(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = localURL.Scheme, localURL.Host
		return transport.RoundTrip(r)
	})

	h := &Handler{SegmentsClient: segments.NewClient("", nil, httpClient)}
	rec := doGet(h.Segments, "/api/media/media/tmdb:serie:603/segments?type=serie&season=0&episode=1",
		withUser(&models.User{ID: 1}), withPathValue("mediaID", "tmdb:serie:603"))
	statusIs(t, rec, http.StatusOK)
	want := `{"segments":[{"type":"outro","start":1260.25,"end":null,"source":"theintrodb"}],"sources":["theintrodb"]}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("response = %s, want %s", got, want)
	}
}
