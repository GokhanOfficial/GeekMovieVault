package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/config"
	"geekmovievault/internal/manifests"
	"geekmovievault/internal/provider"
)

// newManifestHandler builds a Handler wired to a real migrated database and the
// production Store/Syncer pair, pre-populated with four test manifest rows for
// tests that exercise updates, deletes and syncs by id.
func newManifestHandler(t *testing.T, cfg *config.Config) *Handler {
	t.Helper()
	h := newEmptyManifestHandler(t, cfg)
	seedFourTestManifests(t, h)
	return h
}

func newEmptyManifestHandler(t *testing.T, cfg *config.Config) *Handler {
	t.Helper()
	db := newTestDB(t)
	store := manifests.NewStore(db)
	return &Handler{
		DB:             db,
		Config:         cfg,
		Manifests:      store,
		ManifestSyncer: manifests.NewSyncer(cfg, store),
	}
}

func seedFourTestManifests(t *testing.T, h *Handler) {
	t.Helper()
	if _, err := h.DB.Exec(`INSERT OR IGNORE INTO manifests (id, url, label, enabled, sort_order) VALUES
		(1, 'https://addon-1.example.test/manifest.json', 'Addon 1', 1, 10),
		(2, 'https://addon-2.example.test/manifest.json', 'Addon 2', 1, 20),
		(3, 'https://addon-3.example.test/manifest.json', 'Addon 3', 1, 30),
		(4, 'https://addon-4.example.test/manifest.json', 'Addon 4', 1, 40)`); err != nil {
		t.Fatalf("seed test manifests: %v", err)
	}
}

// loopbackManifestConfig names the httptest server's host in
// MANIFEST_HOST_ALLOWLIST, which is the documented way to run a private addon
// and the only way a 127.0.0.1 manifest can be fetched at all.
func loopbackManifestConfig(srv *httptest.Server) *config.Config {
	host := strings.TrimPrefix(srv.URL, "http://")
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	return &config.Config{ManifestHosts: host}
}

func listManifests(t *testing.T, h *Handler) []manifestResponse {
	t.Helper()
	rec := doGet(h.ListManifests, "/api/admin/manifests")
	statusIs(t, rec, http.StatusOK)
	var out []manifestResponse
	decode(t, rec, &out)
	return out
}

func createManifest(t *testing.T, h *Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doRequest(h.CreateManifest, http.MethodPost, "/api/admin/manifests", body)
}

func syncManifest(t *testing.T, h *Handler, id string) *httptest.ResponseRecorder {
	t.Helper()
	return doRequest(h.SyncManifest, http.MethodPost,
		"/api/admin/manifests/"+id+"/sync", "",
		withPathValue("manifestID", id))
}

func TestListManifestsReturnsEmptyArrayOnFreshDBAndEmptyRowArrays(t *testing.T) {
	h := newEmptyManifestHandler(t, &config.Config{})

	rec := doGet(h.ListManifests, "/api/admin/manifests")
	statusIs(t, rec, http.StatusOK)
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("fresh DB list = %s, want []", rec.Body.String())
	}

	created := createManifest(t, h, `{"url":"https://fresh.example.test/manifest.json","label":"Fresh"}`)
	statusIs(t, created, http.StatusOK)

	rec = doGet(h.ListManifests, "/api/admin/manifests")
	statusIs(t, rec, http.StatusOK)

	body := rec.Body.String()
	if strings.Contains(body, `"providers":null`) || strings.Contains(body, `"catalogs":null`) {
		t.Fatalf("list response contains a null array: %s", body)
	}

	var out []manifestResponse
	decode(t, rec, &out)
	if len(out) != 1 {
		t.Fatalf("got %d manifests, want 1", len(out))
	}
	if out[0].Label != "Fresh" || !out[0].Enabled || out[0].Providers == nil || out[0].Catalogs == nil {
		t.Errorf("unexpected row: %+v", out[0])
	}
}

// TestCreateManifestRejectsAPolicyViolatingURL covers both halves of
// cfg.ValidateManifestURL: the scheme rule and the host rule.
//
// The two are checked through the same handler so a re-implementation of one
// half cannot pass while the other stays correct — which is exactly the drift
// the brief warns about.
func TestCreateManifestRejectsAPolicyViolatingURL(t *testing.T) {
	// No allow-list: plain http is refused, on any host.
	h := newManifestHandler(t, &config.Config{})

	for _, tc := range []struct {
		name string
		url  string
	}{
		{"plain http", "http://example.com/manifest.json"},
		{"non-http scheme", "ftp://example.com/manifest.json"},
		{"file scheme", "file:///etc/passwd"},
		{"link-local host", "https://169.254.169.254/latest/meta-data/"},
		{"loopback host", "https://127.0.0.1/manifest.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := createManifest(t, h, fmt.Sprintf(`{"url":%q,"label":"x"}`, tc.url))
			statusIs(t, rec, http.StatusBadRequest)
			if got := decodeMap(t, rec)["detail"]; got == "" {
				t.Fatal("the rejection must carry a detail message")
			}
			// The rejected URL must not be echoed: an error body is a place the
			// query half of a third-party URL must never appear.
			if strings.Contains(rec.Body.String(), "manifest.json") {
				t.Errorf("the error body echoes the URL: %s", rec.Body.String())
			}
		})
	}

	// The allow-list is what admits a LAN addon over plain http. Without this
	// half, an operator following the documented setup cannot add their addon.
	allowed := newManifestHandler(t, &config.Config{ManifestHosts: "192.168.1.10"})
	rec := createManifest(t, allowed, `{"url":"http://192.168.1.10:11470/manifest.json","label":"Ev"}`)
	statusIs(t, rec, http.StatusOK)

	// ...and it admits exactly that host, not the address next to it.
	other := createManifest(t, allowed, `{"url":"http://192.168.1.11:11470/manifest.json","label":"Komşu"}`)
	statusIs(t, other, http.StatusBadRequest)
}

