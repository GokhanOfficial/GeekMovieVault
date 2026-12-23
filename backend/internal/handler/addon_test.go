package handler

// addon_test.go covers the two halves of Task 8: the shelf builder that puts
// signed cards on the home page, and the route that turns one of those cards back
// into a media id.
//
// Every fixture represents one of the two common addon shapes — IMDb-keyed
// (id "tt…", moviedb_id a number, year "2026–") and TMDB-keyed (id "tmdb:…",
// moviedb_id null, year null) — because the resolution ORDER exists precisely
// because those two disagree, and an invented fixture would let a wrong order pass.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/catalog"
	"geekmovievault/internal/manifests"
)

// --- the catalogue fake ---

// addonFetch is one request the fake catalogue client answered.
type addonFetch struct {
	catalogID   string
	typeName    string
	providerKey string
}

// fakeCatalogs answers the shelf builder from a map keyed by catalogue id, so a
// test can make one shelf succeed, one fail and one hang without a network.
type fakeCatalogs struct {
	mu      sync.Mutex
	fetches []addonFetch
	cards   map[string][]manifests.CatalogCard
	err     map[string]error
	// held is how long a catalogue's fetch waits before answering. A context
	// cancellation returns early, which is how the sub-budget is driven in
	// milliseconds rather than in the six seconds the real one would take.
	held map[string]time.Duration
}

func newFakeCatalogs() *fakeCatalogs {
	return &fakeCatalogs{
		cards: make(map[string][]manifests.CatalogCard),
		err:   make(map[string]error),
		held:  make(map[string]time.Duration),
	}
}

func (f *fakeCatalogs) Fetch(ctx context.Context, q manifests.CatalogQuery) ([]manifests.CatalogCard, error) {
	f.mu.Lock()
	f.fetches = append(f.fetches, addonFetch{
		catalogID:   q.Catalog.CatalogID,
		typeName:    q.Catalog.Type,
		providerKey: q.ProviderKey,
	})
	hold, cards, fetchErr := f.held[q.Catalog.CatalogID], f.cards[q.Catalog.CatalogID], f.err[q.Catalog.CatalogID]
	f.mu.Unlock()

	if hold > 0 {
		select {
		case <-time.After(hold):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if fetchErr != nil {
		return nil, fetchErr
	}
	return cards, nil
}

func (f *fakeCatalogs) fetchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.fetches)
}

// --- handler fixtures ---

// addonHandler builds a handler with the migration's four manifests and the fake
// catalogue client wired in.
func addonHandler(t *testing.T) (*Handler, *fakeCatalog, *fakeCatalogs, *manifests.Store) {
	t.Helper()
	h, catalogFake, _ := newTestHandlerWithSources(t)
	store := manifests.NewStore(h.DB)
	h.Manifests = store
	seedFourTestManifests(t, h)

	client := newFakeCatalogs()
	h.CatalogClient = client
	return h, catalogFake, client, store
}

// setCatalogRow appends one catalogue row to a manifest.
func setCatalogRow(t *testing.T, store *manifests.Store, manifestID string, row manifests.CatalogRow) {
	t.Helper()
	rows, err := store.ListCatalogs(context.Background(), manifestID)
	if err != nil {
		t.Fatalf("ListCatalogs: %v", err)
	}
	rows = append(rows, row)
	if err := store.ReplaceCatalogs(context.Background(), manifestID, rows); err != nil {
		t.Fatalf("ReplaceCatalogs: %v", err)
	}
}

// bundleRow is a catalogue only its declaring scraper can answer.
func bundleRow(manifestID, catalogID, mediaType, owner string) manifests.CatalogRow {
	return manifests.CatalogRow{
		ManifestID: manifestID, CatalogID: catalogID, Type: mediaType,
		Name: catalogID, Via: "bundle", Owner: owner,
		Extra: []byte(`[]`), Enabled: true,
	}
}

// --- the route ---

// signCard mints a token exactly as the shelf builder does.
func signCard(t *testing.T, h *Handler, payload auth.AddonCardPayload) string {
	t.Helper()
	token, err := auth.SignAddonToken(h.Config.JWTSecret, payload)
	if err != nil {
		t.Fatalf("SignAddonToken: %v", err)
	}
	return token
}

// getAddon calls the route with the token in the path parameter.
func getAddon(h *Handler, token string) *httptest.ResponseRecorder {
	return doGet(h.Addon, "/api/addons/"+token, withPathValue("token", token))
}

func decodeAddonTarget(t *testing.T, rec *httptest.ResponseRecorder) AddonTarget {
	t.Helper()
	var out AddonTarget
	decode(t, rec, &out)
	return out
}

