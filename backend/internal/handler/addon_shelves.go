package handler

// addon_shelves.go is the addon half of the home page: the shelves a Stremio
// catalogue produces, beside the nine TMDB sections.
//
// Two things here are load-bearing and neither is obvious from the payload:
//
//   - Resolution does NOT happen at shelf-build time. An IMDb-keyed card carries
//     "tt14173636", not a TMDB id, and mapping every card of every catalogue
//     through /find is 41 catalogues x 20 cards of upstream latency per home
//     request. Each card instead carries a signed token naming what the addon
//     said, and the click resolves it (see handler/addon.go).
//   - A failing addon shelf is a MISSING ROW, not a failed page. The home page
//     already has nine sections and an 8-second budget; an addon that hangs or
//     500s must cost its own row and nothing else.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"geekmovievault/internal/auth"
	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/manifests"
)

const (
	// addonShelvesBudget is the sub-budget for ALL addon shelves inside Home's
	// homeBudget. Six seconds of eight: the nine TMDB sections are what the page
	// is mostly made of, and an addon that has not answered by then is a row the
	// viewer loses rather than a page they do not get.
	addonShelvesBudget = 6 * time.Second

	// addonShelfTTL is how long one catalogue's cards are reused. Ten minutes is
	// deliberately COARSER than the home cache rather than derived from it: the
	// home payload is re-assembled per request from individually cached sections,
	// while this holds whole upstream documents that change on the addon's own
	// schedule. See addonShelvesCache.
	//
	// Past it the old cards are still served while one fetch replaces them, up to
	// addonShelfMaxStale: a viewer must not wait for somebody else's slow server.
	addonShelfTTL      = 10 * time.Minute
	addonShelfMaxStale = 24 * time.Hour

	// addonFetchBudget bounds one catalogue fetch. It is longer than a request waits, so
	// a slow addon misses one page and is there on the next.
	addonFetchBudget = 20 * time.Second

	// addonRetryPause is how long a catalogue that failed is left alone. Without it an
	// addon that hangs costs every home request the whole addonShelvesBudget.
	addonRetryPause = time.Minute

	// addonShelfCards is how many cards one shelf renders. It is what the addon is
	// asked for, so it also bounds the work; a catalogue that ignores `limit` may
	// answer more and the shelf truncates.
	addonShelfCards = 20

	// catalogsPerHomeShelf is how many addon shelves one home response carries.
	//
	// Six: enough to show new releases, popular movies/series, anime, and live
	// channels side by side while bounding concurrent upstream fetches inside
	// addonShelvesBudget.
	catalogsPerHomeShelf = 6
)

// AddonCard is one card on a home shelf, as the browser sees it.
//
// It is deliberately NOT catalog.MediaItem. The id it carries is the ADDON's, and
// the browser must be able to render and click the card before any TMDB lookup
// exists. Making it a MediaItem would mean inventing a media id for a card that
// has none — and the invented id would then be handed to /media/{id}, which is
// exactly how a tile that goes nowhere gets shipped.
type AddonCard struct {
	// Token is opaque and safe to put in a URL. It is the only thing that survives
	// the click, so it carries what the resolution step needs; see
	// auth.AddonCardPayload and handler/addon.go.
	Token  string  `json:"token"`
	Title  string  `json:"title"`
	Poster string  `json:"poster"`
	Year   string  `json:"year"`
	Type   string  `json:"type"`
	Source string  `json:"source"`
	Rating float64 `json:"rating"`
}

// AddonShelf is one row of addon cards.
type AddonShelf struct {
	Key      string      `json:"key"`
	Title    string      `json:"title"`
	Subtitle string      `json:"subtitle"`
	Source   string      `json:"source"`
	Type     string      `json:"type"`
	Items    []AddonCard `json:"items"`
}

// AddonCatalogMeta describes one enabled addon catalogue available for
// on-demand browsing (e.g. genre/theme catalogues on the Home page).
type AddonCatalogMeta struct {
	Key           string `json:"key"`
	ManifestID    string `json:"manifest_id"`
	ManifestLabel string `json:"manifest_label"`
	CatalogID     string `json:"catalog_id"`
	Type          string `json:"type"`
	Name          string `json:"name"`
	Via           string `json:"via"`
}

// AddonCatalogOut is the response of GET /api/media/addon/catalog.
type AddonCatalogOut struct {
	Shelf   AddonShelf `json:"shelf"`
	Page    int        `json:"page"`
	HasNext bool       `json:"has_next"`
	Total   int        `json:"total"`
}

