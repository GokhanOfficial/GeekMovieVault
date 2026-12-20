package handler

// playback_continuity_test.go covers the two halves of the playback-continuity
// feature that live in the API: the source columns a progress write can carry, and
// the single-provider retry on /sources.
//
// The progress half is a round-trip test on purpose. The sanitiser lives in the
// store (internal/integrations.cleanSourceField) but the contract the frontend
// codes against is the handler's, so the assertions here are on what a client sees
// back from GET /api/user/continue-watching and GET /api/user/progress/{mediaID},
// not on the field the store happened to write.
//
// The /sources half is asserted at the wire: a targeted retry must reach the
// sidecar as `providers: ["<key>"]` with no `order` and no `cap`, because those two
// are a preference the server owns and a retry is asking about one provider, not
// about the pool. The cache half is a real provider.Client, not the fake: the rule
// that a filtered request bypasses the cache in both directions lives in
// streamsCached, and a fake that merely recorded the request would agree with a
// handler that had stopped setting Filter at all.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"geekmovievault/internal/config"
	"geekmovievault/internal/integrations"
	"geekmovievault/internal/models"
	"geekmovievault/internal/provider"
)

// progressWrite is the PUT /api/user/progress body these tests send.
type progressWrite struct {
	MediaID         string  `json:"media_id"`
	MediaType       string  `json:"media_type"`
	PositionSeconds float64 `json:"position_seconds"`
	DurationSeconds float64 `json:"duration_seconds"`
	SourceProvider  string  `json:"source_provider"`
	SourceQuality   string  `json:"source_quality"`
	SourceLang      string  `json:"source_lang"`
}

// progressRead is the decoded shape of both read endpoints: continue-watching wraps
// the list, the per-title endpoint wraps the same rows plus the latest.
type progressRead struct {
	Items  []integrations.ProgressItem `json:"items"`
	Latest *integrations.ProgressItem  `json:"latest"`
}

// putProgress writes one progress row through the handler and returns what the
// handler echoed back.
func putProgress(t *testing.T, h *Handler, user *models.User, body progressWrite) integrations.ProgressItem {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal progress body: %v", err)
	}
	rec := doRequest(h.UpsertProgress, http.MethodPut, "/api/user/progress", string(raw), withUser(user))
	statusIs(t, rec, http.StatusOK)
	var out struct {
		Item integrations.ProgressItem `json:"item"`
	}
	decode(t, rec, &out)
	return out.Item
}

func movieProgress(id string, provider, quality, lang string) progressWrite {
	return progressWrite{
		MediaID:         id,
		MediaType:       "movie",
		PositionSeconds: 600,
		DurationSeconds: 7200,
		SourceProvider:  provider,
		SourceQuality:   quality,
		SourceLang:      lang,
	}
}

// TestProgressSourceSurvivesBothReadPaths is the end-to-end case: what the player
// PUTs comes back from the shelf and from the per-title read, which is what the
// "continue with the source you were using" button is built from.
func TestProgressSourceSurvivesBothReadPaths(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")

	saved := putProgress(t, h, &user, movieProgress(id, "5-imu", "1080p", "tr"))
	if saved.SourceProvider != "5-imu" || saved.SourceQuality != "1080p" || saved.SourceLang != "tr" {
		t.Fatalf("echoed source = %q/%q/%q, want 5-imu/1080p/tr",
			saved.SourceProvider, saved.SourceQuality, saved.SourceLang)
	}
	if saved.SourceUpdatedAt == nil {
		t.Fatal("the write did not stamp source_updated_at")
	}

	shelf := doGet(h.GetContinueWatching, "/api/user/continue-watching?limit=20", withUser(&user))
	statusIs(t, shelf, http.StatusOK)
	var watching progressRead
	decode(t, shelf, &watching)
	if len(watching.Items) != 1 {
		t.Fatalf("continue-watching returned %d items, want 1", len(watching.Items))
	}
	item := watching.Items[0]
	if item.SourceProvider != "5-imu" || item.SourceQuality != "1080p" || item.SourceLang != "tr" {
		t.Errorf("continue-watching source = %q/%q/%q, want 5-imu/1080p/tr",
			item.SourceProvider, item.SourceQuality, item.SourceLang)
	}
	if item.SourceUpdatedAt == nil {
		t.Error("continue-watching dropped source_updated_at")
	}

	one := doGet(h.GetMediaProgress, "/api/user/progress/"+id, withUser(&user), withPathValue("mediaID", id))
	statusIs(t, one, http.StatusOK)
	var detail progressRead
	decode(t, one, &detail)
	if len(detail.Items) != 1 {
		t.Fatalf("per-title progress returned %d rows, want 1", len(detail.Items))
	}
	if detail.Items[0].SourceProvider != "5-imu" || detail.Items[0].SourceLang != "tr" {
		t.Errorf("per-title source = %q/%q, want 5-imu/tr",
			detail.Items[0].SourceProvider, detail.Items[0].SourceLang)
	}
	if detail.Latest == nil {
		t.Fatal("per-title progress has no latest row")
	}
	if detail.Latest.SourceProvider != "5-imu" || detail.Latest.SourceQuality != "1080p" {
		t.Errorf("latest source = %q/%q, want 5-imu/1080p",
			detail.Latest.SourceProvider, detail.Latest.SourceQuality)
	}
	if detail.Latest.SourceUpdatedAt == nil {
		t.Error("latest dropped source_updated_at")
	}
}