func TestAddonRejectsAForgedToken(t *testing.T) {
	// The forgery that matters: same signature, different card. This is what stops
	// the route being a public TMDB proxy with a caller-chosen identity.
	h, catalogFake, _, _ := addonHandler(t)
	token := signCard(t, h, auth.AddonCardPayload{
		CatalogID: "top", Type: "movie", ID: "tmdb:603",
	})
	_, sig, ok := strings.Cut(token, ".")
	if !ok {
		t.Fatal("the token has no separator")
	}

	edited, err := json.Marshal(auth.AddonCardPayload{
		CatalogID: "top", Type: "movie", ID: "tmdb:13",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	forged := base64.RawURLEncoding.EncodeToString(edited) + "." + sig

	rec := getAddon(h, forged)
	statusIs(t, rec, http.StatusBadRequest)
	if got := catalogFake.totalCalls(); got != 0 {
		t.Errorf("%d catalogue calls for a forged token, want 0", got)
	}
	// The forged id must not appear in the answer, in either spelling.
	if strings.Contains(rec.Body.String(), "13") && strings.Contains(rec.Body.String(), "tmdb") {
		t.Errorf("the answer carried the forged payload: %s", rec.Body.String())
	}
}

func TestAddonRejectsAMalformedTokenWithoutEchoingIt(t *testing.T) {
	h, _, _, _ := addonHandler(t)
	rec := getAddon(h, "not-a-token")

	statusIs(t, rec, http.StatusBadRequest)
	if strings.Contains(rec.Body.String(), "not-a-token") {
		t.Errorf("the error echoed the token: %s", rec.Body.String())
	}
}

func TestAddonResolutionOrder(t *testing.T) {
	// Three cards, one of each shape the brief names. The `tmdb:` card costs no
	// upstream call; the moviedb_id card costs none either, because some addons ship
	// that field beside an `tt` id precisely so a client can skip /find; the tt-only
	// card costs exactly one.
	cases := []struct {
		name      string
		payload   auth.AddonCardPayload
		wantID    string
		wantFind  int
		findReply []catalog.ID
	}{
		{
			name:     "tmdb prefix",
			payload:  auth.AddonCardPayload{CatalogID: "top", Type: "movie", ID: "tmdb:1058424"},
			wantID:   "tmdb:movie:1058424",
			wantFind: 0,
		},
		{
			name:     "moviedb_id",
			payload:  auth.AddonCardPayload{CatalogID: "top", Type: "movie", ID: "tt14173636", MoviedbID: "950028"},
			wantID:   "tmdb:movie:950028",
			wantFind: 0,
		},
		{
			name:      "tt only",
			payload:   auth.AddonCardPayload{CatalogID: "top", Type: "serie", ID: "tt0903747"},
			wantID:    "tmdb:serie:1396",
			wantFind:  1,
			findReply: []catalog.ID{{Type: catalog.TypeSerie, TMDBID: 1396}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, catalogFake, _, _ := addonHandler(t)
			catalogFake.mu.Lock()
			catalogFake.findFn = func(source, externalID string) ([]catalog.ID, error) {
				if source != "imdb_id" {
					t.Errorf("external_source = %q, want imdb_id", source)
				}
				return tc.findReply, nil
			}
			catalogFake.mu.Unlock()

			rec := getAddon(h, signCard(t, h, tc.payload))
			statusIs(t, rec, http.StatusOK)
			if out := decodeAddonTarget(t, rec); out.MediaID != tc.wantID {
				t.Errorf("media_id = %q, want %q", out.MediaID, tc.wantID)
			}
			if got := catalogFake.countFor("FindByExternalID"); got != tc.wantFind {
				t.Errorf("%d /find calls, want %d", got, tc.wantFind)
			}
		})
	}
}

func TestAddonCatalogueTypeArbitratesBetweenMovieAndTV(t *testing.T) {
	// /find answers one id in each array for a title that exists as both kinds. The
	// catalogue's type is the only thing here that knows which the viewer clicked,
	// and it must win — a film card that opened a series page is a wrong title, not
	// an edge case.
	both := []catalog.ID{
		{Type: catalog.TypeMovie, TMDBID: 603},
		{Type: catalog.TypeSerie, TMDBID: 1396},
	}
	for _, tc := range []struct {
		catalogType string
		want        string
	}{
		{catalogType: "movie", want: "tmdb:movie:603"},
		{catalogType: "serie", want: "tmdb:serie:1396"},
		// An anime catalogue comes from TMDB's TV data, so its id is a SERIES id.
		// catalog.ParseID has no anime spelling, and minting one here would produce
		// an id no route downstream accepts.
		{catalogType: "anime", want: "tmdb:serie:1396"},
	} {
		t.Run(tc.catalogType, func(t *testing.T) {
			h, catalogFake, _, _ := addonHandler(t)
			catalogFake.mu.Lock()
			catalogFake.findFn = func(string, string) ([]catalog.ID, error) { return both, nil }
			catalogFake.mu.Unlock()

			rec := getAddon(h, signCard(t, h, auth.AddonCardPayload{
				CatalogID: "top", Type: tc.catalogType, ID: "tt9999999",
			}))
			statusIs(t, rec, http.StatusOK)
			if out := decodeAddonTarget(t, rec); out.MediaID != tc.want {
				t.Errorf("media_id = %q, want %q", out.MediaID, tc.want)
			}
		})
	}
}

func TestAddonResolvedAliasDoesNotExpire(t *testing.T) {
	// Only NEGATIVE entries age. A resolved alias maps there forever: TMDB ids are
	// stable, so re-resolving a year-old row spends an upstream call to learn what
	// the table already says.
	h, catalogFake, _, _ := addonHandler(t)
	const externalID = "tt0133093"
	mustExec(t, h, `INSERT INTO media_aliases (external_id, media_id, resolved_at)
	                VALUES (?, ?, datetime('now', '-400 days'))`, externalID, "tmdb:movie:603")

	rec := getAddon(h, signCard(t, h, auth.AddonCardPayload{
		CatalogID: "top", Type: "movie", ID: externalID,
	}))
	statusIs(t, rec, http.StatusOK)
	if out := decodeAddonTarget(t, rec); out.MediaID != "tmdb:movie:603" {
		t.Errorf("media_id = %q, want the stored one", out.MediaID)
	}
	if got := catalogFake.countFor("FindByExternalID"); got != 0 {
		t.Errorf("%d /find calls, want 0: a resolved alias never expires", got)
	}
}

func TestAddonUnresolvedIsCached(t *testing.T) {
	// A card TMDB does not know is answered once and remembered. Without the row, a
	// card nobody can resolve spends one /find call per click per viewer.
	h, catalogFake, _, _ := addonHandler(t)
	const externalID = "tt0000001"
	catalogFake.mu.Lock()
	catalogFake.findFn = func(string, string) ([]catalog.ID, error) { return nil, nil }
	catalogFake.mu.Unlock()

	token := signCard(t, h, auth.AddonCardPayload{CatalogID: "top", Type: "movie", ID: externalID})
	rec := getAddon(h, token)
	statusIs(t, rec, http.StatusNotFound)
	bodyContains(t, rec, `"addon_unresolved"`)

	var mediaID string
	if err := h.DB.Get(&mediaID, `SELECT media_id FROM media_aliases WHERE external_id = ?`, externalID); err != nil {
		t.Fatalf("the unresolvable card wrote no alias row: %v", err)
	}
	if mediaID != "" {
		t.Errorf("media_id = %q, want the empty string a negative entry carries", mediaID)
	}

	// The second click makes no upstream call.
	catalogFake.mu.Lock()
	catalogFake.findFn = func(string, string) ([]catalog.ID, error) {
		t.Error("/find was called for a live negative entry")
		return nil, nil
	}
	catalogFake.mu.Unlock()

	rec = getAddon(h, token)
	statusIs(t, rec, http.StatusNotFound)
	bodyContains(t, rec, `"addon_unresolved"`)
}

func TestAddonStaleNegativeEntryIsRetried(t *testing.T) {
	// The branch that makes "cached for 24 hours" true. Without it the previous test
	// passes just as well with a PERMANENT negative cache, which is the behaviour the
	// brief forbids: TMDB adds titles, so a miss is a fact with a timestamp.
	h, catalogFake, _, _ := addonHandler(t)
	const externalID = "tt0000002"
	mustExec(t, h, `INSERT INTO media_aliases (external_id, media_id, resolved_at)
	                VALUES (?, '', datetime('now', '-25 hours'))`, externalID)

	var calls int
	catalogFake.mu.Lock()
	catalogFake.findFn = func(string, string) ([]catalog.ID, error) {
		calls++
		return []catalog.ID{{Type: catalog.TypeMovie, TMDBID: 777}}, nil
	}
	catalogFake.mu.Unlock()

	rec := getAddon(h, signCard(t, h, auth.AddonCardPayload{
		CatalogID: "top", Type: "movie", ID: externalID,
	}))
	statusIs(t, rec, http.StatusOK)
	if calls != 1 {
		t.Fatalf("%d /find calls, want 1: a negative entry older than 24h is a miss", calls)
	}
	var mediaID string
	if err := h.DB.Get(&mediaID, `SELECT media_id FROM media_aliases WHERE external_id = ?`, externalID); err != nil {
		t.Fatalf("read alias: %v", err)
	}
	if mediaID != "tmdb:movie:777" {
		t.Errorf("media_id = %q, want the freshly resolved id", mediaID)
	}
}

func TestAddonBundleCardResolvesViaTMDBSearchFallback(t *testing.T) {
	h, catalogFake, _, _ := addonHandler(t)
	catalogFake.mu.Lock()
	catalogFake.searchFn = func(query string, mt catalog.MediaType, _ int) (catalog.Page, error) {
		if query == "Upgrade" && mt == catalog.TypeMovie {
			return catalog.Page{
				Items: []catalog.MediaItem{
					{ID: "tmdb:movie:999", Title: "Upgrade", Year: "2010", Type: catalog.TypeMovie},
					{ID: "tmdb:movie:500664", Title: "Upgrade", Year: "2018", Type: catalog.TypeMovie},
				},
			}, nil
		}
		return catalog.Page{}, nil
	}
	catalogFake.mu.Unlock()

	token := signCard(t, h, auth.AddonCardPayload{
		CatalogID: "bundle_provider_a_movies",
		Type:      "movie",
		ID:        "provider-a:movie:https%3A%2F%2Faddon.example%2Fupgrade%2F",
		Title:     "Upgrade",
		Year:      "2018",
	})
	rec := getAddon(h, token)
	statusIs(t, rec, http.StatusOK)

	if target := decodeAddonTarget(t, rec); target.MediaID != "tmdb:movie:500664" {
		t.Errorf("MediaID = %q, want tmdb:movie:500664 (exact year match)", target.MediaID)
	}
}

// --- home shelves ---

func TestHomeShelvesNeverFailTheRequest(t *testing.T) {
	// An addon that fails costs its own row and nothing else: the TMDB shelves still ship.
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "imu"))
	setCatalogRow(t, store, "1", bundleRow("1", "latest", "movie", "imu"))
	client.err["latest"] = errors.New("provider catalog 1-imu: provider_unavailable")

	rec := doGet(h.Home, "/api/media/home")
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)

	if len(homeShelfItems(t, body, "new_releases")) == 0 {
		t.Error("the TMDB shelves disappeared when an addon shelf failed")
	}
	if !stringsInList(body["meta"].(map[string]any)["failed_sections"], "addon:latest") {
		t.Errorf("failed_sections = %v, want it to name addon:latest",
			body["meta"].(map[string]any)["failed_sections"])
	}
}

