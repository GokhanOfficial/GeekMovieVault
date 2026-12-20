package integrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jmoiron/sqlx"
	"golang.org/x/sync/singleflight"
)

var errNoActivity = errors.New("activity unchanged")

// Services are constructed per request. Share flights across requests, scoped
// to the actual database as well as the user and provider.
var syncFlights singleflight.Group
var syncSlots = make(chan struct{}, 2)

type syncResponse struct {
	status  IntegrationStatus
	summary SyncSummary
}

func (s *Service) SyncProvider(ctx context.Context, userID int, provider string) (IntegrationStatus, SyncSummary, error) {
	if err := ctx.Err(); err != nil {
		return EmptyStatus(provider), SyncSummary{}, err
	}
	if !ValidProvider(provider) {
		return EmptyStatus(provider), SyncSummary{}, ErrInvalidProvider
	}
	key := fmt.Sprintf("%p/%d/%s", s.Store.db, userID, provider)
	result := syncFlights.DoChan(key, func() (any, error) {
		base := s.SyncBase
		if base == nil {
			base = context.Background()
		}
		flight, cancel := context.WithTimeout(base, 10*time.Minute)
		defer cancel()
		select {
		case syncSlots <- struct{}{}:
		case <-flight.Done():
			return syncResponse{status: EmptyStatus(provider)}, flight.Err()
		}
		ctx := s.Store.quotaContext(WithWatchImport(flight, provider), userID, provider)
		status, sum, err := func() (IntegrationStatus, SyncSummary, error) {
			defer func() { <-syncSlots }()
			return s.syncProvider(ctx, userID, provider)
		}()
		// Reconcile committed chunks even if a later chunk or the snapshot failed.
		if len(sum.changedSeries) > 0 && s.SeriesChanged != nil && flight.Err() == nil {
			s.SeriesChanged(flight, userID, sum.changedSeries)
		}
		return syncResponse{status, sum}, err
	})
	select {
	case <-ctx.Done():
		return EmptyStatus(provider), SyncSummary{}, ctx.Err()
	case r := <-result:
		v := r.Val.(syncResponse)
		return v.status, v.summary, r.Err
	}
}

type activity map[string]json.RawMessage

func (a activity) stamp(bucket, key string) string {
	if bucket != "" {
		var sub activity
		_ = json.Unmarshal(a[bucket], &sub)
		a = sub
	}
	var stamp string
	_ = json.Unmarshal(a[key], &stamp)
	return stamp
}

type pullResult struct {
	Pulled    int      `json:"pulled"`
	Pushed    int      `json:"pushed"`
	Warnings  []string `json:"warnings,omitempty"`
	Episodes  int      `json:"pulled_episodes"`
	Movies    int      `json:"pulled_movies"`
	Added     int      `json:"watchlist_added"`
	Removed   int      `json:"watchlist_removed"`
	Unmatched int      `json:"unmatched"`
	Duration  int64    `json:"duration_ms"`
}
type historyItem struct {
	item  *ListItem
	watch WatchedItem
}
type unmatched struct{ key, title, reason string }
type remoteKey struct {
	Bucket string
	Key    string `db:"remote_key"`
}
type pullBatch struct {
	simklHistory   map[string]bool
	simklFallbacks int
	warnings       []string
	history        []historyItem
	missing        []unmatched
	// A nil item means that the title left plantowatch in a delta.
	changes map[remoteKey]*ListItem
	// A complete set of remote IDs for buckets requiring deletion reconciliation.
	present map[string]map[string]bool
}

func (b *pullBatch) add(item *ListItem, key EpisodeKey, date string, bit int) {
	at, err := time.Parse(time.RFC3339, date)
	if err != nil || bit == WatchSimkl && at.Year() < 2000 {
		date = "1970-01-01T00:00:01Z"
	} else {
		date = at.UTC().Format(time.RFC3339Nano)
	}
	b.history = append(b.history, historyItem{item, WatchedItem{key, date, bit}})
}