// TestProgressSourceIsSanitisedOnTheWayIn pins the three limits the API documents
// (128 / 32 / 32) and the control-character strip, through the endpoint rather than
// the helper: a client that sends padding or a newline gets a clean value back, and
// a provider that is only whitespace is no provider at all — in which case the
// quality and language that describe it go with it.
func TestProgressSourceIsSanitisedOnTheWayIn(t *testing.T) {
	long := strings.Repeat("p", 200)
	cases := []struct {
		name                    string
		provider, quality, lang string
		wantProvider            string
		wantQuality, wantLang   string
	}{
		{"padded", "  5-imu  ", " 1080p ", " tr ", "5-imu", "1080p", "tr"},
		{"control characters", "5-imu\u0001\u001f", "1080p\u0007", "t\tr", "5-imu", "1080p", "tr"},
		{"provider capped at 128", long, "1080p", "tr", strings.Repeat("p", 128), "1080p", "tr"},
		{"quality and lang capped at 32", "5-imu", strings.Repeat("q", 40), strings.Repeat("l", 40),
			"5-imu", strings.Repeat("q", 32), strings.Repeat("l", 32)},
		// No provider means no source: the quality and language are attributes of
		// the provider, so keeping them would describe a mirror that was never named.
		{"provider is only whitespace", "   ", "1080p", "tr", "", "", ""},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newTestHandler(t)
			user := newUser(t, h.DB, "alice", false)
			id := mediaID(700+i, "movie")

			saved := putProgress(t, h, &user, movieProgress(id, tc.provider, tc.quality, tc.lang))
			if saved.SourceProvider != tc.wantProvider {
				t.Errorf("source_provider = %q, want %q", saved.SourceProvider, tc.wantProvider)
			}
			if saved.SourceQuality != tc.wantQuality {
				t.Errorf("source_quality = %q, want %q", saved.SourceQuality, tc.wantQuality)
			}
			if saved.SourceLang != tc.wantLang {
				t.Errorf("source_lang = %q, want %q", saved.SourceLang, tc.wantLang)
			}
			if (saved.SourceUpdatedAt != nil) != (tc.wantProvider != "") {
				t.Errorf("source_updated_at = %v with provider %q, want a stamp only when a provider was named",
					saved.SourceUpdatedAt, tc.wantProvider)
			}
		})
	}
}

// seedProviderOrder gives provider_stats the two rows that make /sources send an
// order at all. Without them the handler's ordering read is empty and a test that
// asserted "the unfiltered request keeps its order" would be asserting nothing.
func seedProviderOrder(t *testing.T, h *Handler, mediaType string, keys ...string) {
	t.Helper()
	for i, key := range keys {
		if _, err := h.DB.Exec(
			`INSERT INTO provider_stats (provider_key, media_type, prior_rank) VALUES (?, ?, ?)`,
			key, mediaType, i+1); err != nil {
			t.Fatalf("seed provider_stats %s: %v", key, err)
		}
	}
}