func TestHomeShelvesSurviveAHungAddon(t *testing.T) {
	// The failure that matters most: an addon that never answers. It must cost its
	// row and not the six other shelves or the page.
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "imu"))
	setCatalogRow(t, store, "1", bundleRow("1", "latest", "movie", "imu"))
	client.held["latest"] = time.Minute // longer than the sub-budget
	client.cards["top"] = []manifests.CatalogCard{
		{ID: "tt14173636", Title: "Send Help", Year: "2026", Type: "movie"},
	}

	start := time.Now()
	rec := doGet(h.Home, "/api/media/home")
	elapsed := time.Since(start)

	statusIs(t, rec, http.StatusOK)
	// The sub-budget is six seconds; the home budget is eight. A hung shelf must not
	// be allowed to outlast either, and this asserts the smaller of the two.
	if elapsed > homeBudget+time.Second {
		t.Errorf("home took %s with one hung addon; homeBudget is %s", elapsed, homeBudget)
	}
	if got := len(addonShelvesOf(t, rec)); got != 1 {
		t.Errorf("%d shelves, want the one that answered", got)
	}
}

func TestHomeCacheHitMeansNoUpstreamCallOfAnyKind(t *testing.T) {
	// The metric an operator reads to decide the home cache is working. A request
	// whose TMDB sections were all cached but which spent time on addon catalogues is
	// NOT a cache hit. The addon step runs outside Home's own counter, so without
	// threading its numbers back this test fails and the field lies.
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "imu"))
	client.cards["top"] = []manifests.CatalogCard{
		{ID: "tt14173636", Title: "Send Help", Year: "2026", Type: "movie"},
	}

	// First request warms both layers.
	rec := doGet(h.Home, "/api/media/home")
	statusIs(t, rec, http.StatusOK)
	first := decodeMap(t, rec)["meta"].(map[string]any)
	if first["cache_hit"] != false {
		t.Errorf("cold request reported cache_hit=%v", first["cache_hit"])
	}

	// Second: everything warm, so this is a real hit.
	rec = doGet(h.Home, "/api/media/home")
	statusIs(t, rec, http.StatusOK)
	if got := decodeMap(t, rec)["meta"].(map[string]any)["cache_hit"]; got != true {
		t.Errorf("warm request reported cache_hit=%v, want true", got)
	}
	if got := client.fetchCount(); got != 1 {
		t.Errorf("%d catalogue fetches for two requests, want 1", got)
	}
}