func (s *Service) pull(ctx context.Context, cfg IntegrationConfig, listID int, sum *SyncSummary) error {
	if cfg.APIKey == "" || cfg.AccessToken == "" {
		return ErrNotConfigured
	}
	var previous string
	err := s.Store.db.GetContext(ctx, &previous, `SELECT COALESCE(activities_json,'') FROM integration_sync_state WHERE user_id=? AND provider=?`, cfg.UserID, cfg.Provider)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var old, cur activity
	if previous != "" {
		if err = json.Unmarshal([]byte(previous), &old); err != nil {
			return err
		}
	}
	full := old == nil
	if full {
		key := pullAccount{s.Store.db, cfg.UserID, cfg.Provider}
		if _, loaded := initialPulls.LoadOrStore(key, true); !loaded {
			defer initialPulls.Delete(key)
		}
	}
	path := "/sync/activities"
	if cfg.Provider == ProviderTrakt {
		path = "/sync/last_activities"
	}
	var snapshot json.RawMessage
	if _, err = s.fetch(ctx, cfg, path, &snapshot); err != nil {
		return err
	}
	if err = json.Unmarshal(snapshot, &cur); err != nil {
		return err
	}
	if v, ok := cur["all"]; !ok || (string(v) != "null" && cur.stamp("", "all") == "") {
		return errors.New("missing activities.all")
	}
	sum.Username = cfg.Username
	if !full && cur.stamp("", "all") == old.stamp("", "all") {
		return errNoActivity
	}
	batch := pullBatch{changes: make(map[remoteKey]*ListItem), present: make(map[string]map[string]bool)}
	if cfg.Provider == ProviderTrakt {
		err = s.pullTrakt(ctx, cfg, old, cur, &batch, sum)
	} else {
		err = s.pullSimkl(ctx, cfg, old, cur, &batch)
	}
	if err != nil {
		if len(batch.warnings) > 0 {
			// Retain only validated additions on a failed page. Do not advance the cursor.
			batch.history = nil
			batch.missing = nil
			batch.present = nil
			for k, item := range batch.changes {
				if item == nil {
					delete(batch.changes, k)
				}
			}
			if saveErr := s.Store.applyPull(ctx, cfg, listID, batch, nil, false, sum); saveErr != nil {
				return errors.Join(err, saveErr)
			}
		}
		return err
	}
	if username, settingsErr := s.settings(ctx, cfg); settingsErr != nil {
		slog.Warn("provider settings unavailable", "provider", cfg.Provider, "user_id", cfg.UserID, "err", SanitizeError(settingsErr, cfg.APIKey, cfg.APISecret, cfg.AccessToken, cfg.RefreshToken))
	} else {
		sum.Username = username
	}
	return s.Store.applyPull(ctx, cfg, listID, batch, snapshot, full, sum)
}

func (s *Store) savePullState(ctx context.Context, db sqlx.ExecerContext, cfg IntegrationConfig, snapshot json.RawMessage, full bool, result pullResult, start time.Time) error {
	now := s.now().UTC()
	result.Duration = now.Sub(start).Milliseconds()
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	// A failed page may retain additions and warnings, but is not a successful check.
	if snapshot == nil && !full {
		_, err = db.ExecContext(ctx, "UPDATE integration_sync_state SET last_result_json=? WHERE user_id=? AND provider=?", string(data), cfg.UserID, cfg.Provider)
		return err
	}
	stamp := now.Format(time.RFC3339Nano)
	_, err = db.ExecContext(ctx, `INSERT INTO integration_sync_state(user_id,provider,activities_json,last_full_sync_at,last_checked_at,last_result_json)
 VALUES(?,?,NULLIF(?,''),CASE WHEN ? THEN ? END,?,?)
 ON CONFLICT(user_id,provider) DO UPDATE SET
 activities_json=COALESCE(excluded.activities_json,activities_json),
 last_full_sync_at=COALESCE(excluded.last_full_sync_at,last_full_sync_at),
 last_checked_at=excluded.last_checked_at,last_result_json=excluded.last_result_json`, cfg.UserID, cfg.Provider, string(snapshot), full, stamp, stamp, string(data))
	return err
}

