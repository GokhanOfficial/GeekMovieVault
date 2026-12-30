// Package handler implements all HTTP API endpoint handlers.
package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"golang.org/x/sync/singleflight"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/config"
	"geekmovievault/internal/integrations"
	"geekmovievault/internal/manifests"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/models"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/proxy"
	"geekmovievault/internal/remux"
	"geekmovievault/internal/segments"
	"geekmovievault/internal/ttlcache"
)

// Handler holds shared dependencies for all API handlers.
type Handler struct {
	Tracking *integrations.Service
	SyncBase context.Context
	DB       *sqlx.DB
	Config   *config.Config
	// Catalog is the metadata source (TMDB). It is an interface so handlers can
	// be exercised with a fake instead of a live API key.
	Catalog catalog.Catalog
	// Providers resolves a title into stream candidates. Also an interface: the
	// real one talks to the Node sidecar, which a test must not need.
	Providers provider.Sources
	Streamer  *proxy.Streamer
	Auth      *middleware.AuthMiddleware

	// Manifests is the panel-managed manifest store (migration 007). It is nil
	// in tests that do not exercise the admin manifest routes, exactly like
	// Providers, and the handlers answer 503 rather than dereferencing it.
	Manifests *manifests.Store
	// ManifestSyncer performs one manifest's fetch-parse-store round trip for
	// POST /api/admin/manifests/{id}/sync. Held beside the store because the
	// store alone cannot fetch: the syncer owns the fetcher and its host policy.
	ManifestSyncer *manifests.Syncer
	// ManifestScheduler is the 24-hour loop. The panel's writes call its
	// Trigger() so an edit reaches the sidecar without waiting for the next
	// tick: `enabled` lives in the manifests table and only a push carries it,
	// so a manifest disabled at 09:00 would otherwise keep its providers
	// serving for a day while the panel shows it off.
	//
	// Nil in tests that do not exercise the admin routes, and Trigger is
	// nil-safe, so a Handler built without one answers its writes normally.
	ManifestScheduler *manifests.Scheduler

	// CatalogClient fetches standard Stremio catalogues for the home shelves. Nil
	// means "build the default on first use" (see catalogClient), which is what
	// production does; a test sets it to point at an httptest server.
	CatalogClient CatalogFetcher
	// BundleClient answers `via:"bundle"` catalogues by running the bundle through
	// the sidecar. Nil disables bundle catalogues rather than failing the shelves
	// that happen to be bundle-backed — exactly like the provider client's own
	// optional wiring.
	BundleClient manifests.BundleCatalogs

	// catalogClientMu and builtCatalogClient are the lazy construction of the
	// default catalogue client. Unexported and created on first use for the same
	// reason as homeState: cmd/server builds this struct with a composite literal.
	catalogClientMu    sync.Mutex
	builtCatalogClient *manifests.CatalogClient

	// SubtitleClient fetches subtitles from enabled Stremio subtitle addons.
	// Nil builds the default lazily on first use.
	SubtitleClient      *manifests.SubtitleClient
	subtitleMu          sync.Mutex
	builtSubtitleClient *manifests.SubtitleClient
	// Opaque track id -> upstream subtitle URL, so that addon URLs, which may carry a
	// credential, never leave the server.
	subtitleURLs ttlcache.Cache[string, string]
	// A signed player URL alone does not grant access to remux another viewer's track.
	downloadSubtitles ttlcache.Cache[downloadSubtitleKey, downloadSubtitleInfo]
	// Track id -> converted WebVTT, so that choosing a subtitle again does not download it.
	subtitleBodies  ttlcache.Cache[string, []byte]
	subtitleLists   ttlcache.Cache[string, []manifests.SubtitleTrack]
	subtitleFlights singleflight.Group

	// SegmentsClient is optional. The default is built on first use.
	SegmentsClient      *segments.Client
	segmentsOnce        sync.Once
	builtSegmentsClient *segments.Client

	// providerHeaders holds the request headers each provider's CDN expects. See play.go.
	providerHeaders providerRegistry

	// builtRemux is the lazily built ffmpeg session manager. See remuxManager.
	remuxMu    sync.Mutex
	builtRemux *remux.Manager
	downloads  downloadState

	// providerUsage batches the per-provider counters. See usageTracker.
	providerUsageOnce sync.Once
	providerUsage     *providerUsageTracker

	// Lazily-initialised shared state. These are unexported and must therefore be
	// created on first use rather than in the struct literal, because cmd/server
	// builds the Handler with a composite literal.
	homeMu    sync.Mutex
	homeState map[string]*homeCache
	// addonMu guards addonState, the addon-shelf cache. See addon_shelves.go.
	addonMu    sync.Mutex
	addonState map[string]*addonShelvesCache
	genreMu    sync.Mutex
	genreSnap  map[string]*genreSnapshot
	// genreFlight collapses concurrent snapshot reloads. See genres().
	genreFlight singleflight.Group
	// manifestFlight is the zero-value group that makes "sync now" single-flight
	// per manifest id. See SyncManifest.
	manifestFlight singleflight.Group

	// live caches recent live-TV channel listings. Its zero value is ready to use,
	// so the composite literal in cmd/server needs no initialiser. See live.go.
	live ttlcache.Cache[string, provider.StreamsResult]

	// streamRuns is the registry of in-flight and just-finished source streams.
	// Keyed by the provider client's cache key, so a run and the cache entry it
	// produces share one identity. Guarded by streamRunsMu; created on first use
	// because cmd/server builds this struct with a composite literal.
	streamRunsMu sync.Mutex
	streamRuns   map[string]*streamRun
	probes       sourceProbeCache
	ready        readySources

	// mediaCacheWrites is the background writer for the persistent media cache.
	// See cacheWriter.
	mediaCacheWritesOnce sync.Once
	mediaCacheWrites     *cacheWriter

	// backgroundJobs is the bounded pool for the deferred work a handler kicks off
	// and forgets (page-visit rows, favourite cache warm-ups). See background.go:
	// it replaced one unbounded goroutine per request, which also had no nil
	// database guard and no shutdown.
	backgroundOnce sync.Once
	backgroundJobs *backgroundPool
}

