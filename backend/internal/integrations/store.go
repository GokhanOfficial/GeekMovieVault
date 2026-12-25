package integrations

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/models"
)

// maxContinueCandidates bounds one continue-watching snapshot. There is one row
// per title, so reaching it takes five hundred different titles.
const maxContinueCandidates = 500

// Store provides SQLite persistence for watch_progress, user_lists,
// user_list_items, and user_integrations.
type Store struct {
	outboxWake      chan struct{}
	appLocks        *sync.Map
	clients         map[string]ClientCredentials
	secrets         *secretBox // nil stores credentials as plain text
	db              *sqlx.DB
	now             func() time.Time
	WatchChangeSink WatchChangeSink
}

// NewStore returns a Store backed by db.
func NewStore(db *sqlx.DB) *Store {
	return &Store{
		outboxWake: make(chan struct{}, 1),
		db:         db,
		now:        time.Now,
		appLocks:   new(sync.Map),
	}
}

// --- Watch Progress ---

func cleanSourceField(value string, limit int) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
	runes := []rune(strings.TrimSpace(value))
	return strings.TrimSpace(string(runes[:min(len(runes), limit)]))
}

// UpsertProgress inserts or updates one watch_progress row.
// When duration > 0 and position/duration >= 0.90, completed is automatically set true.
func (s *Store) UpsertProgress(ctx context.Context, p ProgressItem) (ProgressItem, error) {
	return s.UpsertProgressWithCatalog(ctx, p, ListItem{}, nil)
}