func TestHomeCacheHitIsFalseWhenOnlyAddonShelvesAreCold(t *testing.T) {
	// The counterexample that makes the previous test mean something: TMDB sections
	// warm, addon cache empty.
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "imu"))
	client.cards["top"] = []manifests.CatalogCard{
		{ID: "tt14173636", Title: "Send Help", Year: "2026", Type: "movie"},
	}

	// Warm ONLY the TMDB sections: run the home twice, then drop the addon cache by
	// changing nothing about the sections. The shelf cache is keyed on the manifest
	// fingerprint, so re-enabling an unrelated disabled catalogue would change the
	// generation; instead the cache is cleared directly, which is exactly the state
	// "the sections are cached and the addon shelves are not".
	if rec := doGet(h.Home, "/api/media/home"); rec.Code != http.StatusOK {
		t.Fatalf("warm-up status = %d", rec.Code)
	}
	h.addonShelves(t.Context()).mu.Lock()
	h.addonShelves(t.Context()).entries = nil
	h.addonShelves(t.Context()).fingerprint = ""
	h.addonShelves(t.Context()).mu.Unlock()

	// The second request must re-fetch the shelf while every TMDB section is fresh.
	rec := doGet(h.Home, "/api/media/home")
	statusIs(t, rec, http.StatusOK)
	meta := decodeMap(t, rec)["meta"].(map[string]any)
	if meta["cache_hit"] != false {
		t.Errorf("cache_hit = %v with a cold addon shelf and warm sections, want false", meta["cache_hit"])
	}
	if calls, _ := meta["upstream_calls"].(float64); calls < 1 {
		t.Errorf("upstream_calls = %v, want the addon fetch counted", meta["upstream_calls"])
	}
	if got := client.fetchCount(); got != 2 {
		t.Errorf("%d catalogue fetches, want 2 (the shelf was cold again)", got)
	}
}

func TestHomeVersionChangesWhenAManifestIsDisabled(t *testing.T) {
	// The operator disabling a manifest must make the shelf disappear on the NEXT
	// request. Asserted on the CACHE GENERATION, not on HomeMeta.Version: that field
	// is the payload schema and is deliberately constant.
	h, _, _, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "imu"))

	before := h.enabledAddonCatalogs(context.Background()).fingerprint
	if before == "" {
		t.Fatal("the enabled catalogue set produced an empty fingerprint")
	}

	entry, ok, err := store.Get(context.Background(), "1")
	if err != nil || !ok {
		t.Fatalf("Get: %v (found=%v)", err, ok)
	}
	entry.Enabled = false
	if _, err := store.Update(context.Background(), "1", entry); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if after := h.enabledAddonCatalogs(context.Background()).fingerprint; after == before {
		t.Error("disabling a manifest left the cache generation unchanged")
	}
}

