package integrations

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/catalog"
)

const (
	WatchLocal   = 1
	WatchTrakt   = 2
	WatchSimkl   = 4
	WatchMDBList = 8
)

type watchImportKey struct{}

// WithWatchImport distinguishes the existing pull client's writes from local
// actions. Imported playback must not generate a local completion event.
func WithWatchImport(ctx context.Context, provider string) context.Context {
	return context.WithValue(ctx, watchImportKey{}, provider)
}

func (s *Store) watchedMovieOwner(ctx context.Context, listID int, id string) (int, error) {
	parsed, ok := catalog.ParseID(id)
	if !ok || parsed.Type != catalog.TypeMovie {
		return 0, nil
	}
	var owner int
	err := s.db.GetContext(ctx, &owner, `SELECT COALESCE(MAX(user_id),0) FROM user_lists
 WHERE id=? AND source='local' AND slug='watched'`, listID)
	return owner, err
}

type WatchedItem struct {
	EpisodeKey
	WatchedAt string `db:"watched_at" json:"watched_at"`
	Sources   int    `db:"sources" json:"-"`
}

// WatchChangeSink observes committed local changes. The durable outbox uses
// queueChange inside the transaction so an observer failure cannot lose a write.
type WatchChangeSink func(userID int, mediaID string, items []EpisodeKey, action string)

func (s *Store) notifyWatch(userID int, mediaID string, items []EpisodeKey, action string) {
	s.notifyOutbox()
	if s.WatchChangeSink != nil && len(items) > 0 {
		s.WatchChangeSink(userID, mediaID, items, action)
	}
}

func (s *Store) ListWatched(ctx context.Context, userID int, mediaID string) ([]WatchedItem, error) {
	return listWatched(ctx, s.db, userID, mediaID)
}

func listWatched(ctx context.Context, q sqlx.QueryerContext, userID int, mediaID string) ([]WatchedItem, error) {
	rows := []WatchedItem{}
	err := sqlx.SelectContext(ctx, q, &rows, `SELECT season,episode,watched_at,sources FROM watched_items
 WHERE user_id=? AND media_id=? AND deleted_at IS NULL ORDER BY season,episode`, userID, mediaID)
	return rows, err
}

// SIMKL dates before 2000 are normalized to the unknown sentinel.
// Trakt can report a real date even at that same instant.
const mergedDateSQL = `CASE
   WHEN deleted_at IS NOT NULL OR (watched_items.watched_at = '1970-01-01T00:00:01Z' AND (watched_items.sources & 2)=0) THEN excluded.watched_at
   WHEN excluded.watched_at = '1970-01-01T00:00:01Z' AND (excluded.sources & 2)=0 THEN watched_items.watched_at
   WHEN rtrim(excluded.watched_at,'Z') < rtrim(watched_items.watched_at,'Z') THEN excluded.watched_at
   ELSE watched_items.watched_at END`

const mergeWatchSQL = `
 INSERT INTO watched_items(user_id,media_id,season,episode,watched_at,sources,updated_at)
 SELECT ?1,?2,?3,?4,?5,?6,?7
 WHERE NOT ?8 OR NOT EXISTS (
   SELECT 1 FROM watch_progress JOIN watched_items USING(user_id,media_id,season,episode)
   WHERE user_id=?1 AND media_id=?2 AND season=?3 AND episode=?4 AND (
     (completed=1 AND deleted_at IS NULL) OR
     (deleted_at IS NOT NULL AND duration_seconds>0 AND position_seconds>=duration_seconds*?9)
   )
 )
 ON CONFLICT(user_id,media_id,season,episode) DO UPDATE SET
 sources=watched_items.sources | excluded.sources,
 watched_at=` + mergedDateSQL + `,
 deleted_at=NULL, updated_at=excluded.updated_at
 WHERE (deleted_at IS NULL OR excluded.sources=1 OR rtrim(excluded.watched_at,'Z') > rtrim(deleted_at,'Z'))
 AND (excluded.sources=1 OR deleted_at IS NOT NULL
 OR (watched_items.sources | excluded.sources) != watched_items.sources
 OR watched_items.watched_at != (` + mergedDateSQL + `))`

// Normalize to UTC. Strip the trailing Z for comparisons so a fractional
// timestamp sorts after the corresponding whole second.
func mergeWatch(ctx context.Context, tx *sqlx.Tx, userID int, id string, w WatchedItem, now string, threshold bool) (bool, error) {
	at, err := time.Parse(time.RFC3339, w.WatchedAt)
	if err != nil {
		return false, err
	}
	if w.Sources == WatchSimkl && at.Year() < 2000 {
		at = time.Unix(1, 0)
	}
	res, err := tx.ExecContext(ctx, mergeWatchSQL,
		userID, id, w.Season, w.Episode, at.UTC().Format(time.RFC3339Nano), w.Sources, now, threshold, CompletionThreshold)
	if err != nil {
		return false, err
	}
	count, err := res.RowsAffected()
	return count > 0, err
}

func (s *Store) UpsertWatched(ctx context.Context, userID int, id string, w WatchedItem) error {
	parsed, _ := catalog.ParseID(id)
	return s.upsertWatched(ctx, userID, ListItem{MediaID: id, MediaType: string(parsed.Type), TMDBID: parsed.TMDBID}, w)
}