func (s *Store) UpsertProgressWithCatalog(ctx context.Context, p ProgressItem, item ListItem, aired []EpisodeKey) (ProgressItem, error) {
	if s == nil || s.db == nil {
		return ProgressItem{}, errors.New("database not initialized")
	}
	if p.PositionSeconds < 0 {
		p.PositionSeconds = 0
	}
	if p.DurationSeconds < 0 {
		p.DurationSeconds = 0
	}
	if p.MediaType == "movie" {
		p.Season = 0
		p.Episode = 0
	}
	if ShouldMarkCompleted(p.PositionSeconds, p.DurationSeconds) {
		p.Completed = true
	}
	p.Poster = models.SecureImageURL(p.Poster)
	p.Backdrop = models.SecureImageURL(p.Backdrop)

	p.SourceProvider = cleanSourceField(p.SourceProvider, 128)
	p.SourceQuality = cleanSourceField(p.SourceQuality, 32)
	p.SourceLang = cleanSourceField(p.SourceLang, 32)
	if p.SourceProvider == "" {
		p.SourceQuality, p.SourceLang = "", ""
	}

	completedInt := 0
	if p.Completed {
		completedInt = 1
	}

	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return ProgressItem{}, err
	}
	defer func() { _ = tx.Rollback() }()
	key := EpisodeKey{p.Season, p.Episode}
	// Use one high-resolution timestamp for both records. SQLite's
	// CURRENT_TIMESTAMP truncates rewatches to the previous whole second.
	stamp := s.now().UTC()
	crossed := false
	provider, _ := ctx.Value(watchImportKey{}).(string)
	if provider == "" && p.Completed && (p.MediaType == "movie" || p.Episode > 0) {
		now := stamp.Format(time.RFC3339Nano)
		crossed, err = mergeWatch(ctx, tx, p.UserID, p.MediaID, WatchedItem{key, now, WatchLocal}, now, true)
		if err != nil {
			return ProgressItem{}, err
		}
		if !crossed {
			// Preserve a live completion, but do not expose an end-of-playback
			// tick as completed after an explicit unmark.
			if err = tx.GetContext(ctx, &completedInt, `SELECT EXISTS(SELECT 1 FROM watched_items WHERE user_id=? AND media_id=? AND season=? AND episode=? AND deleted_at IS NULL)`, p.UserID, p.MediaID, p.Season, p.Episode); err != nil {
				return ProgressItem{}, err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `
 INSERT INTO watch_progress (
			user_id, media_id, media_type, season, episode,
			position_seconds, duration_seconds, completed,
			title, poster, backdrop, updated_at,
			source_provider, source_quality, source_lang, source_updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
		          ?, ?, ?, CASE WHEN ? != '' THEN CURRENT_TIMESTAMP END)
		ON CONFLICT(user_id, media_id, season, episode) DO UPDATE SET
			media_type       = excluded.media_type,
			position_seconds = excluded.position_seconds,
			duration_seconds = CASE
				WHEN excluded.duration_seconds > 0 THEN excluded.duration_seconds
				ELSE watch_progress.duration_seconds
			END,
			completed        = excluded.completed,
			title            = CASE WHEN excluded.title != '' THEN excluded.title ELSE watch_progress.title END,
			poster           = CASE WHEN excluded.poster != '' THEN excluded.poster ELSE watch_progress.poster END,
			backdrop         = CASE WHEN excluded.backdrop != '' THEN excluded.backdrop ELSE watch_progress.backdrop END,
			source_provider = CASE WHEN excluded.source_provider != '' THEN excluded.source_provider ELSE watch_progress.source_provider END,
			source_quality = CASE WHEN excluded.source_provider != '' THEN excluded.source_quality ELSE watch_progress.source_quality END,
			source_lang = CASE WHEN excluded.source_provider != '' THEN excluded.source_lang ELSE watch_progress.source_lang END,
			source_updated_at = CASE WHEN excluded.source_provider != '' THEN CURRENT_TIMESTAMP ELSE watch_progress.source_updated_at END,
			updated_at       = excluded.updated_at`,
		p.UserID, p.MediaID, p.MediaType, p.Season, p.Episode,
		p.PositionSeconds, p.DurationSeconds, completedInt,
		p.Title, p.Poster, p.Backdrop, stamp.Format("2006-01-02 15:04:05.000000000"),
		p.SourceProvider, p.SourceQuality, p.SourceLang, p.SourceProvider,
	)
	if err != nil {
		return ProgressItem{}, fmt.Errorf("upsert watch_progress: %w", err)
	}

	var saved ProgressItem
	err = tx.GetContext(ctx, &saved, `
		SELECT user_id, media_id, media_type, season, episode,
		       position_seconds, duration_seconds, completed,
		       title, poster, backdrop, updated_at,
		       source_provider, source_quality, source_lang, source_updated_at
		FROM watch_progress
		WHERE user_id = ? AND media_id = ? AND season = ? AND episode = ?`,
		p.UserID, p.MediaID, p.Season, p.Episode,
	)
	if err != nil {
		return ProgressItem{}, fmt.Errorf("read watch_progress: %w", err)
	}
	if crossed {
		item.MediaID, item.MediaType, item.Title, item.Poster = saved.MediaID, saved.MediaType, saved.Title, saved.Poster
		if err = s.queueChange(ctx, tx, p.UserID, item, []EpisodeKey{key}, "history_add", stamp, stamp.Format(time.RFC3339Nano)); err != nil {
			return ProgressItem{}, err
		}

		if _, err = updateMembership(ctx, tx, p.UserID, item, aired, true); err != nil {
			return ProgressItem{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return ProgressItem{}, err
	}
	if crossed {
		s.notifyWatch(p.UserID, p.MediaID, []EpisodeKey{key}, "mark")
	}
	saved.ProgressPercent = ComputeProgressPercent(saved.PositionSeconds, saved.DurationSeconds, saved.Completed)
	return saved, nil
}

// ListContinueWatching returns the latest progress row per media_id for userID,
// ordered by updated_at DESC. Completed movies are excluded (they live in Watched),
// whereas series/anime keep their latest episode even if completed so callers
// can offer a direct jump to the next episode.
func (s *Store) ListContinueWatching(ctx context.Context, userID int, limit int) ([]ProgressItem, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	return s.listContinue(ctx, userID, limit)
}

// ListContinueCandidates is ListContinueWatching without the page size.
//
// Whether a completed episode was the last one is catalogue knowledge and cannot be
// a WHERE clause, so a caller that drops finished series has to choose its page
// AFTER that decision: a SQL LIMIT would spend slots on titles that are then
// removed, and return a short page with more titles behind it.
func (s *Store) ListContinueCandidates(ctx context.Context, userID int) ([]ProgressItem, error) {
	return s.listContinue(ctx, userID, maxContinueCandidates)
}

func (s *Store) listContinue(ctx context.Context, userID int, limit int) ([]ProgressItem, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("database not initialized")
	}

	var rows []ProgressItem
	err := s.db.SelectContext(ctx, &rows, `
		WITH ranked AS (
			SELECT user_id, media_id, media_type, season, episode,
			       position_seconds, duration_seconds, completed,
			       title, poster, backdrop, updated_at,
			       source_provider, source_quality, source_lang, source_updated_at,
			       ROW_NUMBER() OVER (
			           PARTITION BY media_id
			           -- A finished special does not move the series on: it stands
			           -- for the title only when there is nothing else.
			           ORDER BY completed = 1 AND season = 0 AND episode > 0,
			                    updated_at DESC, season DESC, episode DESC
			       ) AS rn
			FROM watch_progress
			WHERE user_id = ?
		)
		SELECT user_id, media_id, media_type, season, episode,
		       position_seconds, duration_seconds, completed,
		       title, poster, backdrop, updated_at,
		       source_provider, source_quality, source_lang, source_updated_at
		FROM ranked
		WHERE rn = 1
		  AND NOT (media_type = 'movie' AND completed = 1)
		ORDER BY updated_at DESC
		LIMIT ?`,
		userID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list continue watching: %w", err)
	}
	if rows == nil {
		rows = []ProgressItem{}
	}
	for i := range rows {
		rows[i].ProgressPercent = ComputeProgressPercent(rows[i].PositionSeconds, rows[i].DurationSeconds, rows[i].Completed)
		rows[i].Poster = models.SecureImageURL(rows[i].Poster)
		rows[i].Backdrop = models.SecureImageURL(rows[i].Backdrop)
	}
	return rows, nil
}

// GetMediaProgress returns all progress rows for (userID, mediaID),
// ordered newest first.
func (s *Store) GetMediaProgress(ctx context.Context, userID int, mediaID string) ([]ProgressItem, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("database not initialized")
	}

	var rows []ProgressItem
	err := s.db.SelectContext(ctx, &rows, `
		SELECT user_id, media_id, media_type, season, episode,
		       position_seconds, duration_seconds, completed,
		       title, poster, backdrop, updated_at,
		       source_provider, source_quality, source_lang, source_updated_at
		FROM watch_progress
		WHERE user_id = ? AND media_id = ?
		ORDER BY updated_at DESC, season DESC, episode DESC`,
		userID, mediaID,
	)
	if err != nil {
		return nil, fmt.Errorf("get media progress: %w", err)
	}
	if rows == nil {
		rows = []ProgressItem{}
	}
	for i := range rows {
		rows[i].ProgressPercent = ComputeProgressPercent(rows[i].PositionSeconds, rows[i].DurationSeconds, rows[i].Completed)
		rows[i].Poster = models.SecureImageURL(rows[i].Poster)
		rows[i].Backdrop = models.SecureImageURL(rows[i].Backdrop)
	}
	return rows, nil
}

// DeleteProgress removes watch_progress rows for (userID, mediaID), optionally
// scoped to a specific season or season+episode.
func (s *Store) DeleteProgress(ctx context.Context, userID int, mediaID string, season, episode *int) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("database not initialized")
	}

	query := "DELETE FROM watch_progress WHERE user_id = ? AND media_id = ?"
	args := []any{userID, mediaID}
	if season != nil {
		query += " AND season = ?"
		args = append(args, *season)
	}
	if episode != nil {
		query += " AND episode = ?"
		args = append(args, *episode)
	}

	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("delete watch_progress: %w", err)
	}
	return res.RowsAffected()
}