// addonShelfState is one catalogue's cached cards.
type addonShelfState struct {
	shelf     AddonShelf
	fetchedAt time.Time // zero until the catalogue has answered once
	retryAt   time.Time // after a failure: when to ask again
}

// addonShelvesCache holds the cards of each addon shelf.
//
// It is separate from homeCache and NOT merged into it. The two have different
// shapes of staleness: homeCache holds the nine TMDB sections the page is rebuilt
// from every request, while this holds whole upstream documents that change on
// the addon's schedule. Folding a ten-minute source into an eight-second assembly
// would either pin a stale shelf for the home TTL or force a home rebuild every
// ten minutes for nothing.
type addonShelvesCache struct {
	mu      sync.Mutex
	entries map[string]*addonShelfState
	// fingerprint is the manifest+catalogue set these entries were built from. A
	// change means the operator edited the panel, and every entry is dropped: a
	// shelf whose catalogue was disabled must disappear on the NEXT REQUEST, not
	// after a process restart.
	fingerprint string
	// flights joins requests that need the same catalogue at the same time.
	flights singleflight.Group
}

// addonShelves returns the shelf cache, creating it on first use.
//
// The same lazy pattern as home() and genres(): cmd/server builds the Handler with
// a composite literal, so an unexported field cannot be initialised there.
func (h *Handler) addonShelves(ctx context.Context) *addonShelvesCache {
	h.addonMu.Lock()
	defer h.addonMu.Unlock()
	if h.addonState == nil {
		h.addonState = make(map[string]*addonShelvesCache)
	}
	lang := catalog.LanguageOf(ctx)
	if h.addonState[lang] == nil {
		h.addonState[lang] = &addonShelvesCache{entries: make(map[string]*addonShelfState)}
	}
	return h.addonState[lang]
}

// clearAddonShelves drops every cached addon shelf and failure pause across all
// languages so operator manifest or catalog changes appear on the next request.
func (h *Handler) clearAddonShelves() {
	h.addonMu.Lock()
	h.addonState = nil
	h.addonMu.Unlock()
}

// CatalogFetcher is the one method the shelf builder needs from the catalogue
// client.
//
// An interface rather than the concrete *manifests.CatalogClient for the same
// reason the handler codes against catalog.Catalog and provider.Sources: a test
// must not need the network to prove that a shelf was fetched, skipped or cached.
// It is narrow on purpose — Fetch and nothing else — so the handler cannot reach
// the client's HTTP internals.
type CatalogFetcher interface {
	Fetch(ctx context.Context, q manifests.CatalogQuery) ([]manifests.CatalogCard, error)
}

// addonCatalog is one enabled catalogue together with everything a fetch needs,
// resolved once so the shelf builder does not re-read the store per shelf.
type addonCatalog struct {
	Row  manifests.CatalogRow
	Base string // the manifest's root, from manifests.BaseURL
	// ManifestID and SortOrder are the owning manifest's. SortOrder is the
	// operator's ordering intent, which is what decides which four catalogues are
	// shown when more than four are enabled.
	ManifestID    string
	ManifestLabel string
	SortOrder     int
}

// cacheKey is this catalogue's identity in the cache.
func (c addonCatalog) cacheKey() string {
	return c.ManifestID + "\x00" + c.Row.CatalogID + "\x00" + c.Row.Type
}

// shelfKey is the public key of the shelf, "addon:<manifest id>:<catalog id>".
func (c addonCatalog) shelfKey() string {
	return "addon:" + c.ManifestID + ":" + c.Row.CatalogID
}

// providerKey is the sidecar key that can answer this catalogue: the namespaced
// "<manifest_id>-<provider_id>" of the scraper that declared it. Empty for an
// http catalogue, which the manifest's own root route serves.
func (c addonCatalog) providerKey() string {
	if c.Row.Via != "bundle" || strings.TrimSpace(c.Row.Owner) == "" {
		return ""
	}
	return c.ManifestID + "-" + c.Row.Owner
}

// addonRead is what reading the panel told us, before anything is fetched.
type addonRead struct {
	// fingerprint names the enabled manifest+catalogue set. It is the cache
	// generation: a disabled manifest or catalogue changes it, which drops every
	// cached shelf.
	fingerprint string
	catalogs    []addonCatalog
	failed      []string
}

