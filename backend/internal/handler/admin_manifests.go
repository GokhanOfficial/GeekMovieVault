// This file is the admin API for the panel-managed manifests (migration 007).
//
// It exposes the manifests table and its two row sets through five routes, all
// of them inside the /api/admin group that h.Auth.AdminRequired already guards:
// list, add, edit, delete and "sync now". Nothing here downloads or loads a
// provider bundle; a sync refreshes the manifest document and its rows in
// SQLite. That distinction is the whole reason this route can exist before the
// sidecar's digest gate: a sync must never execute third-party JavaScript.
//
// Two invariants shape the code below.
//
//   - A manifest URL's query string never leaves this process. The operators who
//     run a private Stremio addon are told to put its token there, so the URL is
//     returned verbatim ONLY to the admin who typed it (that is the panel's
//     edit field), and every error body, log line and stored last_error names
//     the URL query-free. internal/manifests already guarantees the stored and
//     returned errors are redacted; this file adds no path that quotes a URL.
//   - providers[] and catalogs[] are always [], never null. The panel calls
//     .length on them, and a `null` from a manifest that has none is a crash on
//     the exact row that is easiest to create.
package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"geekmovievault/internal/database"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/manifests"
)

// manifestSyncTimeout bounds one "sync now" click, redirects and database
// writes included. The fetch itself has its own 15 s budget (manifests.fetchTimeout);
// this is the outer bound covering the parse and the row replace too, so a
// wedged connection cannot pin a request goroutine forever.
const manifestSyncTimeout = 20 * time.Second

// manifestReadTimeout bounds the read-back AFTER a sync.
//
// It is a second, fresh context rather than the sync's own, because the sync
// context is the outer bound and may already be expired when it finishes. A
// manifest that timed out is a failure the panel must be told about as a 200
// with `error` set (the row still holds the previous providers and the new
// backoff); a read-back on the expired context would turn exactly that answer
// into a 500 "database error" and hide both pieces.
const manifestReadTimeout = 5 * time.Second

// manifestPushTimeout bounds a synchronous sidecar push triggered by hash
// approval or enabling auto_approve_hashes. Reloading a large manifest takes
// ~10-25 s; 45 s gives it room to finish while still bounding the HTTP handler.
const manifestPushTimeout = 45 * time.Second

// errManifestNotFound labels a row that disappeared between the request and the
// sync's own read. The singleflight body returns it to every waiter, so the
// mapping to 404 lives at one call site.
var errManifestNotFound = errors.New("manifest not found")

// --- Wire types ---
//
// manifests.Entry is deliberately not marshalled: it has no JSON tags (the
// panel would receive {"ID":…,"URL":…}) and it carries ETag and LastSHA256,
// which are fetch bookkeeping rather than panel data. ProviderRow/CatalogRow
// are not marshalled either, for a narrower reason: CatalogRow.Extra is a
// []byte, and encoding/json would send it as base64 ("W10="). The panel needs
// counts and identity here, not the sidecar's internals.

type manifestProviderOut struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Filename      string   `json:"filename"`
	Categories    []string `json:"categories"`
	Formats       []string `json:"formats"`
	Loaded        bool     `json:"loaded"`
	LoadError     string   `json:"load_error"`
	LoadErrorCode string   `json:"load_error_code"`
	// SHA256 is the digest of the bytes the sidecar last ran, empty until the first
	// recorded load. It is the panel's only evidence that the supply-chain gate has
	// something to compare against, which is why it is shown rather than kept internal.
	SHA256 string `json:"sha256"`
	// SizeBytes stays 0 until the sidecar's answer carries it; see manifests.RecordLoads.
	SizeBytes       int64 `json:"size_bytes"`
	Enabled         bool  `json:"enabled"`
	BytesStreamed   int64 `json:"bytes_streamed"`
	BytesDownloaded int64 `json:"bytes_downloaded"`
	TotalBytes      int64 `json:"total_bytes"`
	PlayCount       int   `json:"play_count"`
	DownloadCount   int   `json:"download_count"`
}

