package handler

// addon.go resolves one addon catalogue card to a media id.
//
// The card came from a third party and carries the third party's id
// ("tt14173636", "tmdb:1058424", "provider-a:movie:sample-title"). Nothing in the
// home payload resolved it — doing so at shelf-build time is 41 catalogues x 20
// cards of upstream latency per request — so the click is where it happens, and
// this route is that click.
//
// Three things make it more than a lookup:
//
//   - The token is SIGNED. Without a MAC, this route would be a public TMDB proxy
//     with a caller-chosen identity: anyone could hand it an arbitrary external id
//     and an arbitrary type and get a media id back.
//   - The answer is CACHED IN media_aliases, resolved or not. A second click is
//     free, and a permanent miss is not re-attempted on every render.
//   - The negative entry AGES. TMDB adds titles, so "not found" is a fact with a
//     timestamp rather than forever; after 24 hours it is re-resolved.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
)

const (
	// negativeAliasTTL is how long "TMDB has no such title" is believed.
	//
	// Not forever, because TMDB adds titles and a card that could not resolve last
	// month may resolve today. Not zero, because a card nobody can resolve would
	// otherwise spend one /find call on every click of every viewer who tries it.
	negativeAliasTTL = 24 * time.Hour

	// addonResolveTimeout bounds the one upstream call a cache miss costs. It is
	// shorter than the catalogue client's own flight budget because this call is
	// on the request path of a click the viewer is waiting on.
	addonResolveTimeout = 10 * time.Second
)

// imdbID matches an IMDb title id inside an addon's card id. It is anchored on the
// whole string because "tt" followed by digits is what the addon MEANT; a card id
// like "provider-a:movie:sample-title-tt123" would be a coincidence of spelling,
// and resolving it would be a guess.
var imdbID = regexp.MustCompile(`^tt\d{5,}$`)

// externalIDFinder is the one capability this route needs beyond catalog.Catalog.
//
// It is a narrow interface rather than a method on catalog.Catalog for two
// reasons: an external-id lookup is TMDB's /find, which is not something every
// catalogue implementation can do; and widening the big interface would make every
// existing fake and stub implement a method none of them use. The assertion
// happens once, in resolveExternally, and its failure is an ERROR rather than a
// silent "unresolved": a build whose catalogue client cannot do this must not look
// like TMDB having no such title.
type externalIDFinder interface {
	FindByExternalID(ctx context.Context, source, externalID string) ([]catalog.ID, error)
}

// errNoExternalIDLookup is returned when the catalogue client cannot map an
// external id. It is a wiring error, not a card problem.
var errNoExternalIDLookup = errors.New("handler: catalogue client cannot resolve external ids")

// AddonTarget is what GET /api/addons/{token} answers on success.
type AddonTarget struct {
	MediaID string `json:"media_id"`
	Type    string `json:"type"`
	Title   string `json:"title,omitempty"`
	// Live is true for a live-TV channel card. It has no media_id: the page plays
	// it from /api/addons/{token}/sources instead of opening a TMDB detail page.
	Live bool `json:"live,omitempty"`
}

// Addon resolves one signed card token to a media id.
//
// Auth is optional: a visitor who is not logged in reaches this route from a home
// card click, exactly like the detail page it leads to. That is why the token is
// signed and why the route is behind the search bucket — it costs one TMDB call
// per uncached card, which is the same amplification shape as a search.
func (h *Handler) Addon(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	payload, err := auth.VerifyAddonToken(h.jwtSecret(), token)
	if err != nil {
		// One message for malformed and forged alike, and never an echo of the
		// token: distinguishing them is a signing oracle.
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidCardLink, "Kart bağlantısı geçersiz")
		return
	}

	if payload.Live {
		// A live channel is an ANSWER, not a lookup: there is nothing to resolve and
		// nothing to cache, and sending it through TMDB would at best 404 it and at
		// worst match an unrelated title by name.
		httputil.JSON(w, http.StatusOK, AddonTarget{
			Type:  payload.Type,
			Title: payload.Title,
			Live:  true,
		})
		return
	}

	target, resolved, err := h.resolveAddonCard(r.Context(), payload)
	if err != nil {
		slog.Warn("addon resolve failed", "catalog", payload.CatalogID, "err", err)
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeCatalogTimeout, "Katalog şu anda yanıt vermiyor")
		return
	}
	if !resolved {
		// A permanent-looking miss that is really a timed one. The code lets the page
		// say "TMDB'de bulunamadı" instead of rendering a blank screen or bouncing to
		// the home page, which is what a card that goes nowhere must never do.
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeAddonUnresolved, "Bu başlık TMDB'de bulunamadı")
		return
	}

	httputil.JSON(w, http.StatusOK, AddonTarget{
		MediaID: target.String(),
		Type:    string(target.Type),
	})
}