// --- Genre dictionary access ---

// genreSnapshotTTL bounds how long the genres table is read-through cached in
// memory. Short enough that an admin toggle shows up quickly, long enough that
// browsing does not hit SQLite on every row.
const genreSnapshotTTL = 60 * time.Second

type genreSnapshot struct {
	byKey   map[string]models.Genre
	ordered []models.Genre
	// version is a cheap fingerprint of the enabled category set, used to
	// invalidate the assembled home payload when it changes.
	version  string
	loadedAt time.Time
	// source is "database", "tmdb" or "none"; reported by GET /api/media/genres
	// so a client (or an operator) can tell a real table read from the catalogue
	// fallback.
	source string
}

// genres returns the genres table, cached for genreSnapshotTTL.
//
// The table is the operator's copy: it carries `enabled`, `sort_order`, `icon` and
// the Turkish labels, none of which TMDB has an opinion about. When the table is
// empty or unreadable (a database that predates migration 003, or an operator who
// deleted every row) the catalogue's own dictionary is used instead, so the
// category menu degrades to TMDB's list rather than disappearing. The two sources
// are merged by key, with the table winning every field it can supply.
//
// The reload is single-flighted, because the TTL check alone is a stampede. The
// check happens *before* the lock is taken and the load happens *outside* it, so
// in the instant the TTL expires every concurrent request sees a stale snapshot,
// decides to reload, and issues its own identical SELECT. On a busy server that
// is the whole request concurrency, all at once, on one SQLite file. Home alone
// calls this five times per request (once for the cache version and once per
// genre shelf), so the herd is five times the request rate.
func (h *Handler) genres(ctx context.Context) *genreSnapshot {
	lang := catalog.LanguageOf(ctx)
	h.genreMu.Lock()
	snap := h.genreSnap[lang]
	h.genreMu.Unlock()
	if snap != nil && time.Since(snap.loadedAt) < genreSnapshotTTL {
		return snap
	}

	// Single-flight. Every caller that arrives while a reload is running shares
	// its result instead of starting a second identical query, and the loser of
	// the race writes the snapshot exactly once.
	//
	// The load runs detached from the calling request on purpose (see
	// genreLoadTimeout): the snapshot is shared process-wide, so one tab
	// navigating away must not cancel the read the other waiters — and the next
	// request's cache — depend on.
	res, err, _ := h.genreFlight.Do(lang, func() (any, error) {
		// Re-check under the flight: an earlier flight may have just landed
		// between our TTL check above and getting here.
		h.genreMu.Lock()
		current := h.genreSnap[lang]
		h.genreMu.Unlock()
		if current != nil && time.Since(current.loadedAt) < genreSnapshotTTL {
			return current, nil
		}

		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), genreLoadTimeout)
		defer cancel()

		fresh := h.loadGenres(ctx)
		h.genreMu.Lock()
		if h.genreSnap == nil {
			h.genreSnap = make(map[string]*genreSnapshot)
		}
		h.genreSnap[lang] = fresh
		h.genreMu.Unlock()
		return fresh, nil
	})
	if err != nil {
		// Unreachable: the flight function never returns an error, and a snapshot
		// is always produced. Serving the last known snapshot is strictly better
		// than serving nothing if that ever changes.
		slog.Error("genre snapshot load failed", "err", err)
		h.genreMu.Lock()
		last := h.genreSnap[lang]
		h.genreMu.Unlock()
		if last != nil {
			return last
		}
		return emptyGenreSnapshot()
	}
	return res.(*genreSnapshot)
}