type manifestCatalogOut struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Via     string `json:"via"`
	Enabled bool   `json:"enabled"`
	// Owner is the scraper that declared this catalogue, and therefore the only
	// bundle that can answer it. Empty for an http catalogue. The panel shows it
	// because "this catalogue produces nothing" and "its owner failed to load" are
	// two different operator problems and the row alone cannot tell them apart.
	Owner string `json:"owner"`
}

// manifestResponse is one manifest with its current rows. It is the shape of a
// list element, of a created/updated row, and of the `manifest` field of a sync
// response.
type manifestResponse struct {
	ID                  string     `json:"id"`
	URL                 string     `json:"url"`
	Label               string     `json:"label"`
	Enabled             bool       `json:"enabled"`
	SortOrder           int        `json:"sort_order"`
	HasCatalogs         bool       `json:"has_catalogs"`
	HasScrapers         bool       `json:"has_scrapers"`
	HasHTTPStreams      bool       `json:"has_http_streams"`
	HasSubtitles        bool       `json:"has_subtitles"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	LastCheckedAt       *time.Time `json:"last_checked_at"`
	LastOKAt            *time.Time `json:"last_ok_at"`
	NextCheckAt         *time.Time `json:"next_check_at"`
	LastError           string     `json:"last_error"`
	LastErrorCode       string     `json:"last_error_code,omitempty"`
	AutoApproveHashes   bool       `json:"auto_approve_hashes"`

	Providers []manifestProviderOut `json:"providers"`
	Catalogs  []manifestCatalogOut  `json:"catalogs"`
}

// manifestSyncResponse is what POST /api/admin/manifests/{id}/sync answers.
//
// A failed sync is still a 200: the caller needs BOTH the row (previous provider
// list, new last_error and backoff) and the reason in one round trip. Only a
// missing manifest is a 404.
type manifestSyncResponse struct {
	Manifest  manifestResponse      `json:"manifest"`
	Providers []manifestProviderOut `json:"providers"`
	Catalogs  []manifestCatalogOut  `json:"catalogs"`
	Error     string                `json:"error,omitempty"`
	Code      string                `json:"code,omitempty"`
}

type manifestCreateRequest struct {
	URL string `json:"url"`
	// Label is optional; the panel falls back to the URL.
	Label string `json:"label"`
	// Enabled is a pointer because the zero value of bool is false, and a
	// manifest that arrives silently disabled looks to the operator like a
	// broken "add". Absent means true.
	Enabled *bool `json:"enabled"`
}

// manifestUpdateRequest is PUT's body. There is no URL field on purpose: the
// store keys rows by URL, so a URL change is a delete plus an add, not an
// update. The panel edits the address by deleting the row and adding it back.
type manifestUpdateRequest struct {
	Label             string `json:"label"`
	Enabled           bool   `json:"enabled"`
	SortOrder         int    `json:"sort_order"`
	AutoApproveHashes *bool  `json:"auto_approve_hashes,omitempty"`
}

// --- Response building ---

// manifestDetail renders one entry and reads its rows from the store.
func (h *Handler) manifestDetail(ctx context.Context, entry manifests.Entry) (manifestResponse, error) {
	return h.manifestDetailWithUsage(ctx, entry, h.GetProviderUsageMap(ctx))
}

func (h *Handler) manifestDetailWithUsage(ctx context.Context, entry manifests.Entry, usage map[string]ProviderUsageRow) (manifestResponse, error) {
	providers, err := h.Manifests.ListProviders(ctx, entry.ID)
	if err != nil {
		return manifestResponse{}, err
	}
	catalogs, err := h.Manifests.ListCatalogs(ctx, entry.ID)
	if err != nil {
		return manifestResponse{}, err
	}

	out := manifestResponse{
		ID:                  entry.ID,
		URL:                 entry.URL,
		Label:               entry.Label,
		Enabled:             entry.Enabled,
		SortOrder:           entry.SortOrder,
		HasCatalogs:         entry.HasCatalogs,
		HasScrapers:         entry.HasScrapers,
		HasHTTPStreams:      entry.HasHTTPStreams,
		HasSubtitles:        entry.HasSubtitles,
		ConsecutiveFailures: entry.ConsecutiveFailures,
		LastCheckedAt:       entry.LastCheckedAt,
		LastOKAt:            entry.LastOKAt,
		NextCheckAt:         entry.NextCheckAt,
		LastError:           entry.LastError,
		LastErrorCode:       manifestErrorCode(entry.LastError),
		AutoApproveHashes:   entry.AutoApproveHashes,
		Providers:           make([]manifestProviderOut, 0, len(providers)),
		Catalogs:            make([]manifestCatalogOut, 0, len(catalogs)),
	}
	for _, row := range providers {
		u := usage[entry.ID+"-"+row.ProviderID]
		out.Providers = append(out.Providers, manifestProviderOut{
			ID:       row.ProviderID,
			Name:     row.Name,
			Filename: row.Filename,
			// decodeStringList returns nil for an empty column; the panel reads
			// these as arrays, so normalise once here rather than at each reader.
			Categories:      nonNilStrings(row.Categories),
			Formats:         nonNilStrings(row.Formats),
			Loaded:          row.Loaded,
			LoadError:       row.LoadError,
			LoadErrorCode:   providerLoadCode(row.LoadError),
			SHA256:          row.SHA256,
			SizeBytes:       row.SizeBytes,
			Enabled:         !row.Disabled,
			BytesStreamed:   u.BytesStreamed,
			BytesDownloaded: u.BytesDownloaded,
			TotalBytes:      u.BytesStreamed + u.BytesDownloaded,
			PlayCount:       u.PlayCount,
			DownloadCount:   u.DownloadCount,
		})
	}
	for _, row := range catalogs {
		out.Catalogs = append(out.Catalogs, manifestCatalogOut{
			ID:      row.CatalogID,
			Type:    row.Type,
			Name:    row.Name,
			Via:     row.Via,
			Enabled: row.Enabled,
			Owner:   row.Owner,
		})
	}
	return out, nil
}

// nonNilStrings returns list, or an empty non-nil slice, so a JSON encoder
// writes [] rather than null.
func nonNilStrings(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// manifestStoreReady answers 503 for a Handler built without the manifest
// service, before the handler touches anything else.
//
// This matches media.go's "Sağlayıcı servisi yapılandırılmamış" branch. It is
// not decoration: every test helper in this package constructs a Handler by
// hand and does not set this field, and a nil dereference in an admin route
// takes the whole server down, not just the request. Config is part of the
// check because CreateManifest validates against it — a Handler with a store
// but no config would panic inside the policy check instead of answering.
func (h *Handler) manifestStoreReady(w http.ResponseWriter) bool {
	if h.Manifests == nil || h.Config == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeManifestsNotConfigured, "Manifest servisi yapılandırılmamış")
		return false
	}
	return true
}

// ListManifests handles GET /api/admin/manifests.
func (h *Handler) ListManifests(w http.ResponseWriter, r *http.Request) {
	if !h.manifestStoreReady(w) {
		return
	}
	entries, err := h.Manifests.List(r.Context())
	if err != nil {
		slog.Error("admin: could not list manifests", "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}

	// One providers/catalogs read per manifest. N is the panel's manifest list
	// (four seeds, and the operator adds a handful), so this is a handful of
	// indexed lookups against a local file — not a fan-out worth a join.
	usage := h.GetProviderUsageMap(r.Context())
	out := make([]manifestResponse, 0, len(entries))
	for _, entry := range entries {
		detail, err := h.manifestDetailWithUsage(r.Context(), entry, usage)
		if err != nil {
			slog.Error("admin: could not read a manifest's rows", "manifest_id", entry.ID, "err", err)
			httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
			return
		}
		out = append(out, detail)
	}
	httputil.JSON(w, http.StatusOK, out)
}

// CreateManifest handles POST /api/admin/manifests.
func (h *Handler) CreateManifest(w http.ResponseWriter, r *http.Request) {
	if !h.manifestStoreReady(w) {
		return
	}
	var req manifestCreateRequest
	if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil {
		httputil.BadRequest(w, r, err)
		return
	}
	// Surrounding whitespace is not part of a URL. Trim it ONCE, here, and use this
	// one value for the policy check, the duplicate check and the write: the three
	// must not disagree about which address is being added, or a padded paste is
	// stored raw (unsyncable) and a following unpadded add is accepted as a second
	// row for the same address. Only the surrounding whitespace goes — the path, the
	// percent-escapes and the query stay byte-exact.
	manifestURL := strings.TrimSpace(req.URL)
	if manifestURL == "" {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeManifestUrlRequired, "Manifest adresi boş olamaz")
		return
	}

	// The policy is cfg.ValidateManifestURL and nothing else. It is the single
	// copy of "https on a public host, or http/https on an exact
	// MANIFEST_HOST_ALLOWLIST host"; re-implementing it out of
	// MediaHostAllowed + ManifestHostException would drift from the fetcher's
	// check, and the allow-list half is the one that is easy to forget.
	//
	// The message is static on purpose: the validator's error names the scheme
	// and host, which is fine, but a static sentence states the whole rule and
	// cannot ever grow a URL if the validator changes.
	if err := h.Config.ValidateManifestURL(manifestURL); err != nil {
		httputil.ErrorCode(w, http.StatusBadRequest, httputil.CodeInvalidManifestUrl, "Manifest adresi geçersiz: yalnızca https kullanılabilir; http yalnızca "+
			"MANIFEST_HOST_ALLOWLIST listesindeki bir host için kabul edilir")
		return
	}

	// Upsert keys on the URL, so calling it for an existing address would UPDATE
	// that row and answer 200 — the panel's "add" button would silently edit a
	// manifest the operator did not mean to touch. The duplicate is reported
	// here; the UNIQUE constraint is still caught below for the insert race
	// between this read and the write.
	exists, err := h.manifestURLExists(r.Context(), manifestURL)
	if err != nil {
		// Refuse, do not guess. Upsert would find the row by URL and UPDATE it, so
		// treating an unreadable list as "not a duplicate" turns "add" into a silent
		// edit of a manifest the operator did not select — and they cannot see that it
		// happened. A failed add is honest and retryable.
		slog.Error("admin: could not check for a duplicate manifest URL", "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeManifestUrlCheckFailed, "Manifest adresi denetlenemedi")
		return
	}
	if exists {
		httputil.ErrorCode(w, http.StatusConflict, httputil.CodeManifestExists, "Bu manifest adresi zaten ekli")
		return
	}

	// Absent means true. See manifestCreateRequest.Enabled.
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	entry, err := h.Manifests.Upsert(r.Context(), manifests.Entry{
		// The trimmed manifestURL, not req.URL: Store.Upsert trims the key as well
		// (it owns it), but passing the same value keeps the duplicate check and the
		// write speaking about one address.
		URL:       manifestURL,
		Label:     strings.TrimSpace(req.Label),
		Enabled:   enabled,
		SortOrder: 0, // "after the existing rows"; see Store.Upsert.
	})
	if err != nil {
		// The store's error text redacts any URL it names, so it is safe in a
		// log; it is not shown to the client, which gets a static message.
		if database.IsUniqueViolation(err) {
			httputil.ErrorCode(w, http.StatusConflict, httputil.CodeManifestExists, "Bu manifest adresi zaten ekli")
			return
		}
		slog.Error("admin: could not create a manifest", "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeManifestCreateFailed, "Manifest eklenemedi")
		return
	}

	detail, err := h.manifestDetail(r.Context(), entry)
	if err != nil {
		slog.Error("admin: could not read a new manifest's rows", "manifest_id", entry.ID, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	// Trigger an off-cadence pass so the newly added manifest (which starts with
	// next_check_at = NULL, i.e. due immediately) is fetched and pushed to the
	// sidecar right away rather than waiting up to 24 hours.
	h.manifestsChanged()
	httputil.JSON(w, http.StatusOK, detail)
}

// manifestsChanged applies a panel edit: the sidecar gets the new registry in the
// background, and cached sources/shelves from the old registry are dropped.
func (h *Handler) manifestsChanged() {
	h.ForgetReadySources()
	h.ManifestScheduler.Trigger()
}

// manifestURLExists reports whether url is already a stored manifest.
//
// It reads through Store.List rather than SQL so the handler never queries the
// manifests table itself.
//
// A read failure is RETURNED, not swallowed. Treating it as "not found" is what made
// a transient error dangerous: Upsert then finds the row by URL and issues an UPDATE
// (store.go:176-184), so a failed pre-read turns the operator's "add" into a silent
// edit of a manifest they did not select — no UNIQUE violation is possible on that
// path to catch it, and nothing in the panel shows that it happened. Refusing the add
// is honest and retryable.
func (h *Handler) manifestURLExists(ctx context.Context, url string) (bool, error) {
	entries, err := h.Manifests.List(ctx)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.URL == url {
			return true, nil
		}
	}
	return false, nil
}

// UpdateManifest handles PUT /api/admin/manifests/{manifestID}.
//
// The operator-visible meaning of `enabled` is worth stating: disabling a
// manifest means "stop treating its providers as sources". It is an operator
// switch with a consequence, not a soft delete. Later tasks choose the provider
// pool from enabled manifests only; no rows are deleted here, so re-enabling a
// manifest restores the pool it last declared without a re-fetch.
//
// The body has no URL: the store keys on URL, so an address change is a delete
// plus an add (see manifests.Store.Upsert). This path therefore writes by ID, the
// identity the panel selected, and touches only the fields the panel can edit.
//
// It deliberately does NOT go through Upsert, and trimming entry.URL here would not
// change that: Upsert would derive the same trimmed value and, on a row whose stored
// key still carries padding, miss the exact-key SELECT and insert a second row for
// one address. Store.Update takes no URL at all, so that path is unreachable.
func (h *Handler) UpdateManifest(w http.ResponseWriter, r *http.Request) {
	if !h.manifestStoreReady(w) {
		return
	}
	var req manifestUpdateRequest
	if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil {
		httputil.BadRequest(w, r, err)
		return
	}

	id := r.PathValue("manifestID")
	// The Get is a 404 check, not a lookup for the write: the Update below is keyed
	// by id, so this read cannot decide WHICH row is written.
	existing, ok, err := h.Manifests.Get(r.Context(), id)
	if err != nil {
		slog.Error("admin: could not read the manifest being updated", "manifest_id", id, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	} else if !ok {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeManifestNotFound, "Manifest bulunamadı")
		return
	}

	updated, err := h.Manifests.Update(r.Context(), id, manifests.Entry{
		Label:     strings.TrimSpace(req.Label),
		Enabled:   req.Enabled,
		SortOrder: req.SortOrder,
	})
	if err != nil {
		slog.Error("admin: could not update a manifest", "manifest_id", id, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeManifestUpdateFailed, "Manifest güncellenemedi")
		return
	}

	turnedAutoApproveOn := false
	if req.AutoApproveHashes != nil {
		if err := h.Manifests.SetAutoApproveHashes(r.Context(), id, *req.AutoApproveHashes); err != nil {
			slog.Error("admin: could not update manifest auto_approve_hashes", "manifest_id", id, "err", err)
			httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeManifestUpdateFailed, "Manifest güncellenemedi")
			return
		}
		updated.AutoApproveHashes = *req.AutoApproveHashes
		if *req.AutoApproveHashes && !existing.AutoApproveHashes {
			turnedAutoApproveOn = true
			if err := h.Manifests.ResetProviderHashes(r.Context(), id); err != nil {
				slog.Error("admin: could not reset provider hashes on auto-approve enable", "manifest_id", id, "err", err)
				httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeHashResetFailed, "Özetler sıfırlanamadı")
				return
			}
		}
	}

	if turnedAutoApproveOn && h.ManifestScheduler != nil {
		pushCtx, pushCancel := context.WithTimeout(r.Context(), manifestPushTimeout)
		h.ForgetReadySources()
		_, pushErr := h.ManifestScheduler.PushNow(pushCtx)
		pushCancel()
		if pushErr != nil {
			slog.Warn("admin: synchronous registry push after enabling auto_approve_hashes failed",
				"manifest_id", id, "err", pushErr)
			h.ManifestScheduler.Trigger()
		}
	} else {
		// After the write commits, and never synchronously: the pass is the only writer
		// of the sidecar body, and a 128-bundle sync takes up to two minutes while this
		// request has a 20-second budget. "Saved" for the operator, "applied" a moment
		// later. A label-only edit triggers too — the body carries no label, but a
		// manifest-set change reaches the sidecar through the pass and nothing else, and
		// one code path that always fires beats a special case that has to decide.
		h.manifestsChanged()
	}

	readCtx, readCancel := context.WithTimeout(context.WithoutCancel(r.Context()), manifestReadTimeout)
	defer readCancel()
	detail, err := h.manifestDetail(readCtx, updated)
	if err != nil {
		slog.Error("admin: could not read the updated manifest's rows", "manifest_id", id, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	httputil.JSON(w, http.StatusOK, detail)
}

// DeleteManifest handles DELETE /api/admin/manifests/{manifestID}.
//
// Deleting a seeded manifest is permanent: migration 007's seed runs once per
// database, so the row does not come back on the next boot. The panel warns
// about that before confirming; this endpoint has no undo. The schema's
// ON DELETE CASCADE removes the manifest's provider and catalog rows with it,
// and the store treats a missing row as success, which makes the panel's button
// idempotent.
func (h *Handler) DeleteManifest(w http.ResponseWriter, r *http.Request) {
	if !h.manifestStoreReady(w) {
		return
	}
	id := r.PathValue("manifestID")
	if err := h.Manifests.Delete(r.Context(), id); err != nil {
		slog.Error("admin: could not delete a manifest", "manifest_id", id, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeManifestDeleteFailed, "Manifest silinemedi")
		return
	}
	// The cascade removed the provider rows, so the sidecar's pool still names a
	// manifest this database no longer has. Nothing else would tell it: the body is
	// built from List, and the next scheduled pass is up to 24 hours away.
	h.manifestsChanged()
	w.WriteHeader(http.StatusNoContent)
}

// SyncManifest handles POST /api/admin/manifests/{manifestID}/sync.
//
// Two clicks must not run two fetches, so the work runs inside a
// singleflight.Group keyed by manifest id. The fetch is detached from the
// request context for the same reason genres() detaches its snapshot load: the
// answer is shared, and one client disconnecting must not cancel a fetch
// another waiter is still reading.
//
// Unlike genres(), there is deliberately NO re-check under the flight. That
// check guards a TTL — an earlier flight may have just refreshed the snapshot,
// so the second one can skip its read. A manual sync has no freshness state to
// consult: it is always a real fetch, and a "did someone just sync it?" test
// would only be dead code.
//
// A failed sync answers 200 with `error` set. The row it returns is the post-sync
// row (new last_error and backoff) and the providers/catalogs are read from the
// store, never from SyncResult — SyncResult carries rows only on full success,
// and is nil on a failure and on a 304 while the database rows are still there.
// Marshalling the result directly would answer [] beside a last_error, which
// the panel renders as "this manifest has no providers".
func (h *Handler) SyncManifest(w http.ResponseWriter, r *http.Request) {
	if !h.manifestStoreReady(w) {
		return
	}
	if h.ManifestSyncer == nil {
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeManifestsNotConfigured, "Manifest servisi yapılandırılmamış")
		return
	}
	id := r.PathValue("manifestID")
	approveParam := r.URL.Query().Get("approve_hashes")
	approveHashes := approveParam == "1" || strings.EqualFold(approveParam, "true")
	flightKey := id
	if approveHashes {
		flightKey = id + ":approve"
	}

	shared, err, _ := h.manifestFlight.Do(flightKey, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), manifestSyncTimeout)
		defer cancel()

		entry, ok, err := h.Manifests.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errManifestNotFound
		}

		if approveHashes {
			if err := h.Manifests.ResetProviderHashes(ctx, id); err != nil {
				return nil, err
			}
		}

		// The error is the manifest's failure, already truncated and
		// query-redacted by internal/manifests; the caller reads it from the
		// re-read row below rather than from this value.
		_, syncErr := h.ManifestSyncer.SyncOne(ctx, entry)

		if approveHashes && syncErr == nil && h.ManifestScheduler != nil {
			pushCtx, pushCancel := context.WithTimeout(context.WithoutCancel(r.Context()), manifestPushTimeout)
			h.ForgetReadySources()
			_, pushErr := h.ManifestScheduler.PushNow(pushCtx)
			pushCancel()
			if pushErr != nil {
				slog.Warn("admin: synchronous registry push after sync?approve_hashes=1 failed",
					"manifest_id", id, "err", pushErr)
				h.ManifestScheduler.Trigger()
			}
		}

		// Fresh context for the read-back: see manifestReadTimeout.
		readCtx, readCancel := context.WithTimeout(context.WithoutCancel(r.Context()), manifestReadTimeout)
		defer readCancel()

		updated, ok, err := h.Manifests.Get(readCtx, id)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errManifestNotFound
		}
		detail, err := h.manifestDetail(readCtx, updated)
		if err != nil {
			return nil, err
		}

		out := manifestSyncResponse{
			Manifest:  detail,
			Providers: detail.Providers,
			Catalogs:  detail.Catalogs,
		}
		if syncErr != nil {
			// The stored text is what the panel shows next time too, so both
			// halves of the answer agree.
			out.Error = detail.LastError
			out.Code = httputil.CodeManifestSyncFailed
			if out.Error == "" {
				// MarkResult's own write failed, so there is no row text; the
				// cause is logged (the package's errors never carry a query)
				// and the panel gets a stable sentence.
				slog.Error("admin: manifest sync failed without a stored error", "manifest_id", id, "err", syncErr)
				out.Error = "Senkronizasyon başarısız oldu"
			}
		}
		return out, nil
	})

	if err != nil {
		if errors.Is(err, errManifestNotFound) {
			httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeManifestNotFound, "Manifest bulunamadı")
			return
		}
		slog.Error("admin: manifest sync failed", "manifest_id", id, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	if !approveHashes {
		// The button re-parsed the manifest but pushed nothing until this task, so the
		// sidecar kept serving the old provider set for up to a day after an operator had
		// already seen the new one in the panel. Same doorbell as the other two writes:
		// the pass builds the body once, and a sync is exactly the moment its content
		// changed.
		h.manifestsChanged()
	}
	httputil.JSON(w, http.StatusOK, shared)
}

// ApproveManifestHashes handles POST /api/admin/manifests/{manifestID}/approve-hashes.
//
// When an upstream provider publisher ships updated bundle bytes, the sidecar's
// digest gate refuses the new bytes ("bundle hash changed") and keeps the old
// generation running until an operator explicitly approves the change. This
// endpoint clears the stored bundle digests for one manifest, pushes to the
// sidecar synchronously so the new bundles are loaded and pinned right away,
// and returns the freshly loaded manifest detail.
func (h *Handler) ApproveManifestHashes(w http.ResponseWriter, r *http.Request) {
	if !h.manifestStoreReady(w) {
		return
	}
	id := r.PathValue("manifestID")
	entry, ok, err := h.Manifests.Get(r.Context(), id)
	if err != nil {
		slog.Error("admin: could not read manifest for hash approval", "manifest_id", id, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	if !ok {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeManifestNotFound, "Manifest bulunamadı")
		return
	}
	if err := h.Manifests.ResetProviderHashes(r.Context(), id); err != nil {
		slog.Error("admin: could not reset provider hashes", "manifest_id", id, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeHashResetFailed, "Özetler sıfırlanamadı")
		return
	}
	if h.ManifestScheduler != nil {
		pushCtx, pushCancel := context.WithTimeout(r.Context(), manifestPushTimeout)
		h.ForgetReadySources()
		_, pushErr := h.ManifestScheduler.PushNow(pushCtx)
		pushCancel()
		if pushErr != nil {
			slog.Warn("admin: synchronous registry push after hash approval failed",
				"manifest_id", id, "err", pushErr)
			h.ManifestScheduler.Trigger()
		}
	}
	readCtx, readCancel := context.WithTimeout(context.WithoutCancel(r.Context()), manifestReadTimeout)
	defer readCancel()
	detail, err := h.manifestDetail(readCtx, entry)
	if err != nil {
		slog.Error("admin: could not read manifest rows after hash approval", "manifest_id", id, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	httputil.JSON(w, http.StatusOK, detail)
}

// UpdateManifestCatalogs handles PUT /api/admin/manifests/{manifestID}/catalogs.
//
// Toggles all catalog rows belonging to one manifest on or off so an operator
// can pick which catalog addon drives the Home page while keeping scraper
// manifests enabled for playback.
func (h *Handler) UpdateManifestCatalogs(w http.ResponseWriter, r *http.Request) {
	if !h.manifestStoreReady(w) {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil {
		httputil.BadRequest(w, r, err)
		return
	}
	id := r.PathValue("manifestID")
	entry, ok, err := h.Manifests.Get(r.Context(), id)
	if err != nil {
		slog.Error("admin: could not read manifest for catalog toggle", "manifest_id", id, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	if !ok {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeManifestNotFound, "Manifest bulunamadı")
		return
	}
	if err := h.Manifests.SetManifestCatalogsEnabled(r.Context(), id, req.Enabled); err != nil {
		slog.Error("admin: could not update manifest catalogs", "manifest_id", id, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeCatalogUpdateFailed, "Katalog durumu güncellenemedi")
		return
	}
	h.clearAddonShelves()
	detail, err := h.manifestDetail(r.Context(), entry)
	if err != nil {
		slog.Error("admin: could not read manifest rows after catalog toggle", "manifest_id", id, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	httputil.JSON(w, http.StatusOK, detail)
}

// UpdateManifestProvider handles PUT /api/admin/manifests/{manifestID}/providers/{providerID}.
//
// Toggles a single provider belonging to one manifest on or off and triggers a
// scheduler pass so the sidecar adds or removes that bundle without disabling
// the entire manifest.
func (h *Handler) UpdateManifestProvider(w http.ResponseWriter, r *http.Request) {
	if !h.manifestStoreReady(w) {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := httputil.ReadJSONWithWriter(w, r, &req); err != nil {
		httputil.BadRequest(w, r, err)
		return
	}
	manifestID := r.PathValue("manifestID")
	providerID := r.PathValue("providerID")

	entry, ok, err := h.Manifests.Get(r.Context(), manifestID)
	if err != nil {
		slog.Error("admin: could not read manifest for provider toggle", "manifest_id", manifestID, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	if !ok {
		httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeManifestNotFound, "Manifest bulunamadı")
		return
	}
	if err := h.Manifests.SetProviderEnabled(r.Context(), manifestID, providerID, req.Enabled); err != nil {
		if errors.Is(err, manifests.ErrProviderNotFound) {
			httputil.ErrorCode(w, http.StatusNotFound, httputil.CodeProviderNotFound, "Sağlayıcı bulunamadı")
			return
		}
		slog.Error("admin: could not update manifest provider",
			"manifest_id", manifestID, "provider_id", providerID, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeProviderUpdateFailed, "Sağlayıcı durumu güncellenemedi")
		return
	}
	detail, err := h.manifestDetail(r.Context(), entry)
	if err != nil {
		slog.Error("admin: could not read manifest rows after provider toggle", "manifest_id", manifestID, "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}
	h.manifestsChanged()
	httputil.JSON(w, http.StatusOK, detail)
}

func providerLoadCode(message string) string {
	// The runner appends what the bundle does export.
	if strings.Contains(message, "no usable getStreams") {
		return httputil.CodeMissingStreamExport
	}
	switch message {
	case "":
		return ""
	case "download failed":
		return httputil.CodeBundleDownloadFailed
	case "invalid bundle filename":
		return httputil.CodeInvalidBundleFilename
	case "bundle hash changed":
		return httputil.CodeBundleHashChanged
	default:
		return httputil.CodeProviderLoadFailed
	}
}

func manifestErrorCode(message string) string {
	if message == "" {
		return ""
	}
	return httputil.CodeManifestSyncFailed
}
