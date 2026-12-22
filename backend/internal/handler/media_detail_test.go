package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/catalog"
)

// waitFor polls cond until it holds or the deadline expires. Used instead of a
// fixed sleep so the tests stay fast on a healthy machine and still tolerate a
// slow one.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition was not met within 2s")
}

// waitForRow waits for a scalar query to reach want, tolerating the background
// goroutine that writes it (page-visit logging is intentionally async).
func waitForRow(t *testing.T, db *sqlx.DB, query string, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var got int
	for time.Now().Before(deadline) {
		if err := db.Get(&got, query); err == nil && got == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s = %d, want %d", query, got, want)
}

// detailFor builds an id from a fixture row.
func detailFor(tmdbID int, mediaType string) catalog.ID {
	return catalog.ID{Type: catalog.MediaType(mediaType), TMDBID: tmdbID}
}

// TestMediaDetailNeverShipsUpstreamLinks is the security regression test for the
// detail endpoint.
//
// Video/CDN links must only ever leave the server through /api/stream/*. Handing a
// raw upstream link to the browser both bypasses our access logs (the provider
// sees the viewer's IP instead of ours) and leaks the upstream host's catalogue
// structure. The payload is typed now, so the link-carrying fields that used to be
// here are gone entirely — videos and downloads are always empty arrays — and the
// scrub is the defence for the day a field is added back.
func TestMediaDetailNeverShipsUpstreamLinks(t *testing.T) {
	h, _ := newTestHandler(t)
	id := detailFor(1, "movie")
	user := newUser(t, h.DB, "alice", false)

	rec := doGet(h.MediaDetail, "/api/media/"+id.String()+"?type=movie",
		withPathValue("mediaID", id.String()), withUser(&user))
	statusIs(t, rec, http.StatusOK)

	raw := rec.Body.String()
	for _, forbidden := range []string{"cdn.example", `"link"`, "homepage", "embed_url"} {
		if strings.Contains(raw, forbidden) {
			t.Errorf("the detail payload still contains %q:\n%s", forbidden, raw)
		}
	}

	// ...and the fields the detail page actually renders must survive.
	body := decodeMap(t, rec)
	if body["title"] != "Detaylı Başlık" {
		t.Errorf("title = %v", body["title"])
	}
	if body["tagline"] != "Slogan" {
		t.Errorf("tagline = %v, want it preserved", body["tagline"])
	}
	if body["runtime"] == nil {
		t.Error("runtime was dropped")
	}
	// The panel's per-title source list no longer exists; the fields stay only so
	// the client's MediaDetail type does not break.
	if videos := mediaItemsOf(t, body["videos"]); len(videos) != 0 {
		t.Errorf("videos = %#v, want [] — playback goes through /sources now", body["videos"])
	}
	if downloads := mediaItemsOf(t, body["downloads"]); len(downloads) != 0 {
		t.Errorf("downloads = %#v, want []", body["downloads"])
	}
	cast := mediaItemsOf(t, body["cast"])
	if len(cast) == 0 || cast[0]["name"] != "Oyuncu" {
		t.Errorf("cast = %#v, want the catalogue's entries", body["cast"])
	}
}

// TestScrubDetailPayloadDropsLinkShapedKeys is the same guard at the layer that
// actually enforces it, against a hostile payload rather than a typed one.
//
// The typed response cannot carry a link today, which is exactly why this has to be
// tested directly: the scrub is what stops a field added to catalog.Detail (or to
// Person, or to Episode) in a later change from shipping one. It is two layers —
// a top-level allow-list and a recursive deny-list — and both are exercised.
func TestScrubDetailPayloadDropsLinkShapedKeys(t *testing.T) {
	hostile := map[string]any{
		"id":    "tmdb:movie:1",
		"title": "Başlık",
		// Not on the allow-list: dropped even though it names nothing URL-shaped.
		"internal_notes": "sunucuya özel",
		"upstream_debug": map[string]any{"trace": "x"},
		"seasons": []any{
			map[string]any{
				"season_number": 1,
				"episodes": []any{
					map[string]any{
						"episode_number": 1,
						"name":           "Pilot",
						// Denied at any depth, in every spelling the normaliser knows.
						"link":      "https://cdn.example/e1.mkv",
						"embed_url": "https://cdn.example/embed",
						"EmbedURL":  "https://cdn.example/embed2",
						"stream":    "https://cdn.example/s.m3u8",
						"headers":   map[string]any{"Referer": "https://cdn.example/"},
					},
				},
			},
		},
		"cast": []any{map[string]any{
			"name":     "Oyuncu",
			"homepage": "https://imdb.example/person",
		}},
		// A genre chip's key is NOT link-shaped and must survive: dropping it left
		// the chip without the value any filter acts on.
		"genres": []any{map[string]any{"key": "action", "label_tr": "Aksiyon"}},
	}

	scrubbed := scrubDetailPayload(hostile)
	encoded, err := json.Marshal(scrubbed)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	out := string(encoded)

	for _, forbidden := range []string{
		"cdn.example", "imdb.example", `"link"`, "embed_url", "EmbedURL",
		"internal_notes", "upstream_debug", "headers", `"stream"`, "homepage",
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("the scrubbed payload still contains %q:\n%s", forbidden, out)
		}
	}
	for _, kept := range []string{"Pilot", "Oyuncu", "Aksiyon", `"key":"action"`} {
		if !strings.Contains(out, kept) {
			t.Errorf("the scrub dropped %q, which the page renders:\n%s", kept, out)
		}
	}
}