// enabledAddonCatalogs reads every enabled catalogue of every enabled manifest.
//
// A manifest or catalogue the store cannot read is reported in failed rather than
// failing the home page: the nine TMDB sections do not depend on any of this, and
// a SQLite read error here must not turn the whole front page into an error.
func (h *Handler) enabledAddonCatalogs(ctx context.Context) addonRead {
	if h.Manifests == nil {
		// No manifest service in this build, or a test that did not wire one. Not an
		// error: the payload simply has no addon shelves.
		return addonRead{}
	}
	entries, err := h.Manifests.List(ctx)
	if err != nil {
		slog.Warn("addon shelves: list manifests", "err", err)
		return addonRead{failed: []string{"addon:manifests"}}
	}

	disabled, err := h.Manifests.DisabledProviderKeys(ctx)
	if err != nil {
		slog.Warn("addon shelves: list disabled providers", "err", err)
	}

	var out addonRead
	// The fingerprint is built from the ENABLED manifests and their ENABLED
	// catalogues and nothing else, so it names exactly the set a shelf can come
	// from. The base URL is part of it too: an operator who edits a manifest's
	// address has a different addon behind it.
	var print strings.Builder

	for _, entry := range entries {
		if !entry.Enabled {
			continue
		}
		rows, err := h.Manifests.ListCatalogs(ctx, entry.ID)
		if err != nil {
			slog.Warn("addon shelves: list catalogs", "manifest", entry.ID, "err", err)
			out.failed = append(out.failed, "addon:manifest-"+entry.ID)
			continue
		}

		print.WriteString(entry.ID)
		print.WriteByte(' ')
		print.WriteString(entry.URL)
		print.WriteByte('\n')

		base, baseErr := manifests.BaseURL(entry.URL)
		for _, row := range rows {
			// A bundle catalogue answers through its owner, and every card of one that is
			// switched off leads nowhere.
			if !row.Enabled || disabled[addonCatalog{Row: row, ManifestID: entry.ID}.providerKey()] {
				continue
			}
			print.WriteString("  ")
			print.WriteString(row.CatalogID)
			print.WriteByte('/')
			print.WriteString(row.Type)
			print.WriteByte('/')
			print.WriteString(row.Via)
			print.WriteByte('/')
			print.WriteString(row.Owner)
			print.WriteByte('/')
			print.WriteString(strconv.Itoa(row.HomeOrder))

			if baseErr != nil {
				// A manifest URL that cannot be turned into a base has no fetchable
				// catalogues. The panel already reports it through last_error; the
				// home page just skips it.
				continue
			}
			if row.Via == "bundle" && strings.TrimSpace(row.Owner) == "" {
				// A bundle catalogue with no recorded owner cannot be fetched: the
				// sidecar is keyed by the scraper. Rows parsed before migration 008 are
				// exactly this, and the next sync fills them in. Reported so the gap is
				// visible instead of looking like an empty shelf.
				out.failed = append(out.failed, "addon:"+row.CatalogID)
				continue
			}
			out.catalogs = append(out.catalogs, addonCatalog{
				Row:           row,
				Base:          base,
				ManifestID:    entry.ID,
				ManifestLabel: strings.TrimSpace(entry.Label),
				SortOrder:     entry.SortOrder,
			})
		}
	}
	if print.Len() > 0 {
		sum := sha256.Sum256([]byte(print.String()))
		out.fingerprint = hex.EncodeToString(sum[:8])
	}
	// Catalogues with an explicit home_order (>0) sort first globally across all
	// manifests; the rest preserve manifest sort_order and each manifest's own
	// declared catalog order.
	sort.SliceStable(out.catalogs, func(i, j int) bool {
		a, b := out.catalogs[i], out.catalogs[j]
		aPin, bPin := a.Row.HomeOrder > 0, b.Row.HomeOrder > 0
		if aPin != bPin {
			return aPin
		}
		if aPin && a.Row.HomeOrder != b.Row.HomeOrder {
			return a.Row.HomeOrder < b.Row.HomeOrder
		}
		if a.SortOrder != b.SortOrder {
			return a.SortOrder < b.SortOrder
		}
		return a.ManifestID < b.ManifestID
	})
	return out
}