func (s *Store) upsertWatched(ctx context.Context, userID int, item ListItem, w WatchedItem) error {
	id := item.MediaID
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	changed, err := mergeWatch(ctx, tx, userID, id, w, s.now().UTC().Format(time.RFC3339Nano), false)
	if err != nil {
		return err
	}
	if changed && w.EpisodeKey == (EpisodeKey{}) {
		_, err = syncMembership(ctx, tx, userID, item, true)
		if err != nil {
			return err
		}
	}
	if changed && w.Sources == WatchLocal {
		if err = s.queueChange(ctx, tx, userID, item, []EpisodeKey{w.EpisodeKey}, "history_add", s.now(), w.WatchedAt); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err == nil && changed && w.Sources == WatchLocal {
		s.notifyWatch(userID, id, []EpisodeKey{w.EpisodeKey}, "mark")
	}
	return err
}

func (s *Store) Unwatch(ctx context.Context, userID int, id string, key EpisodeKey) error {
	parsed, _ := catalog.ParseID(id)
	_, err := s.ChangeWatched(ctx, userID, ListItem{MediaID: id, MediaType: string(parsed.Type), TMDBID: parsed.TMDBID}, []EpisodeKey{key}, nil, "unmark")
	return err
}

// ChangeWatched commits a whole local scope and its list membership together.
// The bool reports whether an existing list entry was removed.
func (s *Store) ChangeWatched(ctx context.Context, userID int, item ListItem, keys, aired []EpisodeKey, action string) (bool, error) {
	if action != "mark" && action != "unmark" {
		return false, errors.New("invalid watch action")
	}
	if len(keys) == 0 {
		return false, nil
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	stamp := s.now().UTC()
	now := stamp.Format(time.RFC3339Nano)
	for _, key := range keys {
		if action == "mark" {
			_, err = mergeWatch(ctx, tx, userID, item.MediaID, WatchedItem{key, now, WatchLocal}, now, false)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE watch_progress SET completed=0
 WHERE user_id=? AND media_id=? AND season=? AND episode=? AND completed=1`, userID, item.MediaID, key.Season, key.Episode)
			if err != nil {
				return false, err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO watched_items(user_id,media_id,season,episode,watched_at,deleted_at,updated_at)
 VALUES(?,?,?,?,'1970-01-01T00:00:01Z',?,?)
 ON CONFLICT(user_id,media_id,season,episode) DO UPDATE SET deleted_at=excluded.deleted_at,updated_at=excluded.updated_at`, userID, item.MediaID, key.Season, key.Episode, now, now)
		}
		if err != nil {
			return false, err
		}
	}
	// Marking or unmarking a special says nothing about having watched the show.
	var removed bool
	if item.MediaType == "movie" || slices.ContainsFunc(keys, func(k EpisodeKey) bool { return k.Season > 0 }) {
		if removed, err = updateMembership(ctx, tx, userID, item, aired, action == "mark"); err != nil {
			return false, err
		}
	}
	op := "history_add"
	if action == "unmark" {
		op = "history_remove"
	}
	if err = s.queueChange(ctx, tx, userID, item, keys, op, stamp, now); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	s.notifyWatch(userID, item.MediaID, keys, action)
	return removed, nil
}

func updateMembership(ctx context.Context, tx *sqlx.Tx, userID int, item ListItem, aired []EpisodeKey, mark bool) (bool, error) {
	if mark && item.MediaType != "movie" {
		if len(aired) == 0 {
			return false, nil
		}
		rows, err := listWatched(ctx, tx, userID, item.MediaID)
		if err != nil {
			return false, err
		}
		seen := make(map[EpisodeKey]bool, len(rows))
		for _, row := range rows {
			seen[row.EpisodeKey] = true
		}
		for _, key := range aired {
			if !seen[key] {
				mark = false
				break
			}
		}
	}
	return syncMembership(ctx, tx, userID, item, mark)
}

func syncMembership(ctx context.Context, tx *sqlx.Tx, userID int, item ListItem, mark bool) (bool, error) {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO user_lists(user_id,slug,name,kind) VALUES(?,?,?,?)`, userID, DefaultWatchedSlug, DefaultWatchedName, KindWatched)
	if err != nil {
		return false, err
	}
	var listID int
	if err = tx.GetContext(ctx, &listID, `SELECT id FROM user_lists WHERE user_id=? AND source='local' AND slug='watched'`, userID); err != nil {
		return false, err
	}
	if mark {
		return false, upsertListItem(ctx, tx, listID, item)
	}
	_, removed, err := removeListItem(ctx, tx, listID, item.MediaID)
	return removed, err
}

// ReconcileSeries checks the current watch rows after the catalogue lookup.
// Only list membership changes here, so imports never generate push events.
func (s *Store) ReconcileSeries(ctx context.Context, userID int, item ListItem, aired []EpisodeKey) error {
	if len(aired) == 0 {
		return nil
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Acquire the SQLite writer before reading membership, just as local marks do.
	if _, err = tx.ExecContext(ctx, "UPDATE watched_items SET sources=sources WHERE 0"); err != nil {
		return err
	}
	if _, err = updateMembership(ctx, tx, userID, item, aired, true); err != nil {
		return err
	}
	return tx.Commit()
}