// TestCreateManifestDefaultsEnabledToTrue pins the *bool in the request struct.
//
// With a plain bool the zero value would make an add that omits `enabled` arrive
// disabled, and a disabled manifest is one whose providers nobody uses — so the
// operator would add an addon, see it listed, and get nothing from it.
func TestCreateManifestDefaultsEnabledToTrue(t *testing.T) {
	h := newManifestHandler(t, &config.Config{})

	rec := createManifest(t, h, `{"url":"https://addon.example/manifest.json","label":"Addon"}`)
	statusIs(t, rec, http.StatusOK)
	var created manifestResponse
	decode(t, rec, &created)
	if !created.Enabled {
		t.Fatal("a create without an explicit enabled flag arrived disabled")
	}
	if created.Label != "Addon" {
		t.Errorf("label = %q, want the one sent", created.Label)
	}
	if created.URL != "https://addon.example/manifest.json" {
		t.Errorf("url = %q, want it stored exactly as sent", created.URL)
	}

	explicitOff := createManifest(t, h, `{"url":"https://off.example/manifest.json","enabled":false}`)
	statusIs(t, explicitOff, http.StatusOK)
	var off manifestResponse
	decode(t, explicitOff, &off)
	if off.Enabled {
		t.Error("an explicit enabled:false was ignored")
	}
}

// TestCreateManifestRejectsADuplicateURL is the 409 path.
//
// Store.Upsert keys on the URL, so without the check this endpoint would answer
// 200 and silently edit the existing row — the panel's "add" would look like it
// worked while changing a manifest the operator did not select.
func TestCreateManifestRejectsADuplicateURL(t *testing.T) {
	h := newManifestHandler(t, &config.Config{})

	const url = "https://dup.example/manifest.json"
	first := createManifest(t, h, fmt.Sprintf(`{"url":%q,"label":"bir"}`, url))
	statusIs(t, first, http.StatusOK)

	second := createManifest(t, h, fmt.Sprintf(`{"url":%q,"label":"iki"}`, url))
	statusIs(t, second, http.StatusConflict)

	// The first row was not edited by the rejected second call.
	rows := listManifests(t, h)
	for _, row := range rows {
		if row.URL == url && row.Label != "bir" {
			t.Fatalf("the duplicate create overwrote the existing row: label = %q", row.Label)
		}
	}
}

// TestUpdateManifestKeepsTheStoredURLAndReReports404 covers the PUT contract:
// no URL in the body, the stored URL is reused, and an unknown id is a 404.
func TestUpdateManifestKeepsTheStoredURLAndReReports404(t *testing.T) {
	h := newManifestHandler(t, &config.Config{})

	created := createManifest(t, h, `{"url":"https://edit.example/manifest.json","label":"eski"}`)
	statusIs(t, created, http.StatusOK)
	var row manifestResponse
	decode(t, created, &row)

	rec := doRequest(h.UpdateManifest, http.MethodPut, "/api/admin/manifests/"+row.ID,
		`{"label":"yeni","enabled":false,"sort_order":70}`,
		withPathValue("manifestID", row.ID))
	statusIs(t, rec, http.StatusOK)
	var updated manifestResponse
	decode(t, rec, &updated)
	if updated.URL != row.URL {
		t.Errorf("URL changed on update: %q -> %q", row.URL, updated.URL)
	}
	if updated.Label != "yeni" || updated.Enabled || updated.SortOrder != 70 {
		t.Errorf("update did not apply: %+v", updated)
	}

	missing := doRequest(h.UpdateManifest, http.MethodPut, "/api/admin/manifests/9999",
		`{"label":"yok","enabled":true,"sort_order":0}`,
		withPathValue("manifestID", "9999"))
	statusIs(t, missing, http.StatusNotFound)
}

// TestSyncFailureKeepsThePriorProviderRowsAndSetsLastError is rule 5 and rule 6
// together, and it is the one that would be silently wrong if the handler
// marshalled SyncResult: on failure that value's Providers is nil, so the panel
// would show a last_error beside "0 providers" for a manifest whose provider
// rows are still in the database and still usable.
func TestSyncFailureKeepsThePriorProviderRowsAndSetsLastError(t *testing.T) {
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "upstream is down", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"scrapers": [
				{"id":"imu","name":"Imu","supportedTypes":["movie"],"filename":"providers/imu.js"},
				{"id":"provider-series","name":"ProviderSeries","supportedTypes":["tv"],"filename":"providers/provider-series.js"}
			]
		}`))
	}))
	defer srv.Close()

	h := newManifestHandler(t, loopbackManifestConfig(srv))

	// Seed row 3 with the httptest URL: manifest 3 is the shape with
	// scrapers and no catalogs.
	if _, err := h.DB.Exec(`UPDATE manifests SET url = ? WHERE id = 3`, srv.URL+"/manifest.json"); err != nil {
		t.Fatalf("seed url: %v", err)
	}

	first := syncManifest(t, h, "3")
	statusIs(t, first, http.StatusOK)
	var synced manifestSyncResponse
	decode(t, first, &synced)
	if synced.Error != "" {
		t.Fatalf("first sync reported an error: %s", synced.Error)
	}
	if len(synced.Providers) != 2 || len(synced.Manifest.Providers) != 2 {
		t.Fatalf("first sync wrote %d providers (manifest field %d), want 2",
			len(synced.Providers), len(synced.Manifest.Providers))
	}

	fail.Store(true)
	second := syncManifest(t, h, "3")
	statusIs(t, second, http.StatusOK)

	var failed manifestSyncResponse
	decode(t, second, &failed)
	if failed.Error == "" {
		t.Fatal("a failed sync must still answer 200 with error set")
	}
	if !strings.Contains(failed.Error, "500") {
		t.Errorf("error = %q, want the upstream status in it", failed.Error)
	}
	if len(failed.Providers) != 2 {
		t.Errorf("providers after a failed sync = %d, want the 2 rows still in the table", len(failed.Providers))
	}
	if len(failed.Manifest.Providers) != 2 {
		t.Errorf("manifest.providers after a failed sync = %d, want 2", len(failed.Manifest.Providers))
	}
	if failed.Manifest.LastError == "" {
		t.Error("manifest.last_error was not set by the failure")
	}
	if failed.Manifest.ConsecutiveFailures != 1 {
		t.Errorf("consecutive_failures = %d, want 1", failed.Manifest.ConsecutiveFailures)
	}
	if failed.Manifest.NextCheckAt == nil {
		t.Error("next_check_at is nil after a failure; the backoff was not scheduled")
	}

	// The rows in the database are the same ones, not a re-created set.
	rows, err := h.Manifests.ListProviders(context.Background(), "3")
	if err != nil {
		t.Fatalf("list providers: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("database has %d provider rows after the failure, want 2", len(rows))
	}
}

// TestSyncIsSingleFlightPerManifest counts the actual HTTP hits.
//
// Two clicks must not run two fetches. The server blocks until the test releases
// it, so both callers are unambiguously inside the handler window while it is
// held; if singleflight were absent, the second goroutine would already have
// reached the listener by the time the count is checked.
func TestSyncIsSingleFlightPerManifest(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	entered := make(chan struct{}, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		entered <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"scrapers":[{"id":"imu","supportedTypes":["movie"],"filename":"providers/imu.js"}]}`))
	}))
	defer srv.Close()

	h := newManifestHandler(t, loopbackManifestConfig(srv))
	if _, err := h.DB.Exec(`UPDATE manifests SET url = ? WHERE id = 3`, srv.URL+"/manifest.json"); err != nil {
		t.Fatalf("seed url: %v", err)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, 2)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i] = syncManifest(t, h, "3")
		}(i)
	}
	close(start)

	// Wait for the first request to reach the server, then give the second
	// goroutine ample time to arrive at the flight group.
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the first sync never reached the test server")
	}
	time.Sleep(100 * time.Millisecond)
	if n := hits.Load(); n != 1 {
		t.Errorf("server saw %d requests while the first was still running; want 1 (single-flight)", n)
	}

	close(release)
	wg.Wait()

	if n := hits.Load(); n != 1 {
		t.Errorf("server saw %d requests in total, want 1", n)
	}
	for i, rec := range results {
		if rec.Code != http.StatusOK {
			t.Fatalf("sync %d status = %d, want 200 (body: %s)", i, rec.Code, rec.Body.String())
		}
		var out manifestSyncResponse
		decode(t, rec, &out)
		if len(out.Providers) != 1 {
			t.Errorf("sync %d returned %d providers, want 1", i, len(out.Providers))
		}
	}
}

