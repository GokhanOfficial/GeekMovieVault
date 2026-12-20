package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"

	"geekmovievault/internal/provider"
)

// sourcesOut is the decoded shape of GET /api/media/{id}/sources.
type sourcesOut struct {
	Sources []struct {
		ID       string `json:"id"`
		Provider string `json:"provider"`
		Quality  string `json:"quality"`
		Format   string `json:"format"`
		Lang     string `json:"lang"`
	} `json:"sources"`
	Count   int      `json:"count"`
	Partial bool     `json:"partial"`
	Missing []string `json:"missing_providers"`
}

// TestSourcesRequireAuthentication keeps the fan-out metered.
//
// One /sources call is a dozen requests to a dozen third-party sites. Anonymous
// access would make this server the load generator, and the provider sites' rate
// limits are exactly what would then decide whether the deployment works.
func TestSourcesRequireAuthentication(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	id := mediaID(603, "movie")

	rec := doGet(h.Sources, "/api/media/"+id+"/sources?type=movie", withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusUnauthorized)
	bodyContains(t, rec, "giriş")

	if got := len(fake.requests()); got != 0 {
		t.Errorf("%d provider fan-outs ran for an anonymous request", got)
	}
}

// TestSourcesValidatesTheMediaID keeps junk from becoming a sidecar request.
func TestSourcesValidatesTheMediaID(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)

	for _, id := range []string{"603", "0", "-1", "abc", "1.5", "tmdb:tv:603", "tmdb:movie:0603", "tmdb:movie:"} {
		rec := doGet(h.Sources, "/api/media/"+id+"/sources?type=movie",
			withUser(&user), withPathValue("mediaID", id))
		statusIs(t, rec, http.StatusBadRequest)
	}
	if got := len(fake.requests()); got != 0 {
		t.Errorf("%d provider fan-outs ran for a malformed id", got)
	}
}

// TestSourcesExplainsALegacyID keeps a migrated favourite answerable in the right
// terms: 410 with an explanation, not a 400 that reads as a client bug.
func TestSourcesExplainsALegacyID(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.Sources, "/api/media/legacy:550/sources?type=movie",
		withUser(&user), withPathValue("mediaID", "legacy:550"))
	statusIs(t, rec, http.StatusGone)

	if got := len(fake.requests()); got != 0 {
		t.Errorf("%d provider fan-outs ran for a legacy id; it has no TMDB counterpart", got)
	}
}

// TestSourcesRejectsATypeThatDisagreesWithTheID keeps a client bug visible rather
// than picking one of the two values: a series page for a film id is not a
// question the server should answer by guessing.
func TestSourcesRejectsATypeThatDisagreesWithTheID(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")

	rec := doGet(h.Sources, "/api/media/"+id+"/sources?type=serie",
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusBadRequest)
	bodyContains(t, rec, "uyuşmuyor")

	if got := len(fake.requests()); got != 0 {
		t.Errorf("%d provider fan-outs ran for a mismatched type", got)
	}
}

// TestSourcesRequiresSeasonAndEpisodeTogether covers the half-specified episode.
//
// The sidecar rejects season-without-episode, so forwarding it spends a request
// only to learn what the handler already knows. Answering 400 here also keeps the
// client's own bug visible instead of surfacing it as the sidecar's complaint.
func TestSourcesRequiresSeasonAndEpisodeTogether(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(1396, "serie")

	for _, query := range []string{"?season=1", "?episode=2", "?season=1&episode=0", "?season=0&episode=2"} {
		rec := doGet(h.Sources, "/api/media/"+id+"/sources"+query,
			withUser(&user), withPathValue("mediaID", id))
		statusIs(t, rec, http.StatusBadRequest)
		bodyContains(t, rec, "season")
	}
	if got := len(fake.requests()); got != 0 {
		t.Errorf("%d provider fan-outs ran for a half-specified episode", got)
	}
}

// TestSourcesRejectsEpisodeParametersOnAMovie keeps a film from being asked for
// "season 1 episode 1": a bundle given those for a film either errors or returns
// an unrelated stream.
func TestSourcesRejectsEpisodeParametersOnAMovie(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")

	rec := doGet(h.Sources, "/api/media/"+id+"/sources?season=1&episode=1",
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusBadRequest)
	bodyContains(t, rec, "film")

	if got := len(fake.requests()); got != 0 {
		t.Errorf("%d provider fan-outs ran for a film with an episode", got)
	}
}