// buildAddonShelves returns the initial addon shelves for one home request, the
// full list of enabled addon catalogues for on-demand browsing, plus the
// failures and upstream cost of producing them.
func (h *Handler) buildAddonShelves(ctx context.Context) (shelves []AddonShelf, catalogs []AddonCatalogMeta, failed []string, calls int, ms int64) {
	if h.CatalogClient == nil && h.BundleClient == nil {
		return nil, nil, nil, 0, 0
	}

	read := h.enabledAddonCatalogs(ctx)
	failed = append(failed, read.failed...)
	if len(read.catalogs) == 0 {
		return nil, nil, failed, 0, 0
	}

	catalogs = make([]AddonCatalogMeta, 0, len(read.catalogs))
	for _, c := range read.catalogs {
		catalogs = append(catalogs, AddonCatalogMeta{
			Key:           c.shelfKey(),
			ManifestID:    c.ManifestID,
			ManifestLabel: c.ManifestLabel,
			CatalogID:     c.Row.CatalogID,
			Type:          c.Row.Type,
			Name:          addonShelfTitle(c),
			Via:           c.Row.Via,
		})
	}

	featured := read.catalogs
	if len(featured) > catalogsPerHomeShelf {
		featured = featured[:catalogsPerHomeShelf]
	}

	// The sub-budget is derived from the caller's context, so the home deadline
	// still wins when it is the nearer of the two: an addon shelf can never extend
	// homeBudget.
	shelfCtx, cancel := context.WithTimeout(ctx, addonShelvesBudget)
	defer cancel()

	results := make([]AddonShelf, len(featured))
	ok := make([]bool, len(featured))

	var m sync.Mutex
	var wg sync.WaitGroup
	for i := range featured {
		i := i
		target := featured[i]
		wg.Add(1)
		go func() {
			defer wg.Done()

			started := time.Now()
			shelf, waited, err := h.loadAddonShelf(shelfCtx, read.fingerprint, target, false)
			if waited {
				m.Lock()
				calls++
				ms += time.Since(started).Milliseconds()
				m.Unlock()
			}
			// An empty shelf is dropped, exactly like a shelves[] row with no items.
			if err != nil || len(shelf.Items) == 0 {
				return
			}
			results[i] = truncateAddonShelf(shelf, addonShelfCards)
			ok[i] = true
		}()
	}
	wg.Wait()

	for i, target := range featured {
		if ok[i] {
			shelves = append(shelves, results[i])
			continue
		}
		failed = append(failed, "addon:"+target.Row.CatalogID)
	}
	return shelves, catalogs, failed, calls, ms
}

var errAddonShelfPaused = errors.New("the catalogue failed a moment ago")

// loadAddonShelf returns one catalogue's cards.
//
// Whatever is cached is returned at once, and refreshed behind the request when it is
// past its TTL. Only a catalogue with nothing cached makes the caller wait, until ctx
// ends; waited reports that. retry asks again even right after a failure, for a viewer
// who opened this one catalogue.
func (h *Handler) loadAddonShelf(ctx context.Context, fingerprint string, target addonCatalog, retry bool) (shelf AddonShelf, waited bool, err error) {
	cache := h.addonShelves(ctx)
	shelf, have, due := cache.lookup(fingerprint, target, time.Now())
	if !due && (have || !retry) {
		if !have {
			return AddonShelf{}, false, errAddonShelfPaused
		}
		return shelf, false, nil
	}

	// Detached from the request: the answer serves the next viewers too.
	base := h.SyncBase
	if base == nil {
		base = context.Background()
	}
	base = catalog.WithLanguage(base, catalog.LanguageOf(ctx))
	flight := cache.flights.DoChan(fingerprint+"\x00"+target.cacheKey(), func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(base, addonFetchBudget)
		defer cancel()
		started := time.Now()
		cards, err := h.catalogClient().Fetch(fetchCtx, manifests.CatalogQuery{
			Catalog:     target.Row,
			BaseURL:     target.Base,
			Limit:       addonShelfCards,
			ProviderKey: target.providerKey(),
		})
		if err != nil {
			slog.Warn("addon shelf failed",
				"catalog", target.Row.CatalogID, "manifest", target.ManifestID,
				"err", err, "duration_ms", time.Since(started).Milliseconds())
			cache.fail(fingerprint, target, time.Now())
			return AddonShelf{}, err
		}
		full := h.addonShelfFrom(target, cards, 100)
		// Cached even when empty: "this catalogue has nothing right now" is an
		// answer, and re-asking on every request is how a slow addon gets hammered.
		cache.put(fingerprint, target, full, time.Now())
		return full, nil
	})
	if have {
		return shelf, false, nil
	}
	select {
	case res := <-flight:
		return res.Val.(AddonShelf), true, res.Err
	case <-ctx.Done():
		// The next requests skip this row instead of waiting as long; the fetch goes on
		// and clears the mark if it still answers. A viewer who left proves nothing.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cache.fail(fingerprint, target, time.Now())
		}
		return AddonShelf{}, true, ctx.Err()
	}
}