// TestSyncRejectsAMissingManifestWith404 keeps the one non-200 case honest: a
// sync of a row that does not exist is a 404, while every other failure is a 200
// carrying `error`.
func TestSyncRejectsAMissingManifestWith404(t *testing.T) {
	h := newManifestHandler(t, &config.Config{})
	statusIs(t, syncManifest(t, h, "4242"), http.StatusNotFound)
}

// TestDeleteManifestCascadesToProvidersAndCatalogs relies on migration 007's
// ON DELETE CASCADE and database.Open's _foreign_keys=ON; a delete that left
// rows behind would keep dead providers in whatever pool a later task builds.
func TestDeleteManifestCascadesToProvidersAndCatalogs(t *testing.T) {
	h := newManifestHandler(t, &config.Config{})
	ctx := context.Background()

	if err := h.Manifests.ReplaceProviders(ctx, "3", []manifests.ProviderRow{
		{ProviderID: "imu", Name: "Imu", Filename: "providers/imu.js", Categories: []string{"movie"}},
	}); err != nil {
		t.Fatalf("seed providers: %v", err)
	}
	if err := h.Manifests.ReplaceCatalogs(ctx, "3", []manifests.CatalogRow{
		{CatalogID: "top", Type: "movie", Name: "Top", Via: "http", Extra: []byte("[]"), Enabled: true},
	}); err != nil {
		t.Fatalf("seed catalogs: %v", err)
	}

	rec := doRequest(h.DeleteManifest, http.MethodDelete, "/api/admin/manifests/3", "",
		withPathValue("manifestID", "3"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (body: %s)", rec.Code, rec.Body.String())
	}

	var providers, catalogs int
	if err := h.DB.Get(&providers, `SELECT COUNT(*) FROM manifest_providers WHERE manifest_id = 3`); err != nil {
		t.Fatalf("count providers: %v", err)
	}
	if err := h.DB.Get(&catalogs, `SELECT COUNT(*) FROM manifest_catalogs WHERE manifest_id = 3`); err != nil {
		t.Fatalf("count catalogs: %v", err)
	}
	if providers != 0 || catalogs != 0 {
		t.Fatalf("delete left %d provider rows and %d catalog rows; the cascade did not run", providers, catalogs)
	}

	if rows := listManifests(t, h); len(rows) != 3 {
		t.Fatalf("list has %d manifests after delete, want 3", len(rows))
	}
}

// TestManifestHandlersAnswer503WithoutAStore matches media.go's "not wired up"
// branch: test helpers elsewhere in this package build a Handler with no
// Manifests field, and a nil dereference in an admin route would take the whole
// process down.
func TestManifestHandlersAnswer503WithoutAStore(t *testing.T) {
	h := &Handler{}
	requests := []struct {
		name   string
		handle http.HandlerFunc
		method string
	}{
		{"list", h.ListManifests, http.MethodGet},
		{"create", h.CreateManifest, http.MethodPost},
		{"update", h.UpdateManifest, http.MethodPut},
		{"delete", h.DeleteManifest, http.MethodDelete},
		{"sync", h.SyncManifest, http.MethodPost},
		{"update catalogs", h.UpdateManifestCatalogs, http.MethodPut},
	}
	for _, req := range requests {
		rec := doRequest(req.handle, req.method, "/api/admin/manifests/1", "{}",
			withPathValue("manifestID", "1"))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s without a store: status = %d, want 503 (body: %s)", req.name, rec.Code, rec.Body.String())
		}
	}
}