// genreLoadTimeout bounds one genres-table read. It is a 20-row indexed SELECT
// against a local SQLite file, so anything beyond a second means the database is
// blocked, not slow — and a bounded read is what keeps a pile-up of waiters from
// turning into an unbounded pile-up.
const genreLoadTimeout = 5 * time.Second

// emptyGenreSnapshot is the last-resort snapshot: no rows and no catalogue, which
// can only happen if the table is unreadable AND the catalogue call failed. It is
// a snapshot rather than a nil so every caller can keep its existing shape (an
// empty menu, not a panic).
func emptyGenreSnapshot() *genreSnapshot {
	return &genreSnapshot{
		byKey:    map[string]models.Genre{},
		ordered:  []models.Genre{},
		loadedAt: time.Now(),
		source:   "none",
	}
}

// loadGenres reads the operator's dictionary and merges the catalogue's genres
// into it.
func (h *Handler) loadGenres(ctx context.Context) *genreSnapshot {
	snap := &genreSnapshot{
		byKey:    make(map[string]models.Genre, len(genreDisplayOrder)),
		loadedAt: time.Now(),
	}

	// The context is not decoration: it is what turns "the genres SELECT is
	// queued behind a write and never returns" into a bounded failure that the
	// catalogue fallback can cover.
	var rows []models.Genre
	if h.DB != nil {
		if err := h.DB.SelectContext(ctx, &rows, `SELECT key, movie_id, tv_id, label_tr, icon, group_name, sort_order, enabled, updated_at
			FROM genres ORDER BY sort_order`); err != nil {
			slog.Warn("genres table read failed, falling back to the catalogue dictionary",
				"err", err, "context_done", ctx.Err() != nil)
		}
	}

	// The catalogue supplies the id spaces and a label for every key it knows.
	// It is fetched even when the table answered, because a key the operator added
	// by hand still needs its ids, and because a TMDB retarget is invisible here
	// otherwise. A failure is not fatal: the table's rows stand alone.
	tmdbGenres, err := h.catalogGenres(ctx)
	if err != nil {
		slog.Warn("catalogue genre dictionary unavailable", "err", err)
	}

	byKey := make(map[string]models.Genre, len(rows)+len(tmdbGenres))
	for _, g := range tmdbGenres {
		byKey[g.Key] = g
	}
	// Table rows override the catalogue's presentation fields; the ids come from
	// the catalogue where it knows the key, because a hand-edited id is how a
	// browse silently filters to an empty page.
	for _, row := range rows {
		if base, ok := byKey[row.Key]; ok {
			base.LabelTR = firstNonEmptyString(row.LabelTR, base.LabelTR)
			base.Icon = firstNonEmptyString(row.Icon, base.Icon)
			base.Group = firstNonEmptyString(row.Group, base.Group)
			base.SortOrder = row.SortOrder
			base.Enabled = row.Enabled
			base.UpdatedAt = row.UpdatedAt
			byKey[row.Key] = base
			continue
		}
		byKey[row.Key] = row
	}

	ordered := make([]models.Genre, 0, len(byKey))
	for _, key := range genreKeyOrder(byKey) {
		ordered = append(ordered, byKey[key])
	}

	snap.byKey = byKey
	snap.ordered = ordered
	snap.version = genreVersion(ordered)
	switch {
	case len(rows) > 0:
		snap.source = "database"
	case len(tmdbGenres) > 0:
		snap.source = "tmdb"
	default:
		snap.source = "none"
	}
	return snap
}