func truncateAddonShelf(shelf AddonShelf, limit int) AddonShelf {
	if limit <= 0 || len(shelf.Items) <= limit {
		return shelf
	}
	cp := shelf
	cp.Items = shelf.Items[:limit]
	return cp
}

// AddonCatalog handles GET /api/media/addon/catalog — fetches a single enabled
// addon catalogue on demand (used by the Home page genre/theme catalogue picker).
func (h *Handler) AddonCatalog(w http.ResponseWriter, r *http.Request) {
	if h.CatalogClient == nil && h.BundleClient == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeCatalogNotConfigured, "Katalog servisi yapılandırılmamış")
		return
	}
	manifestID := strings.TrimSpace(r.URL.Query().Get("manifest_id"))
	catalogID := strings.TrimSpace(r.URL.Query().Get("catalog_id"))
	mediaType := strings.TrimSpace(r.URL.Query().Get("type"))
	page := parseIntParam(r, "page", 1)
	if page < 1 {
		page = 1
	}
	const pageSize = 24

	read := h.enabledAddonCatalogs(r.Context())
	var target addonCatalog
	found := false
	for _, c := range read.catalogs {
		if c.ManifestID == manifestID && c.Row.CatalogID == catalogID && (mediaType == "" || c.Row.Type == mediaType) {
			target = c
			found = true
			break
		}
	}
	if !found {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeCatalogNotFound, "Katalog bulunamadı")
		return
	}

	loadCtx, cancelLoad := context.WithTimeout(r.Context(), addonShelvesBudget)
	defer cancelLoad()
	fullShelf, _, err := h.loadAddonShelf(loadCtx, read.fingerprint, target, true)
	if err != nil {
		httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeCatalogTimeout, "Katalog şu anda yanıt vermiyor")
		return
	}

	total := len(fullShelf.Items)
	start := (page - 1) * pageSize
	var pageItems []AddonCard
	hasNext := false
	if start < total {
		end := start + pageSize
		if end > total {
			end = total
		}
		pageItems = fullShelf.Items[start:end]
		hasNext = end < total
	} else if page > 1 && total > 0 && target.Row.Via != "bundle" {
		// Dynamic Stremio addons that return one page at a time support skip=.
		ctx, cancel := context.WithTimeout(r.Context(), addonShelvesBudget)
		defer cancel()
		cards, err := h.catalogClient().Fetch(ctx, manifests.CatalogQuery{
			Catalog:     target.Row,
			BaseURL:     target.Base,
			Skip:        start,
			Limit:       pageSize,
			ProviderKey: target.providerKey(),
		})
		if err == nil && len(cards) > 0 {
			paged := h.addonShelfFrom(target, cards, pageSize)
			pageItems = paged.Items
			hasNext = len(cards) >= pageSize
			total = start + len(pageItems)
		}
	}
	if pageItems == nil {
		pageItems = []AddonCard{}
	}
	outShelf := fullShelf
	outShelf.Items = pageItems

	httputil.JSON(w, http.StatusOK, AddonCatalogOut{
		Shelf:   outShelf,
		Page:    page,
		HasNext: hasNext,
		Total:   total,
	})
}

// addonShelfFrom maps one catalogue's cards onto a shelf.
func (h *Handler) addonShelfFrom(target addonCatalog, cards []manifests.CatalogCard, maxCards int) AddonShelf {
	if maxCards <= 0 {
		maxCards = addonShelfCards
	}
	items := make([]AddonCard, 0, len(cards))
	for _, card := range cards {
		if len(items) == maxCards {
			break
		}
		payload := auth.AddonCardPayload{
			CatalogID: target.Row.CatalogID,
			Type:      card.Type,
			ID:        card.ID,
			MoviedbID: card.MoviedbID,
			Title:     card.Title,
			Year:      card.Year,
		}
		if key := target.providerKey(); key != "" && isLiveCardID(card.ID) {
			payload.Live = true
			payload.Provider = key
		}
		token, err := auth.SignAddonToken(h.jwtSecret(), payload)
		if err != nil {
			// The signer refuses an empty JWT_SECRET. Dropping the remaining cards
			// rather than shipping unsigned ones is the point: a card whose click
			// cannot be verified must not be clickable.
			slog.Warn("addon shelf: could not sign a card", "catalog", target.Row.CatalogID, "err", err)
			break
		}
		items = append(items, AddonCard{
			Token:  token,
			Title:  card.Title,
			Poster: card.Poster,
			Year:   card.Year,
			Type:   card.Type,
			Source: target.Row.Name,
			Rating: card.Rating,
		})
	}
	return AddonShelf{
		Key:      target.shelfKey(),
		Title:    addonShelfTitle(target),
		Subtitle: addonShelfSubtitle(target),
		Source:   target.Row.Name,
		Type:     target.Row.Type,
		Items:    items,
	}
}