// TestSyncErrorTextCarriesNoManifestQueryFromAnEchoingErrorPage is F1 at the
// handler's boundary, and it is the test the one above should have been.
//
// That test's fixture body is the word "nope", so it only proves the URL
// interpolation is redacted. A real 404 page names the URI it was asked for — the
// most ordinary way an error body carries the query — and 512 bytes of that page
// were quoted into last_error and copied into the sync response's `error`. This
// server echoes the request URI, which is exactly the upstream that leaked.
func TestSyncErrorTextCarriesNoManifestQueryFromAnEchoingErrorPage(t *testing.T) {
	const secret = "s3cr3t-token-value"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintf(w, "<html>The requested URL %s was not found</html>", r.URL.RequestURI())
	}))
	defer srv.Close()

	h := newManifestHandler(t, loopbackManifestConfig(srv))
	secretURL := srv.URL + "/manifest.json?token=" + secret
	if _, err := h.DB.Exec(`UPDATE manifests SET url = ? WHERE id = 3`, secretURL); err != nil {
		t.Fatalf("seed url: %v", err)
	}

	rec := syncManifest(t, h, "3")
	statusIs(t, rec, http.StatusOK)

	var out manifestSyncResponse
	decode(t, rec, &out)
	if out.Error == "" {
		t.Fatal("the 404 should have produced an error")
	}
	// The URL the admin typed is still echoed verbatim in manifest.url — that is
	// deliberate — but neither text the operator did not type may contain it.
	if !strings.Contains(out.Manifest.URL, "token="+secret) {
		t.Errorf("manifest.url = %q, want it echoed verbatim", out.Manifest.URL)
	}
	if strings.Contains(out.Error, secret) {
		t.Errorf("the sync error leaked the query string: %q", out.Error)
	}
	if strings.Contains(out.Manifest.LastError, secret) {
		t.Errorf("last_error leaked the query string: %q", out.Manifest.LastError)
	}
	// The status and the query-free URL remain, which is what keeps the message
	// diagnosable after the body is dropped.
	if !strings.Contains(out.Error, "404") || !strings.Contains(out.Error, srv.URL+"/manifest.json") {
		t.Errorf("error = %q, want the status and the query-free URL", out.Error)
	}

	// The stored column, not just the response: the text survives the process.
	var stored string
	if err := h.DB.Get(&stored, `SELECT last_error FROM manifests WHERE id = 3`); err != nil {
		t.Fatalf("read last_error: %v", err)
	}
	if strings.Contains(stored, secret) {
		t.Errorf("manifests.last_error leaked the query string: %q", stored)
	}
}

// TestCreateManifestStoresAPaddedURLTrimmed is F2. ValidateManifestURL trims before
// it parses, so "  https://x/manifest.json  " was accepted, then stored raw: the row
// could never sync ("first path segment in URL cannot contain colon"), and adding
// the same address unpadded afterwards made a SECOND row for one address because the
// duplicate check compared raw bytes.
//
// Only surrounding whitespace is normalised. The path, the percent-escapes and the
// query are byte-exact, because a manifest's path is case- and percent-significant
// and a normalised copy would fetch a different document than the one pasted.
func TestCreateManifestStoresAPaddedURLTrimmed(t *testing.T) {
	h := newManifestHandler(t, &config.Config{})

	const unpadded = "https://padded.example/manifest.json?token=abc"
	rec := createManifest(t, h, `{"url":"  `+unpadded+`  ","label":"padded"}`)
	statusIs(t, rec, http.StatusOK)
	var created manifestResponse
	decode(t, rec, &created)
	if created.URL != unpadded {
		t.Fatalf("created url = %q, want %q with the padding trimmed", created.URL, unpadded)
	}

	// The row in the database is the trimmed one, and there is exactly one of them.
	var stored []string
	if err := h.DB.Select(&stored, `SELECT url FROM manifests WHERE url LIKE '%padded.example%'`); err != nil {
		t.Fatalf("read urls: %v", err)
	}
	if len(stored) != 1 || stored[0] != unpadded {
		t.Fatalf("stored urls = %q, want exactly [%q]", stored, unpadded)
	}

	// Adding the same address unpadded is the same key, so it is a 409 and not a
	// second, broken row.
	again := createManifest(t, h, fmt.Sprintf(`{"url":%q,"label":"tekrar"}`, unpadded))
	statusIs(t, again, http.StatusConflict)

	// And the other direction: padded after unpadded is the same collision.
	padded := createManifest(t, h, `{"url":"\t`+unpadded+`\n","label":"yine"}`)
	statusIs(t, padded, http.StatusConflict)

	rows := listManifests(t, h)
	n := 0
	for _, row := range rows {
		if strings.Contains(row.URL, "padded.example") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d rows for one address, want 1", n)
	}

	// The stored row syncs. A trailing space is an ordinary paste mistake, and it
	// must not produce a manifest that is permanently broken.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"scrapers":[{"id":"imu","supportedTypes":["movie"],"filename":"providers/imu.js"}]}`))
	}))
	defer srv.Close()
	allowed := newManifestHandler(t, loopbackManifestConfig(srv))
	synced := createManifest(t, allowed, fmt.Sprintf(`{"url":"  %s/manifest.json  "}`, srv.URL))
	statusIs(t, synced, http.StatusOK)
	var syncRow manifestResponse
	decode(t, synced, &syncRow)
	out := syncManifest(t, allowed, syncRow.ID)
	statusIs(t, out, http.StatusOK)
	var result manifestSyncResponse
	decode(t, out, &result)
	if result.Error != "" {
		t.Fatalf("syncing the trimmed row failed: %s", result.Error)
	}
	if len(result.Providers) != 1 {
		t.Fatalf("sync wrote %d providers, want 1", len(result.Providers))
	}
}