// TestSourcesWithoutAProviderIsUnchanged is the other direction: leaving the
// parameter out must keep the server-owned ordering, which is what makes the
// listing page hit the cache.
//
// The three spellings of "no provider" are all checked, because an empty string that
// became a filter entry would reach the sidecar as `providers: [""]` — a request for
// a provider that cannot exist, answered with an empty list that the UI would render
// as "this title has no sources".
func TestSourcesWithoutAProviderIsUnchanged(t *testing.T) {
	cases := map[string]string{
		"absent":          "",
		"empty":           "&provider=",
		"only whitespace": "&provider=%20%20",
	}
	for name, suffix := range cases {
		t.Run(name, func(t *testing.T) {
			h, _, fake := newTestHandlerWithSources(t)
			seedProviderOrder(t, h, "movie", "5-imu", "1-good")
			user := newUser(t, h.DB, "alice", false)
			id := mediaID(603, "movie")

			rec := doGet(h.Sources, "/api/media/"+id+"/sources?type=movie"+suffix,
				withUser(&user), withPathValue("mediaID", id))
			statusIs(t, rec, http.StatusOK)

			reqs := fake.requests()
			if len(reqs) != 1 {
				t.Fatalf("%d provider fan-outs, want 1", len(reqs))
			}
			req := reqs[0]
			if len(req.Filter) != 0 {
				t.Errorf("Filter = %v, want none for an unfiltered listing", req.Filter)
			}
			if len(req.Order) != 2 || req.Order[0] != "5-imu" || req.Order[1] != "1-good" {
				t.Errorf("Order = %v, want the two seeded providers in prior order", req.Order)
			}
			if !req.DynamicOrder {
				t.Error("DynamicOrder is unset, so every score change would be a cache miss")
			}
		})
	}
}

// TestSourcesRejectsAMalformedProvider keeps a junk value from reaching the
// sidecar, where it would be a request in the viewer's name against a provider id
// that cannot exist. A 129-rune id is over the documented limit; a control
// character would end up in a log line and a label.
func TestSourcesRejectsAMalformedProvider(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")

	cases := map[string]string{
		"over the length limit": strings.Repeat("p", 129),
		"a control character":   "5-imu\x01",
		"a newline":             "5-imu\n5-imu",
	}
	for name, providerID := range cases {
		t.Run(name, func(t *testing.T) {
			rec := doGet(h.Sources,
				"/api/media/"+id+"/sources?type=movie&provider="+url.QueryEscape(providerID),
				withUser(&user), withPathValue("mediaID", id))
			statusIs(t, rec, http.StatusBadRequest)
			bodyContains(t, rec, "Geçersiz sağlayıcı")
		})
	}
	if got := len(fake.requests()); got != 0 {
		t.Errorf("%d provider fan-outs ran for a malformed provider id", got)
	}

	// The boundary itself is accepted: exactly 128 runes is inside the limit.
	rec := doGet(h.Sources,
		"/api/media/"+id+"/sources?type=movie&provider="+strings.Repeat("p", 128),
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusOK)
	if got := len(fake.requests()); got != 1 {
		t.Errorf("%d provider fan-outs for a 128-rune id, want 1", got)
	}
}

// sidecarRecorder is a /streams double that journals the decoded request bodies and
// answers with whichever providers were asked for. It is the real client's
// counterpart: what it sees is the wire body, which is where "providers, no order,
// no cap" is either true or not.
type sidecarRecorder struct {
	t  *testing.T
	mu sync.Mutex
	// bodies is every request body, in arrival order.
	bodies []map[string]any
	srv    *httptest.Server
}

// allStreams is the pool the sidecar knows for the seeded providers.
func allStreams() []map[string]string {
	return []map[string]string{
		{"provider": "5-imu", "url": "https://cdn.example.test/imu.m3u8", "quality": "1080p",
			"format": "hls", "lang": "tr"},
		{"provider": "1-good", "url": "https://cdn.example.test/good.mp4", "quality": "720p",
			"format": "mp4", "lang": "en"},
	}
}