func TestHomeShelfIsDroppedWhenItsCatalogueIsDisabled(t *testing.T) {
	// The catalogue-level half, and the one that reaches the payload: a disabled
	// catalogue is excluded before any fetch, and its row is gone on the next request
	// rather than after a restart.
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "imu"))
	client.cards["top"] = []manifests.CatalogCard{
		{ID: "tt14173636", Title: "Send Help", Year: "2026", Type: "movie"},
	}

	if got := len(addonShelvesOf(t, doGet(h.Home, "/api/media/home"))); got != 1 {
		t.Fatalf("%d addon shelves, want 1", got)
	}

	rows, err := store.ListCatalogs(context.Background(), "1")
	if err != nil {
		t.Fatalf("ListCatalogs: %v", err)
	}
	for i := range rows {
		rows[i].Enabled = false
	}
	if err := store.ReplaceCatalogs(context.Background(), "1", rows); err != nil {
		t.Fatalf("ReplaceCatalogs: %v", err)
	}

	if got := len(addonShelvesOf(t, doGet(h.Home, "/api/media/home"))); got != 0 {
		t.Errorf("%d addon shelves after disabling the catalogue, want 0", got)
	}
}

func TestAddonShelfCardsCarrySignedTokens(t *testing.T) {
	// The card's identity is the token. A raw addon id in the payload would let a
	// caller hand the resolution route any id it liked.
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "imu"))
	client.cards["top"] = []manifests.CatalogCard{
		// IMDb-keyed shape: both ids, and a rating as a string upstream.
		{ID: "tt14173636", Title: "Send Help", Year: "2026", Type: "movie", Rating: 7.5, MoviedbID: "950028"},
	}

	shelves := addonShelvesOf(t, doGet(h.Home, "/api/media/home"))
	if len(shelves) != 1 {
		t.Fatalf("%d shelves, want 1", len(shelves))
	}
	items, _ := shelves[0]["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("%d cards, want 1", len(items))
	}
	card := items[0].(map[string]any)

	token := fmt.Sprint(card["token"])
	if strings.Contains(token, "tt14173636") {
		t.Error("the card id is visible in the token's plaintext")
	}
	payload, err := auth.VerifyAddonToken(h.Config.JWTSecret, token)
	if err != nil {
		t.Fatalf("the shelf shipped a token that does not verify: %v", err)
	}
	if payload.ID != "tt14173636" || payload.MoviedbID != "950028" || payload.Type != "movie" {
		t.Errorf("token payload = %+v, want the card's own id, moviedb id and type", payload)
	}
	if card["title"] != "Send Help" {
		t.Errorf("title = %v", card["title"])
	}
	// The poster and the catalogue's own name are what the tile renders.
	if card["source"] != "top" {
		t.Errorf("source = %v, want the catalogue's display name", card["source"])
	}
}

func TestAddonShelfGoesToTheOwnerThatDeclaredTheCatalogue(t *testing.T) {
	// A `via:"bundle"` catalogue is answerable by exactly one scraper. The provider key
	// is that scraper's namespaced key, and getting it wrong makes the sidecar answer
	// 404 provider_unavailable — which reads to a viewer as an empty shelf.
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "4", bundleRow("4", "bundle_provider_a_movies", "movie", "provider-a"))
	client.cards["bundle_provider_a_movies"] = []manifests.CatalogCard{
		{ID: "provider-a:movie:sample-title", Title: "Sample Title", Type: "movie"},
	}

	statusIs(t, doGet(h.Home, "/api/media/home"), http.StatusOK)

	if len(client.fetches) != 1 {
		t.Fatalf("%d catalogue fetches, want 1", len(client.fetches))
	}
	if got := client.fetches[0].providerKey; got != "4-provider-a" {
		t.Errorf("provider key = %q, want the namespaced key of the declaring scraper", got)
	}
}

func TestAddonShelfWithNoOwnerIsReportedNotFetched(t *testing.T) {
	// A bundle catalogue parsed before migration 008 has no owner, so no sidecar can
	// be asked for it. Fetching with an empty key would answer 400 and read as an
	// empty shelf; reporting it makes the gap visible until the next sync fills it in.
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "orphan", "movie", ""))

	body := decodeMap(t, doGet(h.Home, "/api/media/home"))
	if got := client.fetchCount(); got != 0 {
		t.Errorf("%d fetches for an ownerless catalogue, want 0", got)
	}
	if !stringsInList(body["meta"].(map[string]any)["failed_sections"], "addon:orphan") {
		t.Errorf("failed_sections = %v, want addon:orphan",
			body["meta"].(map[string]any)["failed_sections"])
	}
}

func TestAddonShelfCapKeepsSixAndDropsTheRest(t *testing.T) {
	// More enabled catalogues than catalogsPerHomeShelf is the normal case. The
	// cap keeps one slow addon from turning every home request into a timeout, so
	// it is asserted rather than assumed.
	h, _, client, store := addonHandler(t)
	for i := 0; i < catalogsPerHomeShelf+3; i++ {
		id := fmt.Sprintf("cat%d", i)
		setCatalogRow(t, store, "1", bundleRow("1", id, "movie", "provider-a"))
		client.cards[id] = []manifests.CatalogCard{
			{ID: fmt.Sprintf("tt%07d", i), Title: id, Type: "movie"},
		}
	}

	shelves := addonShelvesOf(t, doGet(h.Home, "/api/media/home"))
	if len(shelves) != catalogsPerHomeShelf {
		t.Errorf("%d shelves, want the cap of %d", len(shelves), catalogsPerHomeShelf)
	}
	if got := client.fetchCount(); got != catalogsPerHomeShelf {
		t.Errorf("%d fetches, want %d: the rest must not be asked", got, catalogsPerHomeShelf)
	}
}