// jwtSecret is the signing key, empty when the handler has no config.
//
// Both directions of auth refuse an empty secret, so a Handler built without one
// answers 400 rather than minting tokens every client could forge.
func (h *Handler) jwtSecret() string {
	if h.Config == nil {
		return ""
	}
	return h.Config.JWTSecret
}

// resolveAddonCard answers the media id for one card, reading and writing
// media_aliases around the upstream step.
//
// The second result is false for "TMDB has no such title", which is an ANSWER, not
// an error: it is cached, it is reported as addon_unresolved, and only a database
// or transport failure reaches the error return.
func (h *Handler) resolveAddonCard(ctx context.Context, card auth.AddonCardPayload) (catalog.ID, bool, error) {
	if h.Catalog == nil {
		return catalog.ID{}, false, errors.New("handler: no catalogue client")
	}

	// 1. The alias table, where the AGE decides what an empty media_id means.
	if id, hit, err := h.lookupAlias(ctx, card.ID); err != nil {
		return catalog.ID{}, false, err
	} else if hit {
		return id, id.TMDBID > 0, nil
	}

	// 2. The three-step resolution order. It is the order because the first two
	// steps are free and the third costs an upstream call; `idPrefixes` is a hint
	// and never the rule (some addons declare ["tt"] and still ship moviedb_id on
	// every card).
	target, found, err := h.resolveExternally(ctx, card)
	if err != nil {
		// A transport failure is NOT cached: it says nothing about whether TMDB has
		// the title, and caching it would turn one bad minute into a day of misses.
		return catalog.ID{}, false, err
	}

	// 3. Written either way, with resolved_at = now. An unresolved card is cached
	// for negativeAliasTTL and answered addon_unresolved; see the file comment.
	if err := h.storeAlias(ctx, card.ID, target, found); err != nil {
		// The answer is still good for this request; a failed write costs one repeated
		// lookup, not a failed click.
		slog.Warn("addon alias write failed", "err", err)
	}
	return target, found, nil
}

// lookupAlias reads media_aliases, applying the two rules the age encodes.
//
//   - a non-empty media_id is returned at ANY age. A resolved alias does not
//     expire: a card that maps to tmdb:movie:603 maps there forever, and TMDB ids
//     are stable. Only the catalogue's own existence can change, and that is the
//     home cache's fingerprint, not this table's problem.
//   - an empty media_id within negativeAliasTTL is a live negative entry.
//   - an empty media_id older than that is a MISS: the resolve runs again.
//
// resolved_at is read through datetime() on the SQL side, like every other
// timestamp in this codebase. The column is written by Go in dbTimeLayout and may
// also carry SQLite's CURRENT_TIMESTAMP default, and comparing those two as text
// is off by the offset — five hours of "still fresh" east of UTC.
func (h *Handler) lookupAlias(ctx context.Context, externalID string) (catalog.ID, bool, error) {
	if h.DB == nil {
		return catalog.ID{}, false, nil
	}

	var row struct {
		MediaID string `db:"media_id"`
		// AgeSeconds rather than a timestamp: SQLite's datetime() normalises the
		// offset, and the difference is what the rule is actually about. A driver that
		// scanned a time.Time would reintroduce the parsing this avoids.
		AgeSeconds float64 `db:"age_seconds"`
	}
	err := h.DB.GetContext(ctx, &row,
		`SELECT media_id,
		        (julianday('now') - julianday(datetime(resolved_at))) * 86400.0 AS age_seconds
		   FROM media_aliases WHERE external_id = ?`, externalID)
	if errors.Is(err, sql.ErrNoRows) {
		// Never looked. Not an error: the resolve path runs.
		return catalog.ID{}, false, nil
	}
	if err != nil {
		return catalog.ID{}, false, err
	}

	if id, ok := catalog.ParseID(row.MediaID); ok {
		// A stored id that no longer parses is treated as a miss rather than an
		// error: the resolve path can produce a good one, and failing the click over
		// a corrupt row helps nobody.
		return id, true, nil
	}
	if strings.TrimSpace(row.MediaID) == "" && row.AgeSeconds < negativeAliasTTL.Seconds() {
		// An empty media_id with a fresh timestamp. The caller turns this into
		// addon_unresolved without an upstream call.
		return catalog.ID{}, true, nil
	}
	return catalog.ID{}, false, nil
}