// HydrateMetadata commits the list and progress updates for one title
// together, after its network lookup has completed.
func (s *Store) HydrateMetadata(ctx context.Context, userID int, lists []ListItem, progress []ProgressItem, item catalog.MediaItem) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, li := range lists {
		if err := updateListItemMetadata(ctx, tx, li.ListID, li.MediaID, item.Title, item.Poster, item.Year, item.VoteAverage); err != nil {
			return err
		}
	}
	for _, p := range progress {
		if err := updateProgressArtwork(ctx, tx, userID, p.MediaID, p.Season, p.Episode, item.Title, item.Poster, item.Backdrop); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateProgressArtwork fills missing title, poster, and backdrop on a
// watch_progress row without altering updated_at ordering.
func (s *Store) UpdateProgressArtwork(ctx context.Context, userID int, mediaID string, season, episode int, title, poster, backdrop string) error {
	if s == nil || s.db == nil {
		return errors.New("database not initialized")
	}
	return updateProgressArtwork(ctx, s.db, userID, mediaID, season, episode, title, poster, backdrop)
}

func updateProgressArtwork(ctx context.Context, db sqlx.ExecerContext, userID int, mediaID string, season, episode int, title, poster, backdrop string) error {
	title = strings.TrimSpace(title)
	poster = models.SecureImageURL(poster)
	backdrop = models.SecureImageURL(backdrop)
	if mediaID == "" || (title == "" && poster == "" && backdrop == "") {
		return nil
	}
	_, err := db.ExecContext(ctx, `
		UPDATE watch_progress
		SET title    = CASE WHEN title = '' AND ? != '' THEN ? ELSE title END,
		    poster   = CASE WHEN poster = '' AND ? != '' THEN ? ELSE poster END,
		    backdrop = CASE WHEN backdrop = '' AND ? != '' THEN ? ELSE backdrop END
		WHERE user_id = ? AND media_id = ? AND season = ? AND episode = ?`,
		title, title, poster, poster, backdrop, backdrop,
		userID, mediaID, season, episode,
	)
	if err != nil {
		return fmt.Errorf("update watch_progress artwork: %w", err)
	}
	return nil
}

// ListMissingArtworkProgress returns up to limit watch_progress rows for userID
// that are missing title, poster, or backdrop metadata.
func (s *Store) ListMissingArtworkProgress(ctx context.Context, userID int, limit int) ([]ProgressItem, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("database not initialized")
	}
	if limit <= 0 {
		limit = 50
	}
	var rows []ProgressItem
	err := s.db.SelectContext(ctx, &rows, `
		SELECT user_id, media_id, media_type, season, episode,
		       position_seconds, duration_seconds, completed,
		       title, poster, backdrop, updated_at
		FROM watch_progress
		WHERE user_id = ? AND (poster = '' OR backdrop = '' OR title = '')
		ORDER BY updated_at DESC
		LIMIT ?`,
		userID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list missing artwork progress: %w", err)
	}
	if rows == nil {
		rows = []ProgressItem{}
	}
	return rows, nil
}