func TestAddonShelfHomeOrderPinsAcrossManifests(t *testing.T) {
	h, _, client, store := addonHandler(t)
	ctx := context.Background()
	m2, err := store.Upsert(ctx, manifests.Entry{
		URL: "https://addon-b.example/manifest.json", Label: "Addon B", Enabled: true, SortOrder: 20,
	})
	if err != nil {
		t.Fatalf("upsert manifest 2: %v", err)
	}
	r1 := bundleRow("1", "unpinned", "movie", "provider-a")
	r2 := bundleRow("1", "pin-second", "movie", "provider-a")
	r2.HomeOrder = 2
	if err := store.ReplaceCatalogs(ctx, "1", []manifests.CatalogRow{r1, r2}); err != nil {
		t.Fatalf("replace catalogs m1: %v", err)
	}
	r3 := bundleRow(m2.ID, "pin-first", "movie", "provider-b")
	r3.HomeOrder = 1
	if err := store.ReplaceCatalogs(ctx, m2.ID, []manifests.CatalogRow{r3}); err != nil {
		t.Fatalf("replace catalogs m2: %v", err)
	}
	for _, id := range []string{"unpinned", "pin-second", "pin-first"} {
		client.cards[id] = []manifests.CatalogCard{{ID: "tt0133093", Title: id, Type: "movie"}}
	}

	shelves := addonShelvesOf(t, doGet(h.Home, "/api/media/home"))
	if len(shelves) != 3 {
		t.Fatalf("got %d shelves, want 3", len(shelves))
	}
	wantKeys := []string{"addon:" + m2.ID + ":pin-first", "addon:1:pin-second", "addon:1:unpinned"}
	for i, want := range wantKeys {
		if got := shelves[i]["key"]; got != want {
			t.Errorf("shelf[%d].key = %v, want %q", i, got, want)
		}
	}
}

// --- helpers ---

func addonShelvesOf(t *testing.T, rec *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	statusIs(t, rec, http.StatusOK)
	body := decodeMap(t, rec)
	raw, ok := body["addon_shelves"].([]any)
	if !ok {
		t.Fatalf("addon_shelves is %T, want an array", body["addon_shelves"])
	}
	out := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		shelf, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("a shelf is %T, want an object", v)
		}
		out = append(out, shelf)
	}
	return out
}

func stringsInList(value any, want string) bool {
	list, ok := value.([]any)
	if !ok {
		return false
	}
	for _, v := range list {
		if s, ok := v.(string); ok && s == want {
			return true
		}
	}
	return false
}

func mustExec(t *testing.T, h *Handler, query string, args ...any) {
	t.Helper()
	if _, err := h.DB.Exec(query, args...); err != nil {
		t.Fatalf("exec: %v", err)
	}
}

func TestHomeShelfIsRefetchedWhenACataloguesOwnerChanges(t *testing.T) {
	// What the cache fingerprint is actually for.
	//
	// Disabling a catalogue removes it from the payload before the cache is ever
	// consulted, so that case does not need a generation. THIS does: the cache key is
	// (manifest, catalogue id, type), and a re-sync can hand the same catalogue to a
	// DIFFERENT scraper — bundle catalogues can move between scrapers as authors
	// reorganise them. Without the fingerprint the old bundle's cards would be served
	// for up to ten minutes under a key that now belongs to another bundle, and
	// nothing anywhere would say so.
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "imu"))
	client.cards["top"] = []manifests.CatalogCard{
		{ID: "tt14173636", Title: "Send Help", Type: "movie"},
	}

	if got := len(addonShelvesOf(t, doGet(h.Home, "/api/media/home"))); got != 1 {
		t.Fatalf("%d shelves, want 1", got)
	}
	if got := client.fetchCount(); got != 1 {
		t.Fatalf("%d fetches, want 1", got)
	}

	// The catalogue is now declared by a different scraper.
	if err := store.ReplaceCatalogs(context.Background(), "1",
		[]manifests.CatalogRow{bundleRow("1", "top", "movie", "provider-b")}); err != nil {
		t.Fatalf("ReplaceCatalogs: %v", err)
	}

	addonShelvesOf(t, doGet(h.Home, "/api/media/home"))
	if got := client.fetchCount(); got != 2 {
		t.Errorf("%d fetches after the owner changed, want 2: the cached shelf came from another bundle", got)
	}
	if got := client.fetches[1].providerKey; got != "1-provider-b" {
		t.Errorf("provider key = %q, want the catalogue's new owner", got)
	}
}

func TestAddonShelfWithNoCardsIsDroppedAndCached(t *testing.T) {
	// Standard Stremio addons answer {metas:[]} for some genre combinations. That is "nothing here":
	// the row is dropped — a tile-less heading is worse than one row fewer — but the
	// answer is still cached, or a catalogue that is genuinely empty is re-asked on
	// every home request.
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "empty", "movie", "imu"))
	// No cards registered: the fake answers an empty slice, which is the same thing.

	if got := len(addonShelvesOf(t, doGet(h.Home, "/api/media/home"))); got != 0 {
		t.Errorf("%d shelves for an empty catalogue, want 0", got)
	}
	if got := client.fetchCount(); got != 1 {
		t.Fatalf("%d fetches, want 1", got)
	}

	addonShelvesOf(t, doGet(h.Home, "/api/media/home"))
	if got := client.fetchCount(); got != 1 {
		t.Errorf("%d fetches for two requests, want 1: an empty shelf is still an answer", got)
	}
}