func newSidecarRecorder(t *testing.T) *sidecarRecorder {
	t.Helper()
	rec := &sidecarRecorder{t: t}
	rec.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/streams" {
			rec.t.Errorf("the sidecar was asked for %q, want /streams", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			rec.t.Errorf("decode sidecar request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		rec.mu.Lock()
		rec.bodies = append(rec.bodies, body)
		rec.mu.Unlock()

		// A filtered request answers with the providers it named and nothing else,
		// which is both what a real sidecar does and how a leaked filtered answer
		// shows up as a shorter list on the next listing call.
		streams := allStreams()
		if wanted, ok := body["providers"].([]any); ok && len(wanted) > 0 {
			kept := make([]map[string]string, 0, len(wanted))
			for _, candidate := range streams {
				for _, want := range wanted {
					if name, _ := want.(string); name == candidate["provider"] {
						kept = append(kept, candidate)
					}
				}
			}
			streams = kept
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"streams": streams, "failed": []any{}}); err != nil {
			rec.t.Errorf("encode sidecar answer: %v", err)
		}
	}))
	t.Cleanup(rec.srv.Close)
	return rec
}

func (r *sidecarRecorder) body(t *testing.T, i int) map[string]any {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if i < 0 || i >= len(r.bodies) {
		t.Fatalf("sidecar received %d requests, wanted #%d", len(r.bodies), i)
	}
	return r.bodies[i]
}

func (r *sidecarRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.bodies)
}

// TestSourcesTargetedProviderDoesNotPolluteTheListingCache is the cache half, driven
// through the real provider client rather than the fake: the fake cannot tell a
// cached answer from a fresh one, so the hit count on a real client is the only
// place "the listing is still cached and still complete" can be observed.
//
// What it pins, in the order the requests happen:
//
//   - the listing fans out once and sends the pool's order;
//   - a targeted retry fans out again (it is not served from the listing's entry,
//     which would hand back the providers the caller excluded) and asks for one
//     provider with no order and no cap;
//   - reopening the listing costs no third fan-out (the listing is still cached)
//     and still returns the whole pool (the narrowed answer was not written where
//     the listing reads).
//
// It also does the middle step for a SECOND provider, because the interesting
// failure is not one stray write but a retry that leaves its answer behind for the
// next different retry.
func TestSourcesTargetedProviderDoesNotPolluteTheListingCache(t *testing.T) {
	h, _, _ := newTestHandlerWithSources(t)
	seedProviderOrder(t, h, "movie", "5-imu", "1-good")
	sidecar := newSidecarRecorder(t)
	h.Providers = provider.NewClient(&config.Config{MediaHosts: "cdn.example.test"},
		provider.WithBaseURL(sidecar.srv.URL))

	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")
	listing := "/api/media/" + id + "/sources?type=movie"
	targeted := listing + "&provider=5-imu"

	first := doGet(h.Sources, listing, withUser(&user), withPathValue("mediaID", id))
	statusIs(t, first, http.StatusOK)
	var pooled sourcesOut
	decode(t, first, &pooled)
	if pooled.Count != 2 {
		t.Fatalf("the listing returned %d sources, want the sidecar's 2", pooled.Count)
	}
	firstBody := sidecar.body(t, 0)
	if _, ok := firstBody["providers"]; ok {
		t.Errorf("the unfiltered listing sent providers = %v, want none", firstBody["providers"])
	}
	if _, ok := firstBody["cap"]; ok {
		t.Errorf("the unfiltered listing sent a cap (%v)", firstBody["cap"])
	}
	if order, ok := firstBody["order"].([]any); !ok || len(order) != 2 {
		t.Errorf("the unfiltered listing sent order = %v, want the two seeded providers", firstBody["order"])
	}

	// The targeted retry: one provider on the wire, no order, no cap, and a fresh
	// fan-out rather than the cached listing.
	second := doGet(h.Sources, targeted, withUser(&user), withPathValue("mediaID", id))
	statusIs(t, second, http.StatusOK)
	var single sourcesOut
	decode(t, second, &single)
	if single.Count != 1 || len(single.Sources) != 1 || single.Sources[0].Provider != "5-imu" {
		t.Fatalf("the targeted retry returned %+v, want only 5-imu", single.Sources)
	}
	if got := sidecar.count(); got != 2 {
		t.Fatalf("the targeted retry made %d sidecar requests, want 2 total: a filtered request must not be served from the listing cache", got)
	}
	targetedBody := sidecar.body(t, 1)
	providers, ok := targetedBody["providers"].([]any)
	if !ok || len(providers) != 1 || providers[0] != "5-imu" {
		t.Errorf("the targeted retry sent providers = %v, want [5-imu]", targetedBody["providers"])
	}
	if _, ok := targetedBody["order"]; ok {
		t.Errorf("the targeted retry sent order = %v, want none", targetedBody["order"])
	}
	if _, ok := targetedBody["cap"]; ok {
		t.Errorf("the targeted retry sent a cap (%v)", targetedBody["cap"])
	}

	// And the listing is intact: still cached (no third fan-out, nobody's quota
	// spent) and still the full pool (the narrowed answer was not stored).
	third := doGet(h.Sources, listing, withUser(&user), withPathValue("mediaID", id))
	statusIs(t, third, http.StatusOK)
	var again sourcesOut
	decode(t, third, &again)
	if got := sidecar.count(); got != 2 {
		t.Errorf("%d sidecar requests after reopening the listing, want 2: the targeted answer overwrote the general cache entry", got)
	}
	if again.Count != 2 {
		t.Errorf("the listing came back with %d sources after a targeted retry, want the sidecar's 2", again.Count)
	}
	seen := map[string]bool{}
	for _, source := range again.Sources {
		seen[source.Provider] = true
	}
	if !seen["5-imu"] || !seen["1-good"] {
		t.Errorf("the listing lost a provider after a targeted retry: %+v", again.Sources)
	}

	// A second, different retry must also fan out fresh — a filtered answer left
	// anywhere the next filtered request can read would make this a cache hit — and
	// must leave the listing untouched again.
	other := doGet(h.Sources, listing+"&provider=1-good", withUser(&user), withPathValue("mediaID", id))
	statusIs(t, other, http.StatusOK)
	var otherOut sourcesOut
	decode(t, other, &otherOut)
	if otherOut.Count != 1 || otherOut.Sources[0].Provider != "1-good" {
		t.Fatalf("the second targeted retry returned %+v, want only 1-good", otherOut.Sources)
	}
	if got := sidecar.count(); got != 3 {
		t.Fatalf("%d sidecar requests, want 3: the second retry was served from a cache", got)
	}
	reopened := doGet(h.Sources, listing, withUser(&user), withPathValue("mediaID", id))
	statusIs(t, reopened, http.StatusOK)
	var final sourcesOut
	decode(t, reopened, &final)
	if got := sidecar.count(); got != 3 {
		t.Errorf("%d sidecar requests after a second retry, want 3: the listing is no longer served from its own cache entry", got)
	}
	if final.Count != 2 {
		t.Errorf("the listing came back with %d sources after two targeted retries, want 2", final.Count)
	}
}