// TestCreateManifestRefusesWhenTheDuplicateCheckFails is F5. manifestURLExists used
// to return false on a read failure, and Upsert then finds the row by URL and issues
// an UPDATE — no UNIQUE violation is reachable on that path. So a transient read
// error turned the operator's "add" into a silent edit of a different manifest, and
// nothing in the panel revealed it.
//
// The failure is induced without a broken schema and without closing the pool: one
// unrelated row carries an unparseable sort_order, so Store.List's scan fails for
// every read, while Upsert's single-row lookup for the target address still
// succeeds. That is precisely the asymmetry that made "add" become "edit": the
// duplicate check sees an error, the write does not.
func TestCreateManifestRefusesWhenTheDuplicateCheckFails(t *testing.T) {
	h := newManifestHandler(t, &config.Config{})

	const target = "https://unchecked.example/manifest.json"
	first := createManifest(t, h, fmt.Sprintf(`{"url":%q,"label":"orijinal"}`, target))
	statusIs(t, first, http.StatusOK)
	var existing manifestResponse
	decode(t, first, &existing)

	// Poison the LIST only. sort_order is scanned into an int, so a text value in one
	// row makes SelectContext fail on the scan. The target row is untouched, and
	// Upsert's UPDATE path never reads sort_order, so a Get/Upsert by URL still works.
	if _, err := h.DB.Exec(`UPDATE manifests SET sort_order = 'abc' WHERE id = 1`); err != nil {
		t.Fatalf("poison a row: %v", err)
	}

	// Sanity: the store really is in the asymmetric state this test depends on.
	if _, err := h.Manifests.List(context.Background()); err == nil {
		t.Fatal("Store.List succeeded on a row with an unparseable sort_order; the test's premise does not hold")
	}
	if _, ok, err := h.Manifests.Get(context.Background(), existing.ID); err != nil || !ok {
		t.Fatalf("Store.Get of the target row failed (%v, found=%v); the asymmetry is not what this test models", err, ok)
	}

	rec := createManifest(t, h, fmt.Sprintf(`{"url":%q,"label":"sessiz-duzenleme"}`, target))
	statusIs(t, rec, http.StatusInternalServerError)
	if detail, _ := decodeMap(t, rec)["detail"].(string); detail != "Manifest adresi denetlenemedi" {
		t.Errorf("detail = %q, want the duplicate-check failure message", detail)
	}

	// The row the operator believes they are ADDING to is untouched. On the old
	// code this is where the label had been rewritten.
	var label string
	if err := h.DB.Get(&label, `SELECT label FROM manifests WHERE id = ?`, existing.ID); err != nil {
		t.Fatalf("read label: %v", err)
	}
	if label != "orijinal" {
		t.Fatalf("label = %q, want %q: a failed duplicate check silently edited the row", label, "orijinal")
	}
}