// resolveExternally runs the three-step order.
func (h *Handler) resolveExternally(ctx context.Context, card auth.AddonCardPayload) (catalog.ID, bool, error) {
	cardType, typeOK := catalog.ParseMediaType(card.Type)

	// Step 1: a `tmdb:` id inside the card id; reading it costs nothing.
	if num, ok := tmdbIDFromCardID(card.ID); ok {
		return catalog.ID{Type: pickType(cardType, typeOK), TMDBID: num}, true, nil
	}

	// Step 2: the moviedb_id the card carried, avoiding /find entirely.
	if num, ok := parsePositiveInt(card.MoviedbID); ok {
		return catalog.ID{Type: pickType(cardType, typeOK), TMDBID: num}, true, nil
	}

	// Step 3: an `tt` id, through /find.
	if imdbID.MatchString(card.ID) {
		finder, ok := h.Catalog.(externalIDFinder)
		if !ok {
			return catalog.ID{}, false, errNoExternalIDLookup
		}
		findCtx, cancel := context.WithTimeout(ctx, addonResolveTimeout)
		defer cancel()
		candidates, err := finder.FindByExternalID(findCtx, "imdb_id", card.ID)
		if err != nil {
			return catalog.ID{}, false, err
		}
		if len(candidates) == 0 {
			return catalog.ID{}, false, nil
		}
		chosen, ok := pickCandidate(cardType, typeOK, candidates)
		if !ok {
			// TMDB knows the id but only as a kind this catalogue cannot be. That is an
			// unresolved card, not an error: the card's own type is the authority, and a
			// film card must not open a series page.
			return catalog.ID{}, false, nil
		}
		return chosen, true, nil
	}

	// Step 4: bundle catalogues carry provider-native ids like
	// "provider-a:movie:..." with no TMDB or IMDb id. Resolve them via
	// TMDB Search using the signed title and optional release year.
	title := strings.TrimSpace(card.Title)
	if title == "" {
		return catalog.ID{}, false, nil
	}
	searchType := pickType(cardType, typeOK)
	if searchType == catalog.TypeAnime {
		searchType = catalog.TypeSerie
	}
	searchCtx, cancel := context.WithTimeout(ctx, addonResolveTimeout)
	defer cancel()
	page, err := h.Catalog.Search(searchCtx, title, searchType, 1)
	if err != nil {
		return catalog.ID{}, false, err
	}
	chosen, ok := pickSearchMatch(page.Items, title, strings.TrimSpace(card.Year))
	if !ok {
		return catalog.ID{}, false, nil
	}
	return chosen, true, nil
}

// pickSearchMatch selects the best TMDB search result for a bundle catalogue card.
// An exact year match (or ±1 year) wins over an unverified top hit.
func pickSearchMatch(items []catalog.MediaItem, title, year string) (catalog.ID, bool) {
	if len(items) == 0 {
		return catalog.ID{}, false
	}
	wantYear := yearInt(year)
	if wantYear > 0 {
		for _, item := range items {
			if yearInt(item.Year) == wantYear {
				if id, ok := catalog.ParseID(item.ID); ok {
					return id, true
				}
			}
		}
		for _, item := range items {
			y := yearInt(item.Year)
			if y > 0 && (y == wantYear-1 || y == wantYear+1) {
				if id, ok := catalog.ParseID(item.ID); ok {
					return id, true
				}
			}
		}
	}
	wantLower := strings.ToLower(strings.TrimSpace(title))
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item.Title), wantLower) ||
			strings.EqualFold(strings.TrimSpace(item.OriginalTitle), wantLower) {
			if id, ok := catalog.ParseID(item.ID); ok {
				return id, true
			}
		}
	}
	if id, ok := catalog.ParseID(items[0].ID); ok {
		return id, true
	}
	return catalog.ID{}, false
}

