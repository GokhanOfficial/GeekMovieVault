package manifests

// catalogs_test.go covers the standard-Stremio catalogue client. Fixtures cover
// both common shapes (IMDb-keyed and TMDB-keyed addons), which disagree about
// `year`, `moviedb_id` and `id` — the reason normalisation exists.

import (
	"context"
	"encoding/json"
	"errors"
	"geekmovievault/internal/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func movieCatalog(extraJSON, catalogID string) CatalogRow {
	return CatalogRow{
		ManifestID: "1",
		CatalogID:  catalogID,
		Type:       "movie",
		Name:       "Popular",
		Via:        "http",
		Extra:      []byte(extraJSON),
		Enabled:    true,
	}
}

// --- URL construction ---

func TestCatalogURLUsesPathExtras(t *testing.T) {
	// Measured: `?skip=20` answers page 1's bytes, `skip=20.json` in the path answers
	// page 2. A client that puts the extras in the query serves page 1 forever and
	// nothing reports it.
	q := CatalogQuery{
		Catalog: movieCatalog(`[{"name":"genre"},{"name":"skip"}]`, "top"),
		BaseURL: "https://catalog.example",
		Genre:   "Action",
		Skip:    20,
	}

	got, err := CatalogURL(q)
	if err != nil {
		t.Fatalf("CatalogURL: %v", err)
	}
	want := "https://catalog.example/catalog/movie/top/genre=Action&skip=20.json"
	if got != want {
		t.Errorf("url = %q, want %q", got, want)
	}
	// The negative half, spelled out: a query string here is the bug.
	if strings.Contains(got, "?") {
		t.Errorf("url = %q puts the extras in the query string", got)
	}
}

func TestCatalogURLOmitsUndeclaredExtras(t *testing.T) {
	// A catalogue that declared nothing gets no segment at all — not an empty one, and
	// certainly not a `search=` it never offered.
	q := CatalogQuery{
		Catalog: movieCatalog(`[]`, "top"),
		BaseURL: "https://example.test",
		Search:  "matrix",
		Genre:   "Action",
		Skip:    40,
	}

	got, err := CatalogURL(q)
	if err != nil {
		t.Fatalf("CatalogURL: %v", err)
	}
	if want := "https://example.test/catalog/movie/top.json"; got != want {
		t.Errorf("url = %q, want %q", got, want)
	}
}

func TestCatalogURLEmitsOnlyWhatWasDeclared(t *testing.T) {
	// Declared search but not genre: the genre must be dropped while the search is
	// sent. Sending an undeclared parameter is a 400 on some servers and silently
	// ignored on others, and neither tells the caller which happened.
	q := CatalogQuery{
		Catalog: movieCatalog(`[{"name":"search"}]`, "searchall"),
		BaseURL: "https://example.test",
		Search:  "matrix",
		Genre:   "Action",
	}

	got, err := CatalogURL(q)
	if err != nil {
		t.Fatalf("CatalogURL: %v", err)
	}
	want := "https://example.test/catalog/movie/searchall/search=matrix.json"
	if got != want {
		t.Errorf("url = %q, want %q", got, want)
	}
}

func TestCatalogURLUsesTheManifestsOwnTypeSpelling(t *testing.T) {
	// The project says "serie"; Stremio says "series". Sending ours is a 404 on a path
	// segment, which reads as "this catalogue has nothing".
	row := movieCatalog(`[]`, "top")
	row.Type = "serie"

	got, err := CatalogURL(CatalogQuery{Catalog: row, BaseURL: "https://example.test"})
	if err != nil {
		t.Fatalf("CatalogURL: %v", err)
	}
	if !strings.Contains(got, "/catalog/series/top.json") {
		t.Errorf("url = %q does not use Stremio's series spelling", got)
	}
}

func TestCatalogURLRefusesAnimeRatherThanShelvingItAsSeries(t *testing.T) {
	// Anime has no Stremio spelling. Sending `series` would shelf anime titles in the
	// series tab under a catalogue that has nothing to do with them; a reported gap is
	// better than a wrong-kind shelf.
	row := movieCatalog(`[]`, "top")
	row.Type = "anime"

	_, err := CatalogURL(CatalogQuery{Catalog: row, BaseURL: "https://example.test"})
	if err == nil {
		t.Fatal("an anime catalogue produced a URL")
	}
	if !IsAnimeCatalog(err) {
		t.Errorf("err = %v, want the anime refusal the home builder reports as a gap", err)
	}
}