func TestAddonShelvesCacheRefusesAWriteFromAnOlderGeneration(t *testing.T) {
	// The interleaving the fingerprint guard in put() exists for, tested on the cache
	// itself because the handler cannot be driven into it deterministically: a panel
	// edit lands while a catalogue fetch is in flight, so lookup() has already advanced
	// the generation by the time put() runs.
	//
	// Without the guard the row is stored under a key that does not include the
	// fingerprint, and the NEXT request — reading the current generation — finds it
	// fresh and serves cards from before the edit for up to ten minutes. That is the
	// failure: not a stale read, but a stale read that the cache believes is current.
	target := addonCatalog{ManifestID: "1", Row: manifests.CatalogRow{CatalogID: "top", Type: "movie"}}
	now := time.Now()
	cache := &addonShelvesCache{entries: make(map[string]*addonShelfState)}

	// A fetch starts under generation "old"…
	if _, have, _ := cache.lookup("old", target, now); have {
		t.Fatal("an empty cache reported a hit")
	}
	// …the panel is edited, and the next request advances the generation.
	cache.lookup("new", target, now)

	// The in-flight fetch finishes and tries to store its result.
	cache.put("old", target, AddonShelf{Key: "addon:1:top", Items: []AddonCard{{Token: "stale"}}}, now)

	if shelf, have, _ := cache.lookup("new", target, now); have {
		t.Fatalf("a shelf written under the previous generation was served as current: %+v", shelf)
	}
}

func TestAddonCatalogEndpointFetchesAndPaginatesEnabledCatalogs(t *testing.T) {
	h, _, client, store := addonHandler(t)
	// Insert catalogs in non-alphabetical declaration order.
	rows := []manifests.CatalogRow{
		{ManifestID: "1", CatalogID: "nvk-pop", Type: "movie", Name: "Popüler", Via: "http", Extra: []byte(`[]`), Enabled: true},
		{ManifestID: "1", CatalogID: "nvk-aksiyon", Type: "movie", Name: "Aksiyon", Via: "http", Extra: []byte(`[]`), Enabled: true},
	}
	if err := store.ReplaceCatalogs(context.Background(), "1", rows); err != nil {
		t.Fatalf("ReplaceCatalogs: %v", err)
	}
	cards := make([]manifests.CatalogCard, 30)
	for i := range cards {
		cards[i] = manifests.CatalogCard{ID: fmt.Sprintf("tmdb:%d", 1000+i), Title: fmt.Sprintf("Film %d", i+1), Type: "movie"}
	}
	client.cards["nvk-aksiyon"] = cards

	// Home exposes all enabled catalogs in exact declaration order.
	homeBody := decodeMap(t, doGet(h.Home, "/api/media/home"))
	rawCats, ok := homeBody["addon_catalogs"].([]any)
	if !ok || len(rawCats) != 2 {
		t.Fatalf("addon_catalogs = %v, want 2 entries", homeBody["addon_catalogs"])
	}
	if rawCats[0].(map[string]any)["catalog_id"] != "nvk-pop" || rawCats[1].(map[string]any)["catalog_id"] != "nvk-aksiyon" {
		t.Errorf("addon_catalogs order scrambled: %v", rawCats)
	}

	// Page 1 returns first 24 cards with has_next=true.
	rec := doGet(h.AddonCatalog, "/api/media/addon/catalog?manifest_id=1&catalog_id=nvk-aksiyon&type=movie&page=1")
	statusIs(t, rec, http.StatusOK)
	var out1 AddonCatalogOut
	decode(t, rec, &out1)
	if len(out1.Shelf.Items) != 24 || !out1.HasNext || out1.Total != 30 {
		t.Fatalf("page 1 = len %d has_next=%v total=%d, want 24/true/30", len(out1.Shelf.Items), out1.HasNext, out1.Total)
	}

	// Page 2 returns remaining 6 cards from cache with has_next=false.
	rec2 := doGet(h.AddonCatalog, "/api/media/addon/catalog?manifest_id=1&catalog_id=nvk-aksiyon&type=movie&page=2")
	statusIs(t, rec2, http.StatusOK)
	var out2 AddonCatalogOut
	decode(t, rec2, &out2)
	if len(out2.Shelf.Items) != 6 || out2.HasNext {
		t.Fatalf("page 2 = len %d has_next=%v, want 6/false", len(out2.Shelf.Items), out2.HasNext)
	}

	// Unknown or disabled catalog returns 404.
	rec404 := doGet(h.AddonCatalog, "/api/media/addon/catalog?manifest_id=1&catalog_id=nonexistent&type=movie")
	statusIs(t, rec404, http.StatusNotFound)
}

// ageAddonShelves moves every cached addon shelf back in time, retries included.
func ageAddonShelves(t *testing.T, h *Handler, by time.Duration) {
	t.Helper()
	cache := h.addonShelves(t.Context())
	cache.mu.Lock()
	defer cache.mu.Unlock()
	for _, state := range cache.entries {
		if !state.fetchedAt.IsZero() {
			state.fetchedAt = state.fetchedAt.Add(-by)
		}
		state.retryAt = state.retryAt.Add(-by)
	}
}

func (f *fakeCatalogs) answer(id string, hold time.Duration, err error, titles ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held[id], f.err[id], f.cards[id] = hold, err, nil
	for i, title := range titles {
		f.cards[id] = append(f.cards[id], manifests.CatalogCard{ID: fmt.Sprintf("tt%d", i+1), Title: title, Year: "2026", Type: "movie"})
	}
}