// catalogGenres fetches the catalogue's genre dictionary, or returns nil when no
// catalogue is configured (a handler built in a test without one).
func (h *Handler) catalogGenres(ctx context.Context) ([]models.Genre, error) {
	if h.Catalog == nil {
		return nil, nil
	}
	genres, err := h.Catalog.Genres(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]models.Genre, 0, len(genres))
	for _, mg := range genres {
		g := models.Genre{
			Key:       mg.Key,
			MovieID:   mg.MovieID,
			LabelTR:   mg.LabelTR,
			Enabled:   true,
			SortOrder: genreSortOrder(mg.Key),
			Icon:      "film",
			Group:     "diger",
		}
		if mg.TVID != 0 {
			tv := mg.TVID
			g.TVID = &tv
		}
		out = append(out, g)
	}
	return out, nil
}

// firstNonEmptyString returns a when it is non-empty, else b. Used when a table
// row augments a catalogue row: the operator's value wins, but an unset column
// must not blank the catalogue's own.
func firstNonEmptyString(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// genreKeyOrder returns the keys in display order: sort_order first, then the
// stable catalogue order for rows the operator has not positioned, then the key
// itself so two rows with the same number cannot swap between two reloads.
func genreKeyOrder(byKey map[string]models.Genre) []string {
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := byKey[keys[i]], byKey[keys[j]]
		if a.SortOrder != b.SortOrder {
			return a.SortOrder < b.SortOrder
		}
		return keys[i] < keys[j]
	})
	return keys
}

// genreSortOrder is the catalogue's display position for a key. Unknown keys sort
// last; they do not occur with the current dictionary, and a stable fallback is
// safer than a panic in a comparator.
func genreSortOrder(key string) int {
	for i, def := range genreDisplayOrder {
		if def == key {
			return (i + 1) * 10
		}
	}
	return 1 << 20
}

// genreDisplayOrder mirrors migration 003's seed order. It is declared here rather
// than fetched because neither SQLite nor TMDB has an opinion about the order this
// app's menu has always used.
var genreDisplayOrder = []string{
	"action", "comedy", "drama", "scifi", "crime", "mystery", "thriller",
	"horror", "romance", "animation", "adventure", "fantasy", "family",
	"documentary", "history", "war", "music", "western", "tv_movie",
}

// genreVersion fingerprints the key→id mapping of the categories.
func genreVersion(rows []models.Genre) string {
	// FNV-1a, 64-bit. Any change to the category set or to an id produces a
	// different version and therefore a different home cache key.
	hash := uint64(1469598103934665603)
	for _, g := range rows {
		tv := 0
		if g.TVID != nil {
			tv = *g.TVID
		}
		for _, b := range []byte(g.Key + "=" + strconv.Itoa(g.MovieID) + "/" + strconv.Itoa(tv) + ";") {
			hash ^= uint64(b)
			hash *= 1099511628211
		}
	}
	return strconv.FormatUint(hash, 36)
}

// genreByKey resolves a genre key from the snapshot.
func (h *Handler) genreByKey(ctx context.Context, key string) (models.Genre, bool) {
	g, ok := h.genres(ctx).byKey[key]
	return g, ok
}

// genreLabel returns the localized label for a genre key, or def when unknown.
func (h *Handler) genreLabel(ctx context.Context, key, def string) string {
	if g, ok := h.genreByKey(ctx, key); ok && g.LabelTR != "" {
		return g.LabelTR
	}
	return def
}

// visibleGenres returns the categories the UI menu should show: enabled, in
// display order.
func (h *Handler) visibleGenres(ctx context.Context) []models.Genre {
	snap := h.genres(ctx)
	out := make([]models.Genre, 0, len(snap.ordered))
	for _, g := range snap.ordered {
		if !g.Enabled {
			continue
		}
		out = append(out, g)
	}
	return out
}

// --- Persistent media metadata cache (migration 004) ---

// mediaCacheStore persists the item fields the UI renders, so the favourites
// grid, the browse filters and /similar keep working without upstream.
type mediaCacheStore struct{ db *sqlx.DB }

func (h *Handler) mediaCache() *mediaCacheStore {
	return &mediaCacheStore{db: h.DB}
}

// mediaCacheWriteTimeout bounds one batch of media_cache upserts. This is a
// best-effort write to a cache table on a local SQLite file, so a batch that has
// not completed in a few seconds is never going to complete: it is queued behind
// another writer, and the caller is already gone.
const mediaCacheWriteTimeout = 3 * time.Second