// addonShelfTitle is the row heading.
//
// The catalogue's own name is the useful one — "Popular", "Latest", "Trending" —
// and an addon that declared none gets a type-specific heading. It NEVER falls
// back to the catalogue id, which is an addon-internal string ("provider_a_
// movies") and means nothing to a viewer.
func addonShelfTitle(target addonCatalog) string {
	if name := strings.TrimSpace(target.Row.Name); name != "" {
		return name
	}
	switch target.Row.Type {
	case "movie":
		return "Filmler"
	case "serie":
		return "Diziler"
	case "anime":
		return "Animeler"
	}
	return "Katalog"
}

// addonShelfSubtitle is the second line: which addon this row came from, and of
// what kind. It exists so a shelf that never fills is attributable.
func addonShelfSubtitle(target addonCatalog) string {
	source := target.ManifestLabel
	if source == "" {
		source = target.ManifestID
	}
	return addonShelfTypeLabel(target.Row.Type) + " · " + source
}

func addonShelfTypeLabel(t string) string {
	switch t {
	case "movie":
		return "Film"
	case "serie":
		return "Dizi"
	case "anime":
		return "Anime"
	default:
		return t
	}
}

// --- cache ---

// lookup returns one catalogue's cached shelf. have means there is one to serve, fresh or
// stale; due means it should be fetched now.
//
// A fingerprint change drops EVERY entry before the lookup, in one place, so no
// caller can serve a row the operator disabled since.
func (c *addonShelvesCache) lookup(fingerprint string, target addonCatalog, now time.Time) (shelf AddonShelf, have, due bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fingerprint != fingerprint {
		c.fingerprint = fingerprint
		c.entries = make(map[string]*addonShelfState)
	}
	state, ok := c.entries[target.cacheKey()]
	if !ok {
		return AddonShelf{}, false, true
	}
	due = now.Sub(state.fetchedAt) >= addonShelfTTL && !now.Before(state.retryAt)
	if state.fetchedAt.IsZero() || now.Sub(state.fetchedAt) >= addonShelfMaxStale {
		return AddonShelf{}, false, due
	}
	return state.shelf, true, due
}

func (c *addonShelvesCache) put(fingerprint string, target addonCatalog, shelf AddonShelf, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fingerprint != fingerprint {
		// The set changed while this fetch was in flight; storing it would write a
		// row the new generation has already dropped.
		return
	}
	if c.entries == nil {
		c.entries = make(map[string]*addonShelfState)
	}
	c.entries[target.cacheKey()] = &addonShelfState{shelf: shelf, fetchedAt: now}
}

// fail keeps what is cached and holds back the next fetch for addonRetryPause.
func (c *addonShelvesCache) fail(fingerprint string, target addonCatalog, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fingerprint != fingerprint {
		return
	}
	if c.entries == nil {
		c.entries = make(map[string]*addonShelfState)
	}
	state := c.entries[target.cacheKey()]
	if state == nil {
		state = &addonShelfState{}
		c.entries[target.cacheKey()] = state
	}
	state.retryAt = now.Add(addonRetryPause)
}

// --- clients ---

// catalogClient returns the catalogue client, building the default on first use.
//
// The handler field exists so a test points the client at an httptest server; in
// production it is nil and the default is built here, wired to the bundle path
// when the handler has one.
func (h *Handler) catalogClient() CatalogFetcher {
	if h.CatalogClient != nil {
		return h.CatalogClient
	}
	h.catalogClientMu.Lock()
	defer h.catalogClientMu.Unlock()
	if h.builtCatalogClient == nil {
		h.builtCatalogClient = manifests.NewCatalogClient(h.BundleClient, h.Config)
	}
	return h.builtCatalogClient
}
