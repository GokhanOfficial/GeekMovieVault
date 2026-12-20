package handler

// direct_test.go covers GET /api/stream/direct — the one route that hands a
// provider URL to the caller.
//
// Everywhere else in this API a provider URL is server-side only (see
// internal/provider/types.go). This file is where that exception is pinned, so it
// asserts the parts of it that can be broken without anybody noticing:
//
//   - the URL is revealed only to a signed-in caller, in either mode;
//   - the redirect is 302 + no-store, never 301 (a cacheable signed URL);
//   - a URL the media policy refuses is a 502 in BOTH modes, and writes no log;
//   - the log row is the shared find-or-create one, so two presses are one row.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"geekmovievault/internal/provider"
	"geekmovievault/internal/proxy"
)

// directURL builds a /api/stream/direct request target. `extra` goes on verbatim,
// so a test can append `&as=json`.
func directURL(sourceID, media, mediaType, extra string) string {
	return strings.Replace(playURL(sourceID, media, mediaType, extra), "/api/stream/play", "/api/stream/direct", 1)
}

// downloadLogCount counts download_logs rows for one user.
func downloadLogCount(t *testing.T, h *Handler, userID int) int {
	t.Helper()
	var n int
	if err := h.DB.Get(&n, `SELECT COUNT(*) FROM download_logs WHERE user_id = ?`, userID); err != nil {
		t.Fatalf("count download_logs: %v", err)
	}
	return n
}

// TestDirectRedirectsToTheResolvedURL is the route's contract, and the proof that
// it resolves rather than replaying a cached URL: the `Location` must be the
// candidate the provider answered with THIS request.
func TestDirectRedirectsToTheResolvedURL(t *testing.T) {
	h, fake := playbackHandler(t, nil)
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Direct, directURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""), withUser(&user))

	statusIs(t, rec, http.StatusFound)
	if got, want := rec.Header().Get("Location"), fake.candidate.URL; got != want {
		t.Errorf("Location = %q, want the resolved candidate %q", got, want)
	}
	// no-store is not decoration: the Location is a signed URL that expires, and a
	// cache that keeps it hands a dead link to the next caller.
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if body := rec.Body.String(); body != "" {
		t.Errorf("a 302 carries a body: %q", body)
	}
}

// TestDirectLogsOneRowPerTitlePerTwelveHours pins the dedup contract rather than a
// literal "one row per press".
//
// createOrFetchDownloadLog is find-or-create within 12 h, and the admin panel's
// "downloads" count is built on that. A change to a bare INSERT would make this
// route's presses and /play's presses count differently in the same table.
func TestDirectLogsOneRowPerTitlePerTwelveHours(t *testing.T) {
	h, _ := playbackHandler(t, nil)
	user := newUser(t, h.DB, "alice", false)
	target := directURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "")

	if got := downloadLogCount(t, h, user.ID); got != 0 {
		t.Fatalf("%d log rows before any press, want 0", got)
	}

	statusIs(t, doGet(h.Direct, target, withUser(&user)), http.StatusFound)
	if got := downloadLogCount(t, h, user.ID); got != 1 {
		t.Fatalf("%d log rows after one press, want 1", got)
	}

	statusIs(t, doGet(h.Direct, target, withUser(&user)), http.StatusFound)
	if got := downloadLogCount(t, h, user.ID); got != 1 {
		t.Errorf("%d log rows after two presses, want 1: the helper is find-or-create within 12h", got)
	}

	// The bytes column is NOT invented. This route transfers nothing through this
	// server, and handler/admin.go sums that column for the dashboard's transfer
	// total — writing the CDN's size here would corrupt it.
	var bytes int
	if err := h.DB.Get(&bytes, `SELECT bytes_transferred FROM download_logs WHERE user_id = ?`, user.ID); err != nil {
		t.Fatalf("read bytes_transferred: %v", err)
	}
	if bytes != 0 {
		t.Errorf("bytes_transferred = %d, want 0: this endpoint transfers no bytes", bytes)
	}
}

// TestDirectRefusesAnAnonymousCaller keeps the redirect target behind the session.
//
// A Location header is a credential-shaped thing: it is a working, signed link to
// a film. The check that matters is not only the status but that no Location
// leaked on the refusal — a handler that wrote the header before checking the
// session would pass a status-only assertion.
func TestDirectRefusesAnAnonymousCaller(t *testing.T) {
	h, fake := playbackHandler(t, nil)

	rec := doGet(h.Direct, directURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""))

	statusIs(t, rec, http.StatusUnauthorized)
	if got := rec.Header().Get("Location"); got != "" {
		t.Errorf("an anonymous refusal carried Location: %q", got)
	}
	if ids := fake.resolvedIDs(); len(ids) != 0 {
		t.Errorf("an anonymous caller reached Resolve %d times", len(ids))
	}
}