// TestSourcesHappyPath covers the contract the player consumes.
func TestSourcesHappyPath(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")

	rec := doGet(h.Sources, "/api/media/"+id+"/sources?type=movie",
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusOK)

	var out sourcesOut
	decode(t, rec, &out)
	if len(out.Sources) != 2 {
		t.Fatalf("sources = %d, want 2", len(out.Sources))
	}
	if out.Count != len(out.Sources) {
		t.Errorf("count = %d but %d sources were sent", out.Count, len(out.Sources))
	}
	if out.Partial {
		t.Error("partial = true although every provider answered")
	}
	if out.Missing == nil {
		t.Error("missing_providers is null; the client reads it as a list")
	}
	for i, s := range out.Sources {
		if s.ID == "" {
			t.Errorf("sources[%d] has no id; the player has nothing to ask /api/stream/play for", i)
		}
		if s.Provider == "" || s.Quality == "" || s.Format == "" {
			t.Errorf("sources[%d] = %+v, want provider/quality/format so the UI can label it", i, s)
		}
	}
	if out.Sources[0].Format != string(provider.FormatHLS) {
		t.Errorf("sources[0].format = %q, want the HLS format from the candidate", out.Sources[0].Format)
	}

	reqs := fake.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d fan-out requests, want 1", len(reqs))
	}
	if reqs[0].TMDBID != 603 {
		t.Errorf("fan-out TMDBID = %d, want 603", reqs[0].TMDBID)
	}
	if reqs[0].MediaType != "movie" {
		t.Errorf("fan-out media type = %q, want the wire value \"movie\"", reqs[0].MediaType)
	}
	if reqs[0].Season != 0 || reqs[0].Episode != 0 {
		t.Errorf("fan-out season/episode = %d/%d, want 0/0 for a film", reqs[0].Season, reqs[0].Episode)
	}
}

// TestSourcesUsesTheSidecarMediaTypeVocabulary pins the wire values.
//
// The sidecar accepts "movie", "series" and "anime" — NOT "serie" and not "tv".
// A request carrying the project's own vocabulary is a 400 from /streams, i.e. a
// playable series reported as unavailable. The mapping lives in one place
// (providerMediaType) and this test is what keeps it honest.
func TestSourcesUsesTheSidecarMediaTypeVocabulary(t *testing.T) {
	tests := []struct {
		mediaType string
		tmdbID    int
		query     string
		want      string
	}{
		{"movie", 603, "", "movie"},
		{"serie", 1396, "?season=1&episode=1", "series"},
		{"anime", 5114, "?season=1&episode=1", "anime"},
	}
	for _, tc := range tests {
		t.Run(tc.mediaType, func(t *testing.T) {
			h, _, fake := newTestHandlerWithSources(t)
			user := newUser(t, h.DB, "alice", false)
			id := mediaID(tc.tmdbID, tc.mediaType)

			query := "?type=" + tc.mediaType
			if tc.query != "" {
				query += "&" + strings.TrimPrefix(tc.query, "?")
			}
			rec := doGet(h.Sources, "/api/media/"+id+"/sources"+query,
				withUser(&user), withPathValue("mediaID", id))
			statusIs(t, rec, http.StatusOK)

			reqs := fake.requests()
			if len(reqs) != 1 {
				t.Fatalf("%d fan-out requests, want 1", len(reqs))
			}
			if reqs[0].MediaType != tc.want {
				t.Errorf("fan-out media type = %q, want %q", reqs[0].MediaType, tc.want)
			}
			if reqs[0].TMDBID != tc.tmdbID {
				t.Errorf("fan-out TMDBID = %d, want %d", reqs[0].TMDBID, tc.tmdbID)
			}
			if tc.query != "" && (reqs[0].Season != 1 || reqs[0].Episode != 1) {
				t.Errorf("fan-out season/episode = %d/%d, want 1/1", reqs[0].Season, reqs[0].Episode)
			}
		})
	}
}

// TestSourcesReportsAPartialAnswer keeps one slow provider from hiding the ones
// that answered: the UI renders "some sources are missing", never a failure.
func TestSourcesReportsAPartialAnswer(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")
	fake.result = &provider.SourcesResult{
		Sources: []provider.Source{{
			ID: "stub:1080p:0011223344556677", Provider: "stub", Quality: "1080p",
			Format: provider.FormatHLS, Lang: "tr",
		}},
		Partial: true,
		Missing: []string{"slowflix", "deadflix"},
	}

	rec := doGet(h.Sources, "/api/media/"+id+"/sources",
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusOK)

	var out sourcesOut
	decode(t, rec, &out)
	if !out.Partial {
		t.Error("partial = false although two providers did not answer")
	}
	if len(out.Sources) != 1 {
		t.Errorf("sources = %d, want the one that answered", len(out.Sources))
	}
	if fmt.Sprint(out.Missing) != "[slowflix deadflix]" {
		t.Errorf("missing_providers = %v, want the names the UI renders", out.Missing)
	}
}

// TestSourcesMapsAnUnavailableSidecarToServiceUnavailable keeps the retry advice
// correct: a sidecar that cannot be reached is the one case where "try again in a
// few minutes" is the right thing to tell the user.
func TestSourcesMapsAnUnavailableSidecarToServiceUnavailable(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")
	fake.sourcesErr = fmt.Errorf("sidecar is down: %w", provider.ErrUnavailable)

	rec := doGet(h.Sources, "/api/media/"+id+"/sources",
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusServiceUnavailable)
	// The provider's own error text must not reach the browser: it names an
	// internal host and, in the client's wrapping, the request it made.
	for _, forbidden := range []string{"sidecar is down", "http://", "https://"} {
		if strings.Contains(rec.Body.String(), forbidden) {
			t.Errorf("the error body contains %q: %s", forbidden, rec.Body.String())
		}
	}
}