// --- fetching ---

func catalogAddonServer(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"metas":[
			{"id":"tt14173636","type":"movie","name":"Send Help","year":"2026",
			 "releaseInfo":"2026","imdbRating":"7.5","moviedb_id":950028,
			 "poster":"https://images.example/poster/small/tt14173636/img"},
			{"id":"tt0133093","type":"movie","name":"The Matrix","year":"1999",
			 "releaseInfo":"1999","imdbRating":"8.7","moviedb_id":"603",
			 "poster":"https://images.example/poster/small/tt0133093/img"}
		]}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestCatalogClientFollowsRedirect(t *testing.T) {
	// Standard catalog addons may answer 307 to a dedicated catalog host. A client
	// that stopped following redirects would get an empty body and the shelves would
	// silently disappear.
	final, _ := catalogAddonServer(t)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, final.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirector.Close)

	client := NewCatalogClient(nil, &config.Config{ManifestHosts: "127.0.0.1"})
	cards, err := client.Fetch(context.Background(), CatalogQuery{
		Catalog: movieCatalog(`[]`, "top"),
		BaseURL: redirector.URL,
		Limit:   20,
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(cards) != 2 {
		t.Fatalf("%d cards after a redirect, want 2: a redirect was not followed", len(cards))
	}
	if cards[0].ID != "tt14173636" {
		t.Errorf("first card id = %q, want tt14173636", cards[0].ID)
	}
}

func TestCatalogClientTreatsAnEmptyMetasListAsAnEmptyShelf(t *testing.T) {
	// Standard catalog addons answer {metas:[]} for genre combinations they have
	// nothing for. That is "nothing here", not a failure, and reporting it as one
	// would put a row of the home page into failed_sections for no reason.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"metas":[]}`))
	}))
	t.Cleanup(srv.Close)

	cards, err := NewCatalogClient(nil, &config.Config{ManifestHosts: "127.0.0.1"}).Fetch(context.Background(), CatalogQuery{
		Catalog: movieCatalog(`[]`, "top"),
		BaseURL: srv.URL,
	})
	if err != nil {
		t.Fatalf("an empty catalogue was reported as an error: %v", err)
	}
	if len(cards) != 0 {
		t.Errorf("%d cards, want 0", len(cards))
	}
}

func TestCatalogClientRefusesANonJSONAnswer(t *testing.T) {
	// A captive portal or a proxy page answers 200 text/html. Decoding it into zero
	// cards would look like an empty shelf, which is a claim about the catalogue rather
	// than about the connection.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body>captive portal</body></html>`))
	}))
	t.Cleanup(srv.Close)

	_, err := NewCatalogClient(nil, &config.Config{ManifestHosts: "127.0.0.1"}).Fetch(context.Background(), CatalogQuery{
		Catalog: movieCatalog(`[]`, "top"),
		BaseURL: srv.URL,
	})
	if err == nil {
		t.Fatal("an HTML body was accepted as a catalogue")
	}
}

func TestCatalogClientNeverLogsTheSearchTerm(t *testing.T) {
	// The extras can carry what a viewer typed. The error identifies the request by its
	// host and path, which is enough to debug and carries none of it.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	_, err := NewCatalogClient(nil, &config.Config{ManifestHosts: "127.0.0.1"}).Fetch(context.Background(), CatalogQuery{
		Catalog: movieCatalog(`[{"name":"search"}]`, "top"),
		BaseURL: srv.URL,
		Search:  "gizli arama terimi",
	})
	if err == nil {
		t.Fatal("a 500 was accepted")
	}
	if strings.Contains(err.Error(), "gizli") {
		t.Errorf("the error carries the search term: %v", err)
	}
	if strings.Contains(err.Error(), "%20") || strings.Contains(err.Error(), "search=") {
		t.Errorf("the error carries the extras: %v", err)
	}
}

// --- normalisation ---