// pickType decides the media type for a direct id that did not need /find.
//
// The catalogue's type wins whenever it is a known one: it is what the shelf
// decided when it built the row, and it is the only thing here that knows whether
// a TV id is a series or an anime. A card whose token carried an unknown type is
// treated as a film only because there is nothing else to say — and the store of
// that decision is the token, not this function.
func pickType(cardType catalog.MediaType, ok bool) catalog.MediaType {
	if ok {
		return cardType
	}
	// No usable type on the token. Prefer a film: a `tmdb:` id or a moviedb_id with
	// no kind is overwhelmingly a film, and TMDB numbers films and series in
	// separate spaces, so a wrong guess here resolves to a real but unrelated title
	// only if the id happens to exist in both — which the /find path rules out by
	// carrying the kind in each candidate.
	return catalog.TypeMovie
}

// pickCandidate applies the catalogue's type as the arbiter.
func pickCandidate(cardType catalog.MediaType, typeOK bool, candidates []catalog.ID) (catalog.ID, bool) {
	if !typeOK {
		// No usable type: take the first film, else the first candidate. Deterministic,
		// and it cannot produce tmdb:series:… because the candidates are already typed.
		for _, c := range candidates {
			if c.Type == catalog.TypeMovie {
				return c, true
			}
		}
		return candidates[0], true
	}

	// An anime catalogue comes from TMDB's TV data, so its cards resolve to a
	// series id and the "anime" kind is carried by the detail route's own type
	// parameter — but the media id itself must stay "tmdb:serie:<n>", because
	// catalog.ParseID has no "anime" id and ParseID of a made-up spelling returns
	// false, which would orphan a favourite.
	want := cardType
	if want == catalog.TypeAnime {
		want = catalog.TypeSerie
	}
	for _, c := range candidates {
		if c.Type == want {
			return c, true
		}
	}
	return catalog.ID{}, false
}

// tmdbIDFromCardID reads a "tmdb:<n>" or "tmdb:<type>:<n>" card id.
//
// Both spellings are in the wild: some addons answer "tmdb:1058424" (a number
// with no kind), and others answer the full "tmdb:movie:603". Anything else —
// including "provider-a:movie:sample-title" — is not this shape and falls through
// to the next step.
func tmdbIDFromCardID(cardID string) (int, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(cardID), "tmdb:")
	if !ok {
		return 0, false
	}
	if i := strings.LastIndexByte(rest, ':'); i >= 0 {
		rest = rest[i+1:]
	}
	return parsePositiveInt(rest)
}

// parsePositiveInt parses a bare decimal id, rejecting the two spellings
// catalog.ParseID rejects for the same reasons: a leading "+" and a leading zero
// would each make a second string name one title.
func parsePositiveInt(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 12 {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	if len(raw) > 1 && raw[0] == '0' {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// storeAlias writes the answer, resolved or not.
//
// resolved_at is written by THIS process in dbTimeLayout rather than left to the
// column default, for the reason store.go's file comment gives: the reader
// compares it with datetime(), and one writer's format is easier to be sure of
// than two.
func (h *Handler) storeAlias(ctx context.Context, externalID string, id catalog.ID, resolved bool) error {
	if h.DB == nil {
		return nil
	}
	mediaID := ""
	if resolved {
		mediaID = id.String()
	}
	_, err := h.DB.ExecContext(ctx,
		`INSERT INTO media_aliases (external_id, media_id, resolved_at) VALUES (?, ?, ?)
		 ON CONFLICT(external_id) DO UPDATE SET
		   media_id = excluded.media_id,
		   resolved_at = excluded.resolved_at`,
		externalID, mediaID, time.Now().UTC().Format("2006-01-02 15:04:05.000000000"))
	return err
}