// TestUpdateManifestDoesNotDuplicateARowWithAPaddedStoredKey is F7, the regression
// the round-1 trim introduced.
//
// Store.Upsert trims its key, and UpdateManifest feeds it back the row's STORED URL.
// On a row whose key still carries padding — the exact broken row F2 describes,
// written before that fix — trimming turns "  https://…  " into a value the
// exact-key SELECT cannot find (the row is keyed by the padded text), so Upsert
// falls into its sql.ErrNoRows branch and INSERTs a second row. The handler then
// answers 200 with the NEW row's id, and the panel shows an edit that was really a
// duplicate.
//
// The row is inserted DIRECTLY through the DB on purpose. The handler can no longer
// produce a padded key — CreateManifest trims — so the store's database is the only
// way to reach the state a pre-fix deployment is already in, and reaching it is the
// whole test.
//
// The fix is identity by id, not by value: the handler knows which row the operator
// selected, so the write must say so. Trimming `entry.URL` in UpdateManifest would
// change nothing — that is already the value Upsert derives — which is why the fix
// is Store.Update(ctx, id, e).
func TestUpdateManifestDoesNotDuplicateARowWithAPaddedStoredKey(t *testing.T) {
	h := newManifestHandler(t, &config.Config{})

	const padded = "  https://padded.example/manifest.json  "
	res, err := h.DB.ExecContext(context.Background(),
		`INSERT INTO manifests (url, label, enabled, sort_order) VALUES (?, ?, ?, ?)`,
		padded, "eski", 1, 50)
	if err != nil {
		t.Fatalf("insert the legacy padded row: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("read the inserted id: %v", err)
	}
	idText := strconv.FormatInt(id, 10)

	rec := doRequest(h.UpdateManifest, http.MethodPut, "/api/admin/manifests/"+idText,
		`{"label":"yeni","enabled":true,"sort_order":50}`,
		withPathValue("manifestID", idText))
	statusIs(t, rec, http.StatusOK)

	// One row, and it is the one the operator selected — not merely a row that
	// happens to look right.
	var rows []struct {
		ID    int64  `db:"id"`
		URL   string `db:"url"`
		Label string `db:"label"`
	}
	if err := h.DB.SelectContext(context.Background(), &rows,
		`SELECT id, url, label FROM manifests WHERE url LIKE '%padded.example%' ORDER BY id`); err != nil {
		t.Fatalf("read the padded rows: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("update produced %d rows for one address (%+v); want 1: the update inserted a duplicate",
			len(rows), rows)
	}
	if rows[0].ID != id {
		t.Fatalf("surviving row id = %d, want %d: the answer is a different row than the one updated", rows[0].ID, id)
	}
	if rows[0].Label != "yeni" {
		t.Errorf("label = %q, want the update applied", rows[0].Label)
	}
	// Update does not rewrite a key it does not own. Leaving the padded key alone is
	// the contract: a legacy-key migration is not this task, and silently rewriting
	// one would make this test pass for the wrong reason.
	if rows[0].URL != padded {
		t.Errorf("stored url = %q, want the existing padded key left untouched", rows[0].URL)
	}
}

// newHashValidatingSidecar returns an httptest server that mimics the sidecar's
// digest gate: any provider with an empty expected_sha256 or matching newSHA
// loads with newSHA; any other expected_sha256 fails with "bundle hash changed".
func newHashValidatingSidecar(t *testing.T, newSHA string, pushCount *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/registry/sync" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"scrapers":[{"id":"imu","name":"Imu","supportedTypes":["movie"],"filename":"providers/imu.js"}]}`))
			return
		}
		if pushCount != nil {
			pushCount.Add(1)
		}
		var req struct {
			Manifests []struct {
				ID        string `json:"id"`
				Enabled   bool   `json:"enabled"`
				Providers []struct {
					ID             string   `json:"id"`
					Name           string   `json:"name"`
					Categories     []string `json:"categories"`
					Formats        []string `json:"formats"`
					ExpectedSHA256 string   `json:"expected_sha256"`
				} `json:"providers"`
			} `json:"manifests"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		type loadedOut struct {
			ID         string   `json:"id"`
			ManifestID string   `json:"manifest_id"`
			ProviderID string   `json:"provider_id"`
			Name       string   `json:"name"`
			Hooks      []string `json:"hooks"`
			Categories []string `json:"categories"`
			Formats    []string `json:"formats"`
			SHA256     string   `json:"sha256"`
		}
		type failedOut struct {
			ManifestID string `json:"manifest_id"`
			ProviderID string `json:"provider_id"`
			Error      string `json:"error"`
		}
		ans := struct {
			Swap   string      `json:"swap"`
			Loaded []loadedOut `json:"loaded"`
			Failed []failedOut `json:"failed"`
		}{Swap: "ok"}
		for _, m := range req.Manifests {
			if !m.Enabled {
				continue
			}
			for _, p := range m.Providers {
				if p.ExpectedSHA256 != "" && p.ExpectedSHA256 != newSHA {
					ans.Failed = append(ans.Failed, failedOut{
						ManifestID: m.ID,
						ProviderID: p.ID,
						Error:      "bundle hash changed",
					})
					continue
				}
				ans.Loaded = append(ans.Loaded, loadedOut{
					ID:         m.ID + "-" + p.ID,
					ManifestID: m.ID,
					ProviderID: p.ID,
					Name:       p.Name,
					Hooks:      []string{"getStreams"},
					Categories: p.Categories,
					Formats:    p.Formats,
					SHA256:     newSHA,
				})
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ans)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestApproveManifestHashesPushesSynchronouslyAndReturnsFreshProviders(t *testing.T) {
	var pushes atomic.Int32
	srv := newHashValidatingSidecar(t, "fresh-sha-v2", &pushes)
	cfg := loopbackManifestConfig(srv)
	h := newManifestHandler(t, cfg)
	h.ManifestScheduler = manifests.NewScheduler(cfg, h.Manifests, h.ManifestSyncer,
		manifests.WithProviderBaseURL(srv.URL))

	// Seed manifest 3 with a provider currently failing on a stale hash.
	if err := h.Manifests.ReplaceProviders(context.Background(), "3", []manifests.ProviderRow{
		{
			ProviderID: "imu",
			Name:       "Imu",
			Filename:   "providers/imu.js",
			Categories: []string{"movie"},
			SHA256:     "stale-sha-v1",
			Loaded:     false,
			LoadError:  "bundle hash changed",
		},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	rec := doRequest(h.ApproveManifestHashes, http.MethodPost,
		"/api/admin/manifests/3/approve-hashes", "",
		withPathValue("manifestID", "3"))
	statusIs(t, rec, http.StatusOK)

	if got := pushes.Load(); got != 1 {
		t.Fatalf("synchronous sidecar pushes = %d, want 1", got)
	}

	var resp manifestResponse
	decode(t, rec, &resp)
	if len(resp.Providers) != 1 {
		t.Fatalf("got %d providers, want 1", len(resp.Providers))
	}
	p := resp.Providers[0]
	if !p.Loaded || p.LoadError != "" || p.SHA256 != "fresh-sha-v2" {
		t.Fatalf("provider after approve-hashes = %+v, want loaded=true load_error=\"\" sha256=fresh-sha-v2", p)
	}

	// Missing manifest answers 404.
	missing := doRequest(h.ApproveManifestHashes, http.MethodPost,
		"/api/admin/manifests/9999/approve-hashes", "",
		withPathValue("manifestID", "9999"))
	statusIs(t, missing, http.StatusNotFound)

	// Without a scheduler (nil), approve-hashes still clears hashes and answers 200.
	hNoSched := newManifestHandler(t, &config.Config{})
	if err := hNoSched.Manifests.ReplaceProviders(context.Background(), "3", []manifests.ProviderRow{
		{ProviderID: "imu", Name: "Imu", Filename: "providers/imu.js", SHA256: "old", LoadError: "bundle hash changed"},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}
	recNoSched := doRequest(hNoSched.ApproveManifestHashes, http.MethodPost,
		"/api/admin/manifests/3/approve-hashes", "",
		withPathValue("manifestID", "3"))
	statusIs(t, recNoSched, http.StatusOK)
	var noSchedResp manifestResponse
	decode(t, recNoSched, &noSchedResp)
	if len(noSchedResp.Providers) != 1 || noSchedResp.Providers[0].SHA256 != "" || noSchedResp.Providers[0].LoadError != "" {
		t.Fatalf("no-scheduler approve-hashes provider = %+v, want cleared sha256 & load_error", noSchedResp.Providers)
	}
}

func TestUpdateManifestAutoApproveHashesToggleAndPreservation(t *testing.T) {
	var pushes atomic.Int32
	srv := newHashValidatingSidecar(t, "rolling-sha-v3", &pushes)
	cfg := loopbackManifestConfig(srv)
	h := newManifestHandler(t, cfg)
	h.ManifestScheduler = manifests.NewScheduler(cfg, h.Manifests, h.ManifestSyncer,
		manifests.WithProviderBaseURL(srv.URL))

	if err := h.Manifests.ReplaceProviders(context.Background(), "4", []manifests.ProviderRow{
		{
			ProviderID: "imu",
			Name:       "Imu",
			Filename:   "providers/imu.js",
			Categories: []string{"movie"},
			SHA256:     "stale-sha-v1",
			Loaded:     false,
			LoadError:  "bundle hash changed",
		},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	// Enabling auto_approve_hashes clears stale hashes, pushes synchronously, and returns loaded providers.
	rec := doRequest(h.UpdateManifest, http.MethodPut, "/api/admin/manifests/4",
		`{"label":"Bundle Manifest","enabled":true,"sort_order":40,"auto_approve_hashes":true}`,
		withPathValue("manifestID", "4"))
	statusIs(t, rec, http.StatusOK)
	var updated manifestResponse
	decode(t, rec, &updated)
	if !updated.AutoApproveHashes {
		t.Fatal("auto_approve_hashes = false after setting true")
	}
	if pushes.Load() != 1 {
		t.Fatalf("pushes = %d, want 1 synchronous push when turning auto_approve_hashes on", pushes.Load())
	}
	if len(updated.Providers) != 1 || !updated.Providers[0].Loaded || updated.Providers[0].SHA256 != "rolling-sha-v3" || updated.Providers[0].LoadError != "" {
		t.Fatalf("providers after enabling auto_approve_hashes = %+v, want loaded=true sha=rolling-sha-v3", updated.Providers)
	}

	// Omitting auto_approve_hashes in a subsequent PUT must preserve true.
	rec2 := doRequest(h.UpdateManifest, http.MethodPut, "/api/admin/manifests/4",
		`{"label":"Bundle Manifest Renamed","enabled":true,"sort_order":45}`,
		withPathValue("manifestID", "4"))
	statusIs(t, rec2, http.StatusOK)
	var preserved manifestResponse
	decode(t, rec2, &preserved)
	if !preserved.AutoApproveHashes {
		t.Fatal("PUT omitting auto_approve_hashes reset it to false")
	}
	if preserved.Label != "Bundle Manifest Renamed" || preserved.SortOrder != 45 {
		t.Errorf("label/sort_order not updated: %+v", preserved)
	}

	// Explicitly turning auto_approve_hashes off persists false.
	rec3 := doRequest(h.UpdateManifest, http.MethodPut, "/api/admin/manifests/4",
		`{"label":"Bundle Manifest Renamed","enabled":true,"sort_order":45,"auto_approve_hashes":false}`,
		withPathValue("manifestID", "4"))
	statusIs(t, rec3, http.StatusOK)
	var disabled manifestResponse
	decode(t, rec3, &disabled)
	if disabled.AutoApproveHashes {
		t.Fatal("auto_approve_hashes = true after explicitly setting false")
	}
}

func TestSyncManifestWithApproveHashesQueryParam(t *testing.T) {
	var pushes atomic.Int32
	srv := newHashValidatingSidecar(t, "synced-sha-v4", &pushes)
	cfg := loopbackManifestConfig(srv)
	h := newEmptyManifestHandler(t, cfg)
	h.ManifestScheduler = manifests.NewScheduler(cfg, h.Manifests, h.ManifestSyncer,
		manifests.WithProviderBaseURL(srv.URL))

	created := createManifest(t, h, fmt.Sprintf(`{"url":%q,"label":"Local"}`, srv.URL+"/manifest.json"))
	statusIs(t, created, http.StatusOK)
	var row manifestResponse
	decode(t, created, &row)

	if err := h.Manifests.ReplaceProviders(context.Background(), row.ID, []manifests.ProviderRow{
		{
			ProviderID: "imu",
			Name:       "Imu",
			Filename:   "providers/imu.js",
			Categories: []string{"movie"},
			SHA256:     "old-sha",
			Loaded:     false,
			LoadError:  "bundle hash changed",
		},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	rec := doRequest(h.SyncManifest, http.MethodPost,
		"/api/admin/manifests/"+row.ID+"/sync?approve_hashes=1", "",
		withPathValue("manifestID", row.ID))
	statusIs(t, rec, http.StatusOK)

	var resp manifestSyncResponse
	decode(t, rec, &resp)
	if resp.Error != "" {
		t.Fatalf("sync error = %q, want empty", resp.Error)
	}
	if pushes.Load() != 1 {
		t.Fatalf("pushes = %d, want 1", pushes.Load())
	}
	if len(resp.Providers) != 1 || !resp.Providers[0].Loaded || resp.Providers[0].SHA256 != "synced-sha-v4" || resp.Providers[0].LoadError != "" {
		t.Fatalf("providers after sync?approve_hashes=1 = %+v, want loaded=true sha=synced-sha-v4", resp.Providers)
	}
}

func TestManifestEditsTriggerSchedulerPush(t *testing.T) {
	newHarness := func(t *testing.T) (*Handler, func(int) map[string]any) {
		t.Helper()
		var (
			mu     sync.Mutex
			pushes []map[string]any
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/registry/sync" {
				http.NotFound(w, r)
				return
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			mu.Lock()
			pushes = append(pushes, body)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"swap":"ok","loaded":[],"failed":[]}`))
		}))
		t.Cleanup(srv.Close)

		cfg := loopbackManifestConfig(srv)
		db := newTestDB(t)
		store := manifests.NewStore(db)
		syncer := manifests.NewSyncer(cfg, store)
		sched := manifests.NewScheduler(cfg, store, syncer, manifests.WithProviderBaseURL(srv.URL))
		h := &Handler{DB: db, Config: cfg, Manifests: store, ManifestSyncer: syncer, ManifestScheduler: sched}
		seedFourTestManifests(t, h)
		if _, err := db.Exec(`UPDATE manifests SET next_check_at = '2099-01-01 00:00:00.000000000'`); err != nil {
			t.Fatalf("park schedule: %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			sched.Run(ctx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})

		waitPush := func(n int) map[string]any {
			t.Helper()
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				mu.Lock()
				got := len(pushes)
				var last map[string]any
				if got > 0 {
					last = pushes[got-1]
				}
				mu.Unlock()
				if got >= n {
					return last
				}
				time.Sleep(5 * time.Millisecond)
			}
			t.Fatalf("did not receive push #%d within 5s", n)
			return nil
		}
		return h, waitPush
	}

	pushedByID := func(body map[string]any, id string) (map[string]any, bool) {
		list, _ := body["manifests"].([]any)
		for _, item := range list {
			if m, ok := item.(map[string]any); ok && m["id"] == id {
				return m, true
			}
		}
		return nil, false
	}

	t.Run("disable pushes enabled=false while untouched stays enabled", func(t *testing.T) {
		h, waitPush := newHarness(t)
		waitPush(1)
		rec := doRequest(h.UpdateManifest, http.MethodPut, "/api/admin/manifests/3",
			`{"label":"provider-addon","enabled":false,"sort_order":0}`, withPathValue("manifestID", "3"))
		statusIs(t, rec, http.StatusOK)
		body := waitPush(2)
		if m, ok := pushedByID(body, "3"); !ok || m["enabled"] != false {
			t.Errorf("manifest 3 = %v (found=%v), want enabled=false", m, ok)
		}
		if m, ok := pushedByID(body, "4"); !ok || m["enabled"] != true {
			t.Errorf("manifest 4 = %v (found=%v), want enabled=true", m, ok)
		}
	})

	t.Run("label edit triggers push", func(t *testing.T) {
		h, waitPush := newHarness(t)
		waitPush(1)
		rec := doRequest(h.UpdateManifest, http.MethodPut, "/api/admin/manifests/3",
			`{"label":"yeni ad","enabled":true,"sort_order":30}`, withPathValue("manifestID", "3"))
		statusIs(t, rec, http.StatusOK)
		waitPush(2)
	})

	t.Run("delete removes manifest from pushed set", func(t *testing.T) {
		h, waitPush := newHarness(t)
		waitPush(1)
		rec := doRequest(h.DeleteManifest, http.MethodDelete, "/api/admin/manifests/3", "",
			withPathValue("manifestID", "3"))
		statusIs(t, rec, http.StatusNoContent)
		if _, found := pushedByID(waitPush(2), "3"); found {
			t.Fatal("deleted manifest 3 still present in pushed body")
		}
	})

	t.Run("sync button triggers push", func(t *testing.T) {
		h, waitPush := newHarness(t)
		waitPush(1)
		statusIs(t, syncManifest(t, h, "3"), http.StatusOK)
		waitPush(2)
	})
}