// upsert stores item metadata as a single transaction.
//
// Three things changed, each because the previous shape had a concrete failure
// mode:
//
//   - One transaction instead of one statement per item. Sixty separate
//     auto-commit transactions on a 60-item Browse page meant sixty write
//     lock acquisitions, each of which is a chance for SQLITE_BUSY against every
//     other writer in the process (favourite writes, download-log updates,
//     genre probes).
//   - ExecContext with a short deadline instead of bare Exec. Without a context
//     a contended write waits on the connection's busy timeout with no way to
//     give up, and it holds a pooled connection the whole time — which is how a
//     burst of cache writes starves the reads that render the page.
//   - slog.Warn instead of slog.Debug. This table is the reason a favourites
//     grid can render at all; a silently empty cache looked exactly like "the
//     upstream has no data" and was invisible at the default log level.
//
// The error is still swallowed: this is a cache, never a source of truth.
func (m *mediaCacheStore) upsert(items ...cacheRow) {
	if m == nil || m.db == nil || len(items) == 0 {
		return
	}

	writable := items[:0:0]
	for _, it := range items {
		if it.ID != "" {
			writable = append(writable, it)
		}
	}
	if len(writable) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), mediaCacheWriteTimeout)
	defer cancel()

	tx, err := m.db.BeginTxx(ctx, nil)
	if err != nil {
		slog.Warn("media_cache write could not start", "items", len(writable), "err", err)
		return
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	for _, it := range writable {
		genreJSON, err := json.Marshal(it.GenreIDs)
		if err != nil {
			genreJSON = []byte("[]")
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO media_cache (media_id, media_type, language, title, poster, backdrop, year, vote_average, genre_ids, runtime)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(media_id, media_type, language) DO UPDATE SET
				title        = excluded.title,
				poster       = excluded.poster,
				backdrop     = excluded.backdrop,
				year         = excluded.year,
				vote_average = excluded.vote_average,
				genre_ids    = excluded.genre_ids,
				runtime      = excluded.runtime,
				last_seen_at = CURRENT_TIMESTAMP`,
			it.ID, it.Type, it.language, it.Title, it.Poster, it.Backdrop, it.Year, it.VoteAverage, string(genreJSON), it.Runtime,
		); err != nil {
			// One bad row must not discard the other 59, so the failure is
			// reported and the batch continues.
			slog.Warn("media_cache upsert failed", "media_id", it.ID, "media_type", it.Type, "err", err)
		}
	}

	if err := tx.Commit(); err != nil {
		slog.Warn("media_cache batch commit failed", "items", len(writable), "err", err)
		return
	}
	committed = true
}

// get returns a cached item, or false when absent.
func (m *mediaCacheStore) get(ctx context.Context, mediaID string, mediaType string) (catalog.MediaItem, bool) {
	if m == nil || m.db == nil || mediaID == "" {
		return catalog.MediaItem{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, mediaCacheWriteTimeout)
	defer cancel()

	var row models.CachedMedia
	err := m.db.GetContext(ctx, &row,
		"SELECT media_id, media_type, title, poster, backdrop, year, vote_average, genre_ids, runtime FROM media_cache WHERE media_id = ? AND media_type = ? AND language = ?",
		mediaID, mediaType, catalog.LanguageOf(ctx))
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			slog.Warn("media_cache get failed", "media_id", mediaID, "err", err)
		}
		return catalog.MediaItem{}, false
	}
	return cachedMediaToItem(row), true
}

// cachedMediaToItem converts a cache row into a MediaItem.
func cachedMediaToItem(c models.CachedMedia) catalog.MediaItem {
	ids := []int{}
	if c.GenreIDs != "" {
		var parsed []int
		if err := json.Unmarshal([]byte(c.GenreIDs), &parsed); err == nil && parsed != nil {
			ids = parsed
		}
	}
	mediaType := catalog.MediaType(c.MediaType)
	return catalog.MediaItem{
		ID:          c.MediaID,
		Title:       c.Title,
		Type:        mediaType,
		Year:        c.Year,
		Poster:      c.Poster,
		Backdrop:    c.Backdrop,
		VoteAverage: c.VoteAverage,
		GenreIDs:    ids,
		// The label table lives in the catalogue, because the ids in this row are
		// TMDB's and the two id spaces (movie/tv) decide which label applies.
		Genres:  catalog.GenreRefs(ids, mediaType),
		Runtime: c.Runtime,
	}
}