// TestSourcesTargetedProviderKeepsTheMediaTypeOnTheWire guards the translation that
// sits next to the new filter: the sidecar speaks movie/series/anime, and a
// targeted retry must not accidentally send the project's own "serie".
func TestSourcesTargetedProviderKeepsTheMediaTypeOnTheWire(t *testing.T) {
	h, _, _ := newTestHandlerWithSources(t)
	sidecar := newSidecarRecorder(t)
	h.Providers = provider.NewClient(&config.Config{MediaHosts: "cdn.example.test"},
		provider.WithBaseURL(sidecar.srv.URL))

	user := newUser(t, h.DB, "alice", false)
	id := mediaID(1396, "serie")

	rec := doGet(h.Sources, "/api/media/"+id+"/sources?type=serie&season=1&episode=2&provider=5-imu",
		withUser(&user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusOK)

	body := sidecar.body(t, 0)
	if body["type"] != "series" {
		t.Errorf("sidecar type = %v, want \"series\" (not the project's \"serie\")", body["type"])
	}
	if fmt.Sprint(body["id"]) != "1396" {
		t.Errorf("sidecar id = %v, want \"1396\" as a string", body["id"])
	}
	if fmt.Sprint(body["season"]) != "1" || fmt.Sprint(body["episode"]) != "2" {
		t.Errorf("sidecar season/episode = %v/%v, want 1/2", body["season"], body["episode"])
	}
}