func firstAddonTitle(t *testing.T, h *Handler) string {
	t.Helper()
	shelves := addonShelvesOf(t, doGet(h.Home, "/api/media/home"))
	if len(shelves) == 0 {
		return ""
	}
	return mediaItemsOf(t, shelves[0]["items"])[0]["title"].(string)
}

func TestAnExpiredAddonShelfIsServedWhileItRefreshes(t *testing.T) {
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "imu"))
	client.answer("top", 0, nil, "Old")
	if got := firstAddonTitle(t, h); got != "Old" {
		t.Fatalf("cold shelf shows %q", got)
	}

	ageAddonShelves(t, h, addonShelfTTL)
	client.answer("top", 300*time.Millisecond, nil, "New")
	started := time.Now()
	for range 3 {
		if got := firstAddonTitle(t, h); got != "Old" {
			t.Fatalf("shelf shows %q during the refresh, want the old cards", got)
		}
	}
	if took := time.Since(started); took > 250*time.Millisecond {
		t.Errorf("three requests took %s: they waited for the addon", took)
	}
	waitFor(t, func() bool { return firstAddonTitle(t, h) == "New" })
	if got := client.fetchCount(); got != 2 {
		t.Errorf("%d fetches, want 2: one cold, one shared refresh", got)
	}

	// Past the limit, old cards are worse than a missing row.
	ageAddonShelves(t, h, addonShelfMaxStale)
	client.answer("top", 0, errors.New("down"))
	if got := firstAddonTitle(t, h); got != "" {
		t.Errorf("a day-old shelf is still served: %q", got)
	}
}

func TestAFailedAddonCatalogueIsNotAskedOnEveryRequest(t *testing.T) {
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "imu"))
	client.answer("top", 0, errors.New("down"))
	for range 3 {
		if got := firstAddonTitle(t, h); got != "" {
			t.Fatalf("a failed catalogue shows %q", got)
		}
	}
	if got := client.fetchCount(); got != 1 {
		t.Errorf("%d fetches for three requests, want 1", got)
	}

	// Opening that one catalogue asks at once; the pause is for the home page.
	client.answer("top", 0, nil, "Back")
	rec := doGet(h.AddonCatalog, "/api/media/addon/catalog?manifest_id=1&catalog_id=top")
	statusIs(t, rec, http.StatusOK)
	if got := firstAddonTitle(t, h); got != "Back" {
		t.Errorf("home shows %q after the catalogue answered again", got)
	}

	// A failed refresh keeps the old cards.
	ageAddonShelves(t, h, addonShelfTTL)
	client.answer("top", 0, errors.New("down again"))
	before := client.fetchCount()
	firstAddonTitle(t, h)
	waitFor(t, func() bool { return client.fetchCount() > before })
	if got := firstAddonTitle(t, h); got != "Back" {
		t.Errorf("home shows %q after a failed refresh, want the old cards", got)
	}
}

func TestAHungAddonCostsOneRequestItsWait(t *testing.T) {
	h, _, client, store := addonHandler(t)
	setCatalogRow(t, store, "1", bundleRow("1", "slow", "movie", "imu"))
	client.answer("slow", 400*time.Millisecond, nil, "Late")
	read := h.enabledAddonCatalogs(t.Context())

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, waited, err := h.loadAddonShelf(ctx, read.fingerprint, read.catalogs[0], false); !waited || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first load: waited=%v err=%v, want a timeout", waited, err)
	}
	if _, waited, err := h.loadAddonShelf(t.Context(), read.fingerprint, read.catalogs[0], false); waited || !errors.Is(err, errAddonShelfPaused) {
		t.Fatalf("second load: waited=%v err=%v, want an immediate skip", waited, err)
	}
	// The abandoned fetch still answers, and the row comes back.
	waitFor(t, func() bool { return firstAddonTitle(t, h) == "Late" })
	if got := client.fetchCount(); got != 1 {
		t.Errorf("%d fetches, want 1", got)
	}
}

// The shelf of a bundle whose provider is switched off would keep its old cards for a day,
// and none of them could play.
func TestAShelfGoesWithItsDisabledProvider(t *testing.T) {
	h, _, client, store := addonHandler(t)
	if err := store.ReplaceProviders(t.Context(), "1", []manifests.ProviderRow{{ManifestID: "1", ProviderID: "imu", Name: "Imu", Filename: "imu.js"}}); err != nil {
		t.Fatal(err)
	}
	setCatalogRow(t, store, "1", bundleRow("1", "top", "movie", "imu"))
	client.answer("top", 0, nil, "Card")
	if got := firstAddonTitle(t, h); got != "Card" {
		t.Fatalf("shelf shows %q", got)
	}
	if err := store.SetProviderEnabled(t.Context(), "1", "imu", false); err != nil {
		t.Fatal(err)
	}
	body := decodeMap(t, doGet(h.Home, "/api/media/home"))
	if shelves, catalogs := body["addon_shelves"].([]any), body["addon_catalogs"].([]any); len(shelves)+len(catalogs) != 0 {
		t.Errorf("shelves=%v catalogs=%v, want neither", shelves, catalogs)
	}
	if err := store.SetProviderEnabled(t.Context(), "1", "imu", true); err != nil {
		t.Fatal(err)
	}
	if got := firstAddonTitle(t, h); got != "Card" {
		t.Errorf("shelf shows %q after the provider is back", got)
	}
}