// TestDirectJSONModeAnswersTheURLElsewhere is Part B's copy button, which cannot
// use the redirect.
//
// A fetch with redirect:'manual' gives an opaque response with no readable
// Location, and redirect:'follow' would start downloading the film to learn its
// address. So the copy button needs this mode, and the mode has to answer the same
// thing under the same rules as the redirect.
func TestDirectJSONModeAnswersTheURLElsewhere(t *testing.T) {
	h, fake := playbackHandler(t, nil)
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Direct, directURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&as=json"), withUser(&user))

	statusIs(t, rec, http.StatusOK)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("Location"); got != "" {
		t.Errorf("the JSON mode also set Location: %q — it must answer in the body only", got)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var body struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	if body.URL != fake.candidate.URL {
		t.Errorf("url = %q, want the resolved candidate %q", body.URL, fake.candidate.URL)
	}

	// It logs the press exactly as the redirect does — one handler, one vocabulary.
	if got := downloadLogCount(t, h, user.ID); got != 1 {
		t.Errorf("%d log rows from a JSON-mode press, want 1", got)
	}
}

// TestDirectJSONModeIsNotReachableAnonymously is the same gate on the second
// mode, asserted on the BODY.
//
// The redirect mode's failure is a leaked Location; this mode's is a leaked URL in
// a 200 somebody might not read the status of.
func TestDirectJSONModeIsNotReachableAnonymously(t *testing.T) {
	h, fake := playbackHandler(t, nil)

	rec := doGet(h.Direct, directURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&as=json"))

	statusIs(t, rec, http.StatusUnauthorized)
	if strings.Contains(rec.Body.String(), fake.candidate.URL) {
		t.Errorf("an anonymous JSON-mode request carried the URL: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"url"`) {
		t.Errorf("an anonymous JSON-mode request carried a url field: %s", rec.Body.String())
	}
}

// TestDirectAppliesTheMediaPolicyInBothModes is the security check that must not
// be skippable by choosing the other output.
//
// The URL comes from a third party's answer. A host this deployment refuses is a
// 502 with the same message /play gives — never a redirect, never a body — and no
// log row: nothing was pressed, because nothing was issued.
func TestDirectAppliesTheMediaPolicyInBothModes(t *testing.T) {
	// Plain http on a loopback address: the production policy's address check runs
	// before any allow-list, so this is refused there unconditionally. Here the
	// handler is built with a test policy that mirrors "https only" — see the
	// note at the top of stream_test.go.
	for _, extra := range []string{"", "&as=json"} {
		label := "redirect"
		if extra != "" {
			label = "json"
		}
		t.Run(label, func(t *testing.T) {
			h, fake := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {})
			fake.candidate.URL = "http://127.0.0.1:9/play.m3u8"
			user := newUser(t, h.DB, "alice", false)

			rec := doGet(h.Direct, directURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", extra), withUser(&user))

			statusIs(t, rec, http.StatusBadGateway)
			if got := rec.Header().Get("Location"); got != "" {
				t.Errorf("a refused URL was redirected to: %q", got)
			}
			if strings.Contains(rec.Body.String(), "127.0.0.1") {
				t.Errorf("the refusal echoed the refused URL: %s", rec.Body.String())
			}
			bodyContains(t, rec, "güvenlik politikasına uymuyor")
			if got := downloadLogCount(t, h, user.ID); got != 0 {
				t.Errorf("%d log rows for a refused URL, want 0: nothing was issued", got)
			}
		})
	}
}

// TestDirectAnswersAStaleSourceWith409NotARedirect keeps the two routes' failure
// vocabulary identical, which is the reason they share one helper.
//
// A row whose id no longer names one stream is recoverable by refreshing the list.
// Handing out a redirect here would be worse than on /play: the caller would get a
// 302 to a stream they did not choose.
func TestDirectAnswersAStaleSourceWith409(t *testing.T) {
	h, _ := playbackHandler(t, func(f *fakeSources, _ *proxy.Streamer) {
		f.resolveErr = provider.ErrSourceAmbiguous
	})
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Direct, directURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", ""), withUser(&user))

	statusIs(t, rec, http.StatusConflict)
	bodyContains(t, rec, `"code":"source_stale"`)
	if got := rec.Header().Get("Location"); got != "" {
		t.Errorf("a stale source was redirected to: %q", got)
	}
}