func TestThePanelShowsTheDigestAfterARecordedLoad(t *testing.T) {
	h := newManifestHandler(t, &config.Config{})
	ctx := context.Background()
	if err := h.Manifests.ReplaceProviders(ctx, "3", []manifests.ProviderRow{
		{ProviderID: "imu", Name: "Imu", Filename: "providers/imu.js", Categories: []string{"movie"}},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}
	if err := h.Manifests.RecordLoads(ctx, []manifests.ProviderLoad{
		{ManifestID: "3", ProviderID: "imu", Loaded: true, SHA256: "e9ab1234cdef5678", Hooks: []string{"getStreams"}},
	}); err != nil {
		t.Fatalf("RecordLoads: %v", err)
	}

	rec := doGet(h.ListManifests, "/api/admin/manifests")
	statusIs(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"sha256":"e9ab1234cdef5678"`) {
		t.Errorf("admin JSON missing sha256 key: %s", rec.Body.String())
	}
	var rows []manifestResponse
	decode(t, rec, &rows)
	for _, row := range rows {
		if row.ID == "3" {
			if len(row.Providers) != 1 || row.Providers[0].SHA256 != "e9ab1234cdef5678" || !row.Providers[0].Loaded || row.Providers[0].LoadError != "" {
				t.Fatalf("manifest 3 providers = %+v", row.Providers)
			}
			return
		}
	}
	t.Fatal("manifest 3 missing from list")
}

// TestUpdateManifestCatalogs exercises PUT /api/admin/manifests/{manifestID}/catalogs:
// malformed JSON (400), missing manifest (404), and toggling enabled false/true persisted.
func TestUpdateManifestCatalogs(t *testing.T) {
	h := newManifestHandler(t, &config.Config{})
	ctx := context.Background()
	if err := h.Manifests.ReplaceCatalogs(ctx, "3", []manifests.CatalogRow{
		{ManifestID: "3", CatalogID: "top-movies", Type: "movie", Name: "Top Movies", Via: "http", Enabled: true},
		{ManifestID: "3", CatalogID: "top-series", Type: "serie", Name: "Top Series", Via: "http", Enabled: true},
	}); err != nil {
		t.Fatalf("ReplaceCatalogs: %v", err)
	}

	// Malformed JSON -> 400.
	bad := doRequest(h.UpdateManifestCatalogs, http.MethodPut, "/api/admin/manifests/3/catalogs",
		`{not-json`, withPathValue("manifestID", "3"))
	statusIs(t, bad, http.StatusBadRequest)

	// Missing manifest -> 404.
	missing := doRequest(h.UpdateManifestCatalogs, http.MethodPut, "/api/admin/manifests/999/catalogs",
		`{"enabled":false}`, withPathValue("manifestID", "999"))
	statusIs(t, missing, http.StatusNotFound)

	// Disable all catalogs for manifest 3.
	disable := doRequest(h.UpdateManifestCatalogs, http.MethodPut, "/api/admin/manifests/3/catalogs",
		`{"enabled":false}`, withPathValue("manifestID", "3"))
	statusIs(t, disable, http.StatusOK)
	var detail manifestResponse
	decode(t, disable, &detail)
	if len(detail.Catalogs) != 2 {
		t.Fatalf("catalogs = %+v, want 2", detail.Catalogs)
	}
	for _, c := range detail.Catalogs {
		if c.Enabled {
			t.Errorf("catalog %s still enabled after PUT enabled=false", c.ID)
		}
	}

	// Re-enable and verify persistence from the store.
	enable := doRequest(h.UpdateManifestCatalogs, http.MethodPut, "/api/admin/manifests/3/catalogs",
		`{"enabled":true}`, withPathValue("manifestID", "3"))
	statusIs(t, enable, http.StatusOK)
	rows, err := h.Manifests.ListCatalogs(ctx, "3")
	if err != nil {
		t.Fatalf("ListCatalogs: %v", err)
	}
	for _, c := range rows {
		if !c.Enabled {
			t.Errorf("catalog %s not re-enabled in DB", c.CatalogID)
		}
	}
}

func TestForgetReadySourcesClearsProviderAddonStreamAndLiveCaches(t *testing.T) {
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"streams":[{"provider":"provider-a","url":"https://cdn.example.test/video.m3u8","quality":"1080p","format":"hls"}],"partial":false,"failed":[]}`))
	}))
	defer sidecar.Close()

	client := provider.NewClient(&config.Config{},
		provider.WithBaseURL(sidecar.URL),
		provider.WithHTTPClient(sidecar.Client()),
	)
	req := provider.StreamRequest{TMDBID: 603, MediaType: "movie"}
	if _, err := client.Sources(context.Background(), req); err != nil {
		t.Fatalf("Sources: %v", err)
	}
	if _, ok := client.CachedSources(req); !ok {
		t.Fatal("expected provider source cache hit before invalidation")
	}

	h := newEmptyManifestHandler(t, &config.Config{})
	h.Providers = client
	h.streamRuns = map[string]*streamRun{"k": {key: "k"}}
	h.addonState = map[string]*addonShelvesCache{"tr": {fingerprint: "fp"}}
	h.live.Put("p\x00ch", provider.StreamsResult{}, time.Now().Add(time.Minute), 16)

	h.ForgetReadySources()

	if _, ok := client.CachedSources(req); ok {
		t.Error("provider source cache was not cleared by ForgetReadySources")
	}
	if len(h.streamRuns) != 0 {
		t.Errorf("streamRuns len = %d, want 0", len(h.streamRuns))
	}
	if h.addonState != nil {
		t.Error("addonState was not cleared by ForgetReadySources")
	}
	if _, ok := h.live.Get("p\x00ch"); ok {
		t.Error("live cache was not cleared by ForgetReadySources")
	}
}