func TestCardYearFromReleaseInfo(t *testing.T) {
	// Common shapes: an IMDb-keyed series range, a null year beside a usable
	// releaseInfo, and a card with neither.
	cases := []struct {
		name string
		card string
		want string
	}{
		{
			name: "series range",
			card: `{"id":"tt1","name":"Show","year":"2026–","releaseInfo":"2026-"}`,
			want: "2026",
		},
		{
			name: "null year with releaseInfo",
			card: `{"id":"tmdb:1058424","name":"Film","year":null,"releaseInfo":"2026"}`,
			want: "2026",
		},
		{
			name: "neither",
			card: `{"id":"tt2","name":"Unknown","year":null,"releaseInfo":""}`,
			want: "",
		},
		{
			name: "year only, as a number",
			card: `{"id":"tt3","name":"Numbered","year":1999}`,
			want: "1999",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var card wireCard
			if err := json.Unmarshal([]byte(tc.card), &card); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got, ok := card.toCard("movie")
			if !ok {
				t.Fatal("the card was dropped")
			}
			if got.Year != tc.want {
				t.Errorf("year = %q, want %q", got.Year, tc.want)
			}
		})
	}
}

func TestCardMoviedbIDKeepsAbsentAbsent(t *testing.T) {
	// Some addons ship `moviedb_id:950028`; others ship `null`. An absent id must be "",
	// not "0" — a real TMDB id that would resolve every such card to the same title.
	for _, raw := range []string{`null`, `0`, `""`, `"0"`} {
		var card wireCard
		if err := json.Unmarshal([]byte(`{"id":"tt0133093","moviedb_id":`+raw+`}`), &card); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		mapped, ok := card.toCard("movie")
		if !ok {
			t.Fatalf("%s: card dropped", raw)
		}
		if mapped.MoviedbID != "" {
			t.Errorf("moviedb_id %s became %q, want empty", raw, mapped.MoviedbID)
		}
	}

	var card wireCard
	if err := json.Unmarshal([]byte(`{"id":"tt0133093","moviedb_id":950028}`), &card); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	mapped, _ := card.toCard("movie")
	if mapped.MoviedbID != "950028" {
		t.Errorf("a numeric moviedb_id became %q, want \"950028\"", mapped.MoviedbID)
	}
}

func TestCardRatingLeavesAnUnmeasuredScoreAtZero(t *testing.T) {
	// Each `value` is what an addon puts on the wire for `imdbRating`, which
	// is a JSON STRING ("7.5", "6.8"). The absent case omits
	// the key entirely, which is the third shape: some addons drop a field they do not
	// have rather than sending null.
	cases := map[string]string{
		"absent":       `{"id":"tt0133093"}`,
		"null":         `{"id":"tt0133093","imdbRating":null}`,
		"empty string": `{"id":"tt0133093","imdbRating":""}`,
		"not a number": `{"id":"tt0133093","imdbRating":"abc"}`,
		"negative":     `{"id":"tt0133093","imdbRating":"-1"}`,
		"out of range": `{"id":"tt0133093","imdbRating":"11"}`,
	}
	for name, body := range cases {
		var card wireCard
		if err := json.Unmarshal([]byte(body), &card); err != nil {
			t.Fatalf("%s: unmarshal: %v", name, err)
		}
		mapped, _ := card.toCard("movie")
		if mapped.Rating != 0 {
			t.Errorf("%s: rating = %v, want 0", name, mapped.Rating)
		}
	}

	var card wireCard
	if err := json.Unmarshal([]byte(`{"id":"tt0133093","imdbRating":"7.5"}`), &card); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	mapped, _ := card.toCard("movie")
	if mapped.Rating != 7.5 {
		t.Errorf("imdbRating \"7.5\" became %v", mapped.Rating)
	}
}

func TestCardWithNoIDIsDropped(t *testing.T) {
	// A tile that goes nowhere is worse than one row fewer: the token needs an id, and
	// a card without one cannot be resolved by any of the three steps.
	var card wireCard
	if err := json.Unmarshal([]byte(`{"name":"Nameless"}`), &card); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := card.toCard("movie"); ok {
		t.Fatal("a card with no id survived")
	}
}