// TestMediaDetailSeasonsIsNeverNull is the frontend TypeError guard on the detail
// page specifically: the client evaluates `data.seasons.length`.
func TestMediaDetailSeasonsIsNeverNull(t *testing.T) {
	h, fake := newTestHandler(t)
	for _, tc := range []struct {
		name     string
		mediaTyp string
	}{
		{"movie seasons", "movie"},
		{"series seasons", "serie"},
		{"anime seasons", "anime"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := detailFor(1, tc.mediaTyp)
			fake.detailFn = func(ctx context.Context, got catalog.ID) (catalog.Detail, error) {
				// A catalogue that omitted the lists entirely.
				return catalog.Detail{MediaItem: catalog.MediaItem{
					ID: got.String(), Title: "Seasonsuz", Type: got.Type,
				}}, nil
			}
			rec := doGet(h.MediaDetail, "/api/media/"+id.String()+"?type="+tc.mediaTyp,
				withPathValue("mediaID", id.String()))
			statusIs(t, rec, http.StatusOK)
			if !strings.Contains(rec.Body.String(), `"seasons":[]`) {
				t.Errorf("seasons did not serialise as []: %s", rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"cast":[]`) || !strings.Contains(rec.Body.String(), `"crew":[]`) {
				t.Errorf("cast/crew did not serialise as []: %s", rec.Body.String())
			}
		})
	}
}

// TestMediaDetailReportsIsFavoriteForAFavouritedTitle is the heart-button fix: the
// payload had no is_favorite, so the button always started as "add" and the
// subsequent POST was swallowed by a 409 the client could not interpret.
func TestMediaDetailReportsIsFavoriteForAFavouritedTitle(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	favourited := mediaID(1, "movie")
	other := mediaID(2, "movie")
	if _, err := h.DB.Exec("INSERT INTO favorites (user_id, media_id, media_type) VALUES (?, ?, 'movie')",
		user.ID, favourited); err != nil {
		t.Fatal(err)
	}

	rec := doGet(h.MediaDetail, "/api/media/"+favourited+"?type=movie",
		withPathValue("mediaID", favourited), withUser(&user))
	statusIs(t, rec, http.StatusOK)
	if got := decodeMap(t, rec)["is_favorite"]; got != true {
		t.Errorf("is_favorite = %v, want true for a favourited title", got)
	}

	// A different title, and an anonymous visitor, must both get false.
	rec = doGet(h.MediaDetail, "/api/media/"+other+"?type=movie", withPathValue("mediaID", other), withUser(&user))
	if got := decodeMap(t, rec)["is_favorite"]; got != false {
		t.Errorf("is_favorite = %v, want false for a non-favourited title", got)
	}
	rec = doGet(h.MediaDetail, "/api/media/"+favourited+"?type=movie", withPathValue("mediaID", favourited))
	if got := decodeMap(t, rec)["is_favorite"]; got != false {
		t.Errorf("is_favorite = %v for an anonymous visitor, want false", got)
	}
}

// TestMediaDetailRejectsAnInjectedType is the cache-key poisoning guard: the type
// must be one of the three project values, never a client string forwarded into a
// URL or a cache key.
func TestMediaDetailRejectsAnInjectedType(t *testing.T) {
	h, fake := newTestHandler(t)
	id := mediaID(1, "movie")

	for _, bad := range []string{"<script>", "movie/../../admin", "mov ie", "1", "MOVIE;DROP", "tv"} {
		rec := doGet(h.MediaDetail, "/api/media/"+id+"?type="+urlEscape(bad), withPathValue("mediaID", id))
		statusIs(t, rec, http.StatusBadRequest)
	}
	if fake.totalCalls() != 0 {
		t.Error("an invalid type reached the catalogue")
	}
}

// TestMediaDetailAcceptsAnOmittedType keeps the id self-describing: `type` is
// optional now because the id carries its own kind, and a client that omits it must
// not be forced to duplicate what the id already says.
func TestMediaDetailAcceptsAnOmittedType(t *testing.T) {
	h, fake := newTestHandler(t)
	id := mediaID(7, "serie")

	rec := doGet(h.MediaDetail, "/api/media/"+id, withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusOK)

	if len(fake.details) != 1 || fake.details[0].Type != catalog.TypeSerie {
		t.Errorf("detail requests = %v, want one for the serie id", fake.details)
	}
	if got := decodeMap(t, rec)["type"]; got != "serie" {
		t.Errorf("type = %v, want serie from the id", got)
	}
}

// TestMediaDetailRejectsADisagreeingType keeps a client bug visible: asking for a
// series page with a film's id must not silently serve one of the two.
func TestMediaDetailRejectsADisagreeingType(t *testing.T) {
	h, fake := newTestHandler(t)
	id := mediaID(1, "movie")

	rec := doGet(h.MediaDetail, "/api/media/"+id+"?type=serie", withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusBadRequest)
	bodyContains(t, rec, "uyuşmuyor")

	if fake.totalCalls() != 0 {
		t.Error("a mismatched type reached the catalogue")
	}
}

// TestMediaDetailValidatesTheID keeps the endpoint from being probed.
func TestMediaDetailValidatesTheID(t *testing.T) {
	h, fake := newTestHandler(t)

	for _, id := range []string{"0", "-1", "abc", "1.5", "7", "tmdb:tv:603", "tmdb:movie:0603", "tmdb:movie:"} {
		rec := doGet(h.MediaDetail, "/api/media/"+id+"?type=movie", withPathValue("mediaID", id))
		statusIs(t, rec, http.StatusBadRequest)
	}
	if fake.totalCalls() != 0 {
		t.Error("an invalid id reached the catalogue")
	}
}

// TestMediaDetailExplainsALegacyID keeps a migrated favourite answerable in the
// right terms: it is real data with no catalogue counterpart, so 410 with an
// explanation, not a 400 that reads as a client bug.
func TestMediaDetailExplainsALegacyID(t *testing.T) {
	h, fake := newTestHandler(t)

	rec := doGet(h.MediaDetail, "/api/media/legacy:550", withPathValue("mediaID", "legacy:550"))
	statusIs(t, rec, http.StatusGone)
	bodyContains(t, rec, "artık çözümlenemiyor")

	if fake.totalCalls() != 0 {
		t.Error("a legacy id reached the catalogue")
	}
}

// TestMediaDetailReturnsNotFoundForAMissingTitle keeps a deleted title from
// producing a half-populated detail page.
func TestMediaDetailReturnsNotFoundForAMissingTitle(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{}, &catalog.StatusError{StatusCode: http.StatusNotFound, URL: "/movie/999"}
	}

	rec := doGet(h.MediaDetail, "/api/media/tmdb:movie:999?type=movie", withPathValue("mediaID", "tmdb:movie:999"))
	statusIs(t, rec, http.StatusNotFound)
}

// TestMediaDetailReportsACatalogueOutageAsBadGateway keeps a 404 meaning "the
// title does not exist" and nothing else: an upstream 5xx must not tell the user
// their film was deleted.
func TestMediaDetailReportsACatalogueOutageAsBadGateway(t *testing.T) {
	h, fake := newTestHandler(t)
	fake.err = func(string) error {
		return &catalog.StatusError{StatusCode: http.StatusServiceUnavailable, URL: "/movie/1"}
	}

	rec := doGet(h.MediaDetail, "/api/media/tmdb:movie:1", withPathValue("mediaID", "tmdb:movie:1"))
	statusIs(t, rec, http.StatusBadGateway)
}

// TestMediaDetailWarmsTheMetadataCache keeps /similar and the favourites grid able
// to work without upstream right after a detail view.
//
// The warm-up itself is asynchronous — that is the fix for the favourites path
// doing serialised SQLite writes on the request's critical path — so the
// assertion is made after the writer is drained rather than the instant the
// handler returned.
func TestMediaDetailWarmsTheMetadataCache(t *testing.T) {
	h, _ := newTestHandler(t)
	id := mediaID(1, "movie")

	statusIs(t, doGet(h.MediaDetail, "/api/media/"+id+"?type=movie", withPathValue("mediaID", id)), http.StatusOK)
	drainCacheWrites(t, h)

	cached, hit := h.mediaCache().get(t.Context(), id, "movie")
	if !hit {
		t.Fatal("the detail view did not warm the persistent media cache")
	}
	if cached.Title != "Detaylı Başlık" {
		t.Errorf("cached title = %q", cached.Title)
	}
	if len(cached.GenreIDs) == 0 {
		t.Error("cached item has no genre ids; the local genre filter would not work")
	}
	// The cache must never hold a link.
	encoded, _ := json.Marshal(cached)
	if strings.Contains(string(encoded), "cdn.example") {
		t.Errorf("the persistent cache stored a video link: %s", encoded)
	}
}

// TestMediaDetailLogsAPageVisitForAuthenticatedUsersOnly keeps the analytics table
// meaningful: anonymous browsing must not be attributed to a user id.
func TestMediaDetailLogsAPageVisitForAuthenticatedUsersOnly(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)

	first := mediaID(1, "movie")
	statusIs(t, doGet(h.MediaDetail, "/api/media/"+first+"?type=movie",
		withPathValue("mediaID", first), withUser(&user)), http.StatusOK)
	waitForRow(t, h.DB, fmt.Sprintf("SELECT COUNT(*) FROM page_visits WHERE media_id = '%s' AND user_id = %d", first, user.ID), 1)

	second := mediaID(2, "movie")
	statusIs(t, doGet(h.MediaDetail, "/api/media/"+second+"?type=movie",
		withPathValue("mediaID", second)), http.StatusOK)
	time.Sleep(100 * time.Millisecond)
	var anonymous int
	if err := h.DB.Get(&anonymous, "SELECT COUNT(*) FROM page_visits WHERE media_id = ?", second); err != nil {
		t.Fatal(err)
	}
	if anonymous != 0 {
		t.Errorf("an anonymous detail view was logged %d times", anonymous)
	}
}

// TestNonNegativeIndexClampsUnusableInput covers the parse at the request
// boundary, where the error used to be thrown away.
//
// The value is no longer used by any route, but the helper stays because the
// filename helpers and any future index-shaped query share it: "?video_idx=-1"
// once reached a slice with a negative index and panicked inside the request.
func TestNonNegativeIndexClampsUnusableInput(t *testing.T) {
	cases := map[string]int{
		"":     0, // absent
		"0":    0,
		"3":    3,
		"-1":   0, // the panic trigger
		"-999": 0,
		"abc":  0, // Atoi's error used to be discarded
		"1.5":  0, // not an integer
		"1e3":  0, // not an integer
		"0x10": 0, // Atoi is base 10, not Go literal syntax
		" 2":   0, // Atoi does not trim; also unreachable in
		// practice, since query values arrive already URL-decoded
		"+3":                   3, // an explicit sign is a valid index
		"99999999999999999999": 0, // overflows int64
	}
	for raw, want := range cases {
		if got := nonNegativeIndex(raw); got != want {
			t.Errorf("nonNegativeIndex(%q) = %d, want %d", raw, got, want)
		}
	}
}

// TestCreateOrFetchDownloadLogReusesAnOpenSession keeps one viewer from creating
// thousands of rows by looping the playback endpoint (a seek emits many requests).
func TestCreateOrFetchDownloadLogReusesAnOpenSession(t *testing.T) {
	h, _ := newTestHandler(t)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(5, "movie")

	first := h.createOrFetchDownloadLog(user.ID, id, "movie")
	if first == 0 {
		t.Fatal("no download log was created")
	}
	for i := 0; i < 5; i++ {
		if got := h.createOrFetchDownloadLog(user.ID, id, "movie"); got != first {
			t.Fatalf("log id changed from %d to %d; every Range request would insert a new row", first, got)
		}
	}
	// A different media type is a different session.
	if got := h.createOrFetchDownloadLog(user.ID, id, "serie"); got == first {
		t.Error("a different media type reused the same download log")
	}
	var rows int
	if err := h.DB.Get(&rows, "SELECT COUNT(*) FROM download_logs"); err != nil {
		t.Fatal(err)
	}
	if rows != 2 {
		t.Errorf("download_logs rows = %d, want 2", rows)
	}
}

// ---------------------------------------------------------------------------
// Filename sanitisation (handler/stream.go)
// ---------------------------------------------------------------------------

// TestSanitizeFilenameKeepsTurkishCharacters is the most visible regression in the
// whole backend.
//
// The old implementation replaced [^\w\s.\-] with "_", and in Go's regexp \w is
// ASCII-only ([0-9A-Za-z_]) — so "Yıldız: Savaş" became "Y_ld_z_ Sava_". For a
// Turkish-first product that silently destroys the one piece of metadata the user
// actually recognises, and it is impossible to recover afterwards (the file is
// already on disk).
func TestSanitizeFilenameKeepsTurkishCharacters(t *testing.T) {
	tests := map[string]string{
		"Yıldız: Savaş":     "Yıldız_ Savaş",
		"İstanbul Geceleri": "İstanbul Geceleri",
		"Çığlık":            "Çığlık",
		"Köyüm Benim":       "Köyüm Benim",
		"Şeker ve Üzüm":     "Şeker ve Üzüm",
		"Ğüş":               "Ğüş",
		"1. Yari Final":     "1. Yari Final",
		"Movie (1995) [TR]": "Movie (1995) [TR]",
		"A,B&C!D#E":         "A,B&C!D#E", // harmless punctuation is kept
	}
	for in, want := range tests {
		if got := sanitizeFilename(in); got != want {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSanitizeFilenameRemovesPathAndHeaderHazards is the traversal and
// header-injection guard: a "/" in a filename can escape the intended directory in
// any code that later joins the name onto a path, and a quote would terminate the
// quoted-string in Content-Disposition.
func TestSanitizeFilenameRemovesPathAndHeaderHazards(t *testing.T) {
	got := sanitizeFilename(`a/b\c:d*e?f"g<h>i|j`)
	if strings.ContainsAny(got, `/\:*?"<>|`) {
		t.Errorf("sanitizeFilename = %q, want every reserved character replaced", got)
	}
	// Nine reserved characters in, nine underscores out.
	if strings.Count(got, "_") != 9 {
		t.Errorf("sanitizeFilename = %q, want 9 underscores (one per reserved character)", got)
	}

	// C0 controls are dropped entirely; NUL is replaced (it would truncate a C
	// string in any downstream layer that does not understand it).
	ctrl := sanitizeFilename("a\x00b\x01c\x1fd\x7fe")
	if strings.ContainsAny(ctrl, "\x00\x01\x1f\x7f") {
		t.Errorf("sanitizeFilename kept control characters: %q", ctrl)
	}
	if ctrl != "a_bcde" {
		t.Errorf("sanitizeFilename = %q, want a_bcde (NUL -> _, other controls dropped)", ctrl)
	}
}

// TestSanitizeFilenameCannotBecomeADirectoryReference keeps "." and ".." from
// resolving to the current/parent directory.
func TestSanitizeFilenameCannotBecomeADirectoryReference(t *testing.T) {
	for _, in := range []string{".", "..", "...", " .. ", "./.", "a/../..", "  .  "} {
		got := sanitizeFilename(in)
		if got == "." || got == ".." {
			t.Errorf("sanitizeFilename(%q) = %q, which resolves to a directory", in, got)
		}
	}
	if got := sanitizeFilename("  spaced  "); got != "spaced" {
		t.Errorf("sanitizeFilename = %q, want the surrounding space trimmed", got)
	}
}

// TestSanitizeFilenameTruncatesOnARuneBoundary is the UTF-8 integrity guard: a
// byte-wise cut through a multi-byte character produces a replacement character in
// the middle of the name (and a file the OS may refuse to create).
func TestSanitizeFilenameTruncatesOnARuneBoundary(t *testing.T) {
	// 200 two-byte Turkish characters = 400 bytes, well over the 180-byte cap.
	long := strings.Repeat("ş", 200)
	got := sanitizeFilename(long)

	if len(got) > maxFilenameBytes {
		t.Errorf("len = %d, want at most %d", len(got), maxFilenameBytes)
	}
	if len(got) == 0 {
		t.Fatal("the name was truncated to nothing")
	}
	for i, r := range got {
		if r == '�' {
			t.Fatalf("the cut landed inside a rune at index %d: %q", i, got)
		}
	}
	// A cut that lands on a boundary must not leave a trailing space.
	if strings.HasSuffix(got, " ") {
		t.Errorf("the truncated name ends with a space: %q", got)
	}
}

// TestTruncateBytesKeepsValidUTF8 pins the helper directly, including the
// already-short and exactly-at-the-limit cases.
func TestTruncateBytesKeepsValidUTF8(t *testing.T) {
	if got := truncateBytes("abc", 10); got != "abc" {
		t.Errorf("got %q, want the input unchanged", got)
	}
	if got := truncateBytes("abc", 3); got != "abc" {
		t.Errorf("got %q, want the input unchanged at the limit", got)
	}
	for _, s := range []string{strings.Repeat("ş", 40), strings.Repeat("a", 40), "Yıldız: Savaş ve Öfke"} {
		for _, max := range []int{1, 2, 3, 5, 7, 11, 13, 17, 50} {
			got := truncateBytes(s, max)
			if len(got) > max {
				t.Errorf("truncateBytes(len %d, %d) = %d bytes", len(s), max, len(got))
			}
			if strings.ContainsRune(got, '�') {
				t.Errorf("truncateBytes(%q, %d) split a rune: %q", s, max, got)
			}
			if strings.HasSuffix(got, " ") {
				t.Errorf("truncateBytes(%q, %d) left a trailing space: %q", s, max, got)
			}
		}
	}
}

// TestExtractOriginalFilenameRejectsOpaqueNames pins the "meaningful name"
// filter: what the user saves the file as must be the film, never a CDN hash or
// an internal id.
//
// Regression guard: the readability probe searched the *whole* name, extension
// included. Every media extension is at least three letters ("mkv", "mp4", "avi"),
// so `[a-zA-Z]{3,}` always matched it, the random-name rejection never fired for
// a real video file, and "a3f9c2d1e4.mkv" was used verbatim — the user downloaded
// a hash instead of the movie's name. The stem is probed now, and the extension
// is checked separately.
func TestExtractOriginalFilenameRejectsOpaqueNames(t *testing.T) {
	// A genuinely too-short name is rejected by the length check (< 5 bytes).
	if got := extractOriginalFilename("https://cdn.example/x.m"); got != "" {
		t.Errorf("got %q, want an empty name for a 3-character file", got)
	}

	// A readable name is kept.
	if got := extractOriginalFilename("https://cdn.example/Batman%20Begins.mkv"); got != "Batman Begins.mkv" {
		t.Errorf("got %q, want the decoded, sanitised name", got)
	}

	// An opaque hash name is rejected, so the caller falls back to the title.
	for _, raw := range []string{
		"https://cdn.example/a3f9c2d1e4.mkv",
		"https://cdn.example/deadbeef99.mp4",
		"https://cdn.example/9f8e7d6c5b4a3.MP4",
		"https://cdn.example/0123456789.webm",
	} {
		if got := extractOriginalFilename(raw); got != "" {
			t.Errorf("extractOriginalFilename(%q) = %q, want \"\": a hash is not a name", raw, got)
		}
	}

	// A stem with no word at all carries no information either.
	if got := extractOriginalFilename("https://cdn.example/-----.mkv"); got != "" {
		t.Errorf("got %q, want an empty name for a stem with no letters", got)
	}

	// A separator or a space makes a stem a name rather than an identifier, so
	// these are kept: only an unbroken alphanumeric stem with a digit in it (or a
	// stem with no word at all) counts as opaque.
	for raw, want := range map[string]string{
		"https://cdn.example/Spider-Man.No.Way.Home.mkv":     "Spider-Man.No.Way.Home.mkv",
		"https://cdn.example/Alien-3.mkv":                    "Alien-3.mkv",
		"https://cdn.example/Kimya%20Bakan%C4%B1m%C4%B1.mkv": "Kimya Bakanımı.mkv",
		"https://cdn.example/Movie.mkv":                      "Movie.mkv",
		"https://cdn.example/Fast+and+Furious.mkv":           "Fast+and+Furious.mkv",
		"https://cdn.example/C++ The Movie.mp4":              "C++ The Movie.mp4",
		"https://cdn.example/Batman%2BRunner.mkv":            "Batman+Runner.mkv",
		"https://cdn.example/Dune.mkv#t=30":                  "Dune.mkv",
	} {
		if got := extractOriginalFilename(raw); got != want {
			t.Errorf("extractOriginalFilename(%q) = %q, want %q", raw, got, want)
		}
	}

	// An unrecognised extension or malformed escape must not become the filename.
	for _, raw := range []string{
		"https://cdn.example/movie/12345",
		"https://cdn.example/movie/12345?sig=abcdef",
		"https://cdn.example/stream.exe",
		"https://cdn.example/play.txt",
		"https://cdn.example/play.srt",
		"https://cdn.example/%zz-broken.mkv",
		"https://cdn.example/",
		"https://cdn.example/x.mp4",
	} {
		if got := extractOriginalFilename(raw); got != "" {
			t.Errorf("extractOriginalFilename(%q) = %q, want \"\": no recognised media extension", raw, got)
		}
	}

	// A query string must not become part of the name.
	if got := extractOriginalFilename("https://cdn.example/Movie.mkv?token=abcdef"); got != "Movie.mkv" {
		t.Errorf("got %q, want Movie.mkv", got)
	}
	// An upstream name containing a quote must not be able to inject headers.
	if strings.ContainsAny(extractOriginalFilename(`https://cdn.example/a"b.mkv`), `"`) {
		t.Error("a quote survived sanitisation and could terminate the Content-Disposition quoted-string")
	}
}