// TestSourcesTreatsATimeoutAsAPartialAnswer is the UX contract.
//
// Resolution routinely takes longer than the budget (measured: 8–43 s for an
// episode), so a timeout means "nobody answered in time", not "this title is
// broken". A 200 with an empty list and partial=true is what the UI already knows
// how to render.
func TestSourcesTreatsATimeoutAsAPartialAnswer(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")
	fake.sourcesErr = fmt.Errorf("budget expired: %w", provider.ErrTimeout)

	rec := doGet(h.Sources, "/api/media/"+id+"/sources",
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusOK)

	var out sourcesOut
	decode(t, rec, &out)
	if !out.Partial {
		t.Error("partial = false after a timeout; the UI would render \"this title is unavailable\"")
	}
	if out.Sources == nil {
		t.Error("sources is null, want [] (the client reads .length)")
	}
	if out.Missing == nil {
		t.Error("missing_providers is null, want []")
	}
	if out.Count != 0 {
		t.Errorf("count = %d, want 0", out.Count)
	}
}

// TestSourcesMapsARejectedRequestToBadRequest keeps a content-shape problem out of
// the 5xx class: a retry cannot fix an id the sidecar refuses, so telling the user
// to retry would be wrong.
func TestSourcesMapsARejectedRequestToBadRequest(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")
	fake.sourcesErr = fmt.Errorf("unknown media type: %w", provider.ErrBadRequest)

	rec := doGet(h.Sources, "/api/media/"+id+"/sources",
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusBadRequest)
}

// TestSourcesNeverLeaksASourceURLOrHeaders is the security boundary.
//
// provider.Source carries no URL and no headers by construction, and this is the
// test that a future field cannot quietly turn the endpoint into a CDN-link
// dispenser: the client must reach playback through /api/stream/play, so the real
// URL and the provider's Referer/Cookie stay on the server.
func TestSourcesNeverLeaksASourceURLOrHeaders(t *testing.T) {
	h, _, _ := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")

	rec := doGet(h.Sources, "/api/media/"+id+"/sources",
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusOK)

	raw := rec.Body.String()
	for _, forbidden := range []string{
		"cdn.example", "play.m3u8", "Referer", "Cookie", "headers", `"url"`,
	} {
		if strings.Contains(raw, forbidden) {
			t.Errorf("the sources payload contains %q:\n%s", forbidden, raw)
		}
	}

	// The same guarantee on the wire representation, not just this response: the
	// fake's candidate has both a URL and a Referer, and neither may appear.
	encoded, err := json.Marshal(decodeMap(t, rec))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), "cdn.example") {
		t.Errorf("a source URL reached the client: %s", encoded)
	}

	// Substring checks only catch a field that happens to carry the fake's own
	// strings. The key set is what makes this a boundary rather than a spelling
	// test: a field added to provider.Source — a URL, a header map, an expiry —
	// ships a key nobody here listed, and this fails even if its value is empty in
	// the fixture. The player needs exactly these six and reaches the bytes only
	// through /api/stream/play.
	//
	// `display` was added deliberately (Task 4, P3): `provider` became the
	// namespaced working key (`<manifest_id>-<provider_id>`) that SourceID, the
	// cache and provider_stats all key on, so it is not a string to show a viewer.
	// `display` is the manifest's human name for it. It carries no URL, no header
	// and no upstream detail — anything like that must fail this list.
	wantKeys := []string{"display", "format", "id", "lang", "provider", "quality"}
	for i, raw := range decodeMap(t, rec)["sources"].([]any) {
		src, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("sources[%d] is %T, want an object", i, raw)
		}
		got := make([]string, 0, len(src))
		for k := range src {
			got = append(got, k)
		}
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(wantKeys, ",") {
			t.Errorf("sources[%d] keys = %v, want %v: a new field here is a new thing the client receives",
				i, got, wantKeys)
		}
	}
}

// TestSourcesRefusesWithoutAProviderClient keeps a misconfigured deployment
// honest: with no sidecar there is no fan-out to attempt, and 503 says so instead
// of a 200 with an empty list that reads as "this title has no sources".
func TestSourcesRefusesWithoutAProviderClient(t *testing.T) {
	h, _ := newTestHandler(t)
	h.Providers = nil
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")

	rec := doGet(h.Sources, "/api/media/"+id+"/sources",
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusServiceUnavailable)
}

// TestSourcesAcceptsAnAbsentType keeps the id self-describing on this route too:
// `type` is optional because the id already carries the kind, and requiring both
// would make a client repeat itself.
func TestSourcesAcceptsAnAbsentType(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(1396, "serie")

	rec := doGet(h.Sources, "/api/media/"+id+"/sources?season=2&episode=5",
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusOK)

	reqs := fake.requests()
	if len(reqs) != 1 || reqs[0].MediaType != "series" {
		t.Errorf("fan-out = %+v, want one \"series\" request", reqs)
	}
	if len(reqs) == 1 && (reqs[0].Season != 2 || reqs[0].Episode != 5) {
		t.Errorf("fan-out season/episode = %d/%d, want 2/5", reqs[0].Season, reqs[0].Episode)
	}
}