func (s *Store) applyPull(ctx context.Context, cfg IntegrationConfig, listID int, b pullBatch, snapshot json.RawMessage, full bool, sum *SyncSummary) error {
	result := pullResult{Warnings: b.warnings}
	if b.simklFallbacks > 0 {
		result.Warnings = append(result.Warnings, fmt.Sprintf("%d bölüm SIMKL numarasıyla eşlendi", b.simklFallbacks))
	}
	// Earlier chunks can survive a failed run. Replaying them is idempotent
	// and only the final transaction advances the activity cursor.
	sum.changedSeries = make(map[string]ListItem)
	for entries := range slices.Chunk(b.history, 1000) {
		if err := s.mergeChunk(ctx, cfg, entries, &result, sum.changedSeries); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now().UTC().Format(time.RFC3339Nano)
	if len(b.missing) > 0 {
		save, err := tx.PrepareContext(ctx, `INSERT INTO sync_unmatched(user_id,provider,remote_key,title,reason,seen_at)
 VALUES(?,?,?,?,?,?) ON CONFLICT(user_id,provider,remote_key) DO UPDATE SET
 title=excluded.title,reason=excluded.reason,seen_at=excluded.seen_at`)
		if err != nil {
			return err
		}
		defer save.Close()
		for _, m := range b.missing {
			if _, err = save.ExecContext(ctx, cfg.UserID, cfg.Provider, m.key, m.title, m.reason, now); err != nil {
				return err
			}
			result.Unmatched++
		}
	}
	for id, hasHistory := range b.simklHistory {
		query := "DELETE FROM simkl_history_titles WHERE user_id=? AND media_id=?"
		if hasHistory {
			query = "INSERT OR IGNORE INTO simkl_history_titles(user_id,media_id) VALUES(?,?)"
		}
		if _, err = tx.ExecContext(ctx, query, cfg.UserID, id); err != nil {
			return err
		}
	}
	if err = b.mirror(ctx, tx, cfg, listID, &result); err != nil {
		return err
	}
	result.Pulled = result.Episodes + result.Movies + result.Added
	if full {
		result.Pushed, err = s.queueInitial(ctx, tx, cfg, listID)
		if err != nil {
			return err
		}
	}
	if err = s.savePullState(ctx, tx, cfg, snapshot, full, result, sum.SyncedAt); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Initial pushes and deferred removals are now visible.
	if full {
		s.notifyOutbox()
	}
	sum.Watched = result.Movies + result.Episodes
	sum.Watchlist = result.Added
	return nil
}

func (s *Store) mergeChunk(ctx context.Context, cfg IntegrationConfig, entries []historyItem, result *pullResult, series map[string]ListItem) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now().UTC().Format(time.RFC3339Nano)

	// Reserve the writer before checking whether each row was live. A source
	// bit or earlier timestamp alone is not a newly imported watch.
	if _, err = tx.ExecContext(ctx, "UPDATE watched_items SET sources=sources WHERE 0"); err != nil {
		return err
	}
	live, err := tx.PrepareContext(ctx, `SELECT EXISTS(SELECT 1 FROM watched_items WHERE user_id=? AND media_id=? AND season=? AND episode=? AND deleted_at IS NULL)`)
	if err != nil {
		return err
	}
	defer live.Close()
	changedSeries := make(map[string]ListItem)
	merge, err := tx.PrepareContext(ctx, mergeWatchSQL)
	if err != nil {
		return err
	}
	defer merge.Close()
	for _, entry := range entries {
		w := entry.watch
		var existed bool
		if err = live.QueryRowContext(ctx, cfg.UserID, entry.item.MediaID, w.Season, w.Episode).Scan(&existed); err != nil {
			return err
		}
		res, err := merge.ExecContext(ctx, cfg.UserID, entry.item.MediaID, w.Season, w.Episode, w.WatchedAt, w.Sources, now, false, CompletionThreshold)
		if err != nil {
			return err
		}
		changed, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if changed == 0 {
			continue
		}
		if entry.item.MediaType == "movie" {
			if _, err = syncMembership(ctx, tx, cfg.UserID, *entry.item, true); err != nil {
				return err
			}
			if !existed {
				result.Movies++
			}
		} else {
			// A second source or a newer timestamp cannot change membership.
			if !existed {
				changedSeries[entry.item.MediaID] = *entry.item
				result.Episodes++
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for id, item := range changedSeries {
		series[id] = item
	}
	return nil
}

// Remove only entries previously seen in this provider's mirror. First pulls
// must preserve local-only titles for the later outbound merge.
func (b *pullBatch) mirror(ctx context.Context, tx *sqlx.Tx, cfg IntegrationConfig, listID int, result *pullResult) error {
	if len(b.changes) == 0 && len(b.present) == 0 {
		return nil
	}
	// Claim the SQLite writer before reading the old set, so a concurrent
	// progress tick cannot invalidate a deferred read transaction.
	if _, err := tx.ExecContext(ctx, "UPDATE user_lists SET updated_at=CURRENT_TIMESTAMP WHERE id=?", listID); err != nil {
		return err
	}
	dropRemote, err := tx.PrepareContext(ctx, `DELETE FROM sync_watchlist WHERE user_id=? AND provider=? AND bucket=? AND remote_key=?`)
	if err != nil {
		return err
	}
	defer dropRemote.Close()
	addRemote, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO sync_watchlist(user_id,provider,bucket,remote_key,media_id) VALUES(?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer addRemote.Close()
	addLocal, err := tx.PrepareContext(ctx, `INSERT INTO user_list_items(list_id,media_id,media_type,imdb_id,tmdb_id,title,year)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT(list_id,media_id) DO NOTHING`)
	if err != nil {
		return err
	}
	defer addLocal.Close()
	dropLocal, err := tx.PrepareContext(ctx, `DELETE FROM user_list_items WHERE list_id=?1 AND media_id=?2
 AND NOT EXISTS (SELECT 1 FROM sync_watchlist m JOIN user_integrations i USING(user_id,provider)
 WHERE m.user_id=?3 AND m.media_id=?2 AND i.access_token!='')`)
	if err != nil {
		return err
	}
	defer dropLocal.Close()
	var prev []struct {
		remoteKey
		MediaID string `db:"media_id"`
	}
	if err := tx.SelectContext(ctx, &prev, `SELECT bucket,remote_key,media_id FROM sync_watchlist WHERE user_id=? AND provider=?`, cfg.UserID, cfg.Provider); err != nil {
		return err
	}
	remove := map[string]bool{}
	for _, p := range prev {
		current, replace := b.present[p.Bucket]
		item, changed := b.changes[p.remoteKey]
		if (replace && !current[p.Key]) || (changed && (item == nil || item.MediaID != p.MediaID)) {
			if _, err := dropRemote.ExecContext(ctx, cfg.UserID, cfg.Provider, p.Bucket, p.Key); err != nil {
				return err
			}
			remove[p.MediaID] = true
		}
	}
	for k, item := range b.changes {
		if item == nil {
			continue
		}
		delete(remove, item.MediaID)
		_, err := addRemote.ExecContext(ctx, cfg.UserID, cfg.Provider, k.Bucket, k.Key, item.MediaID)
		if err != nil {
			return err
		}
		res, err := addLocal.ExecContext(ctx, listID, item.MediaID, item.MediaType, item.IMDbID, item.TMDBID, item.Title, item.Year)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		result.Added += int(n)
	}
	for id := range remove {
		res, err := dropLocal.ExecContext(ctx, listID, id, cfg.UserID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		result.Removed += int(n)
	}
	return nil
}