func TestSortCardsPutsUnmeasuredLastAndKeepsCatalogueOrderOnTies(t *testing.T) {
	cards := []CatalogCard{
		{ID: "a", Rating: 0},
		{ID: "b", Rating: 8.0},
		{ID: "c", Rating: 9.1},
		{ID: "d", Rating: 8.0},
		{ID: "e", Rating: 0},
	}
	SortCards(cards)

	got := make([]string, len(cards))
	for i, c := range cards {
		got[i] = c.ID
	}
	// 9.1 first; the two 8.0s keep their arrival order (b before d); the unmeasured
	// pair comes last, also in arrival order.
	want := []string{"c", "b", "d", "a", "e"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("order = %v, want %v", got, want)
	}
}

// --- bundle catalogues go to the sidecar ---

type fakeBundleCatalogs struct {
	calls []struct {
		provider, mediaType, search string
		page                        int
	}
	metas json.RawMessage
	err   error
}

func (f *fakeBundleCatalogs) Catalog(ctx context.Context, providerKey, mediaType, search string, page int) (json.RawMessage, error) {
	f.calls = append(f.calls, struct {
		provider, mediaType, search string
		page                        int
	}{providerKey, mediaType, search, page})
	return f.metas, f.err
}

func TestBundleCatalogGoesToTheSidecarWithANamespacedKey(t *testing.T) {
	// Bundle catalogues are declared in `scrapers[].catalogs[]`: only the bundle can
	// answer them. The provider key is the namespaced one the registry holds, and the
	// page is derived from the skip because bundles paginate by page.
	//
	// A bundle's metas go through the SAME mapper as an HTTP addon's, and the type
	// comes from the catalogue rather than the card (this one ships none).
	fake := &fakeBundleCatalogs{metas: json.RawMessage(`[
		{"id":"provider-a:movie:sample-title","name":"Sample Title","releaseInfo":"2024","imdbRating":"6.1"}
	]`)}
	row := movieCatalog(`[]`, "latest")
	row.Via = "bundle"

	cards, err := NewCatalogClient(fake, nil).Fetch(context.Background(), CatalogQuery{
		Catalog:     row,
		ProviderKey: "4-provider-a",
		Skip:        40,
		Limit:       20,
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(cards) != 1 {
		t.Fatalf("%d cards, want 1", len(cards))
	}
	if cards[0].ID != "provider-a:movie:sample-title" {
		t.Errorf("card id = %q", cards[0].ID)
	}
	if cards[0].Type != "movie" {
		t.Errorf("card type = %q, want the catalogue's own movie", cards[0].Type)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("%d sidecar calls, want 1", len(fake.calls))
	}
	call := fake.calls[0]
	if call.provider != "4-provider-a" {
		t.Errorf("provider = %q, want the namespaced key 4-provider-a", call.provider)
	}
	if call.mediaType != "movie" {
		t.Errorf("mediaType = %q, want movie", call.mediaType)
	}
	if call.page != 3 {
		t.Errorf("page = %d, want 3 (skip 40, limit 20)", call.page)
	}
}

func TestBundleCatalogAsksTheSidecarForStremioSpelling(t *testing.T) {
	// The sidecar validates `type` against movie/series/anime and answers 400 for
	// "serie". The card's own Type is still this project's spelling, so the two
	// spellings coexist on one path and a test pins both.
	row := movieCatalog(`[]`, "latest")
	row.Via = "bundle"
	row.Type = "serie"
	fake := &fakeBundleCatalogs{metas: json.RawMessage(`[]`)}

	cards, err := NewCatalogClient(fake, nil).Fetch(context.Background(), CatalogQuery{
		Catalog: row, ProviderKey: "4-provider-a", Limit: 20,
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("%d sidecar calls, want 1", len(fake.calls))
	}
	if fake.calls[0].mediaType != "series" {
		t.Errorf("sidecar type = %q, want Stremio's series spelling", fake.calls[0].mediaType)
	}
	if len(cards) != 0 {
		t.Errorf("%d cards, want 0", len(cards))
	}
}

func TestBundleCatalogNeedsASidecar(t *testing.T) {
	// Nil disables bundle catalogues rather than panicking. The shelf reports the gap;
	// the home request is unaffected.
	row := movieCatalog(`[]`, "latest")
	row.Via = "bundle"
	if _, err := NewCatalogClient(nil, &config.Config{ManifestHosts: "127.0.0.1"}).Fetch(context.Background(), CatalogQuery{Catalog: row}); err == nil {
		t.Fatal("a bundle catalogue was fetched with no sidecar")
	}
}

func TestUnknownCatalogSourceIsRefused(t *testing.T) {
	row := movieCatalog(`[]`, "latest")
	row.Via = "telepathy"
	_, err := NewCatalogClient(nil, &config.Config{ManifestHosts: "127.0.0.1"}).Fetch(context.Background(), CatalogQuery{Catalog: row})
	if err == nil {
		t.Fatal("an unknown catalogue source was accepted")
	}
	var typeErr CatalogTypeError
	if errors.As(err, &typeErr) {
		t.Error("an unknown source was reported as a type problem")
	}
}

func TestCardRespectsPerCardTypeInMixedCatalogAndDropsPromoCards(t *testing.T) {
	// Mixed catalogues may ship series items inside type:"movie" lists plus
	// single-segment promotional non-media cards (e.g. "promo-banner-1").
	raw := []byte(`[
		{"id":"promo-banner-1","type":"movie","name":"Promo Card","releaseInfo":"addon.example"},
		{"id":"tmdb:1726","type":"movie","name":"Iron Man","releaseInfo":"2008"},
		{"id":"tmdb:42009","type":"series","name":"Black Mirror","releaseInfo":"2011"},
		{"id":"tt0133093","type":"movie","name":"The Matrix","releaseInfo":"1999"},
		{"id":"kitsu:1234","type":"series","name":"Sample Anime","releaseInfo":"2020"},
		{"id":"tv:channel-1","type":"series","name":"Channel 1","releaseInfo":""},
		{"id":"provider-a:movie:sample-slug","type":"movie","name":"Sample","releaseInfo":"2024"},
		{"id":"603","type":"movie","name":"Numeric ID","releaseInfo":"1999"}
	]`)
	cards, err := decodeCards(raw, "movie")
	if err != nil {
		t.Fatalf("decodeCards: %v", err)
	}
	if len(cards) != 7 {
		t.Fatalf("got %d cards, want 7 (promo card dropped): %+v", len(cards), cards)
	}
	if cards[0].ID != "tmdb:1726" || cards[0].Type != "movie" {
		t.Errorf("card[0] = %+v, want movie tmdb:1726", cards[0])
	}
	if cards[1].ID != "tmdb:42009" || cards[1].Type != "serie" {
		t.Errorf("card[1] = %+v, want serie tmdb:42009", cards[1])
	}
}

func TestIsAddressableCardID(t *testing.T) {
	for _, valid := range []string{
		"tt0133093", "tt1", "TT14173636",
		"tmdb:1726", "tmdb:movie:603", "kitsu:1234", "tv:channel-1", "provider-a:movie:sample",
		"603", "1058424",
	} {
		if !isAddressableCardID(valid) {
			t.Errorf("isAddressableCardID(%q) = false, want true", valid)
		}
	}
	for _, invalid := range []string{
		"", "promo-banner-1", "x", "tt", "ttabc", ":", "prefix:", ":suffix",
	} {
		if isAddressableCardID(invalid) {
			t.Errorf("isAddressableCardID(%q) = true, want false", invalid)
		}
	}
}

func TestCatalogRedirectBlocksLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://127.0.0.1/private", 307)
	}))
	defer srv.Close()
	client := NewCatalogClient(nil, &config.Config{ManifestHosts: "localhost"})
	for _, target := range []string{srv.URL, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)} {
		_, err := client.fetchURL(context.Background(), target, "movie")
		if !errors.Is(err, config.ErrMediaURLNotAllowed) {
			t.Fatalf("expected policy denial, got %v", err)
		}
	}
	if conn, err := config.GuardedDial(nil)(context.Background(), "tcp", strings.TrimPrefix(strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), "http://")); err == nil {
		conn.Close()
		t.Fatal("DNS loopback allowed")
	}
}
