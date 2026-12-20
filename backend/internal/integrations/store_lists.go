package integrations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/models"
)

// --- User Lists & List Items ---

// EnsureDefaultLists guarantees the local watchlist ("Daha Sonra İzle") and
// watched ("İzlenenler") lists exist for userID.
func (s *Store) EnsureDefaultLists(ctx context.Context, userID int) (UserList, UserList, error) {
	if s == nil || s.db == nil {
		return UserList{}, UserList{}, errors.New("database not initialized")
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_lists (user_id, slug, name, kind, source, external_id)
		VALUES (?, ?, ?, ?, 'local', ''),
		       (?, ?, ?, ?, 'local', '')
		ON CONFLICT(user_id, source, slug) DO NOTHING`,
		userID, DefaultWatchlistSlug, DefaultWatchlistName, KindWatchlist,
		userID, DefaultWatchedSlug, DefaultWatchedName, KindWatched,
	)
	if err != nil {
		return UserList{}, UserList{}, fmt.Errorf("ensure default lists: %w", err)
	}

	var rows []UserList
	err = s.db.SelectContext(ctx, &rows, `
		SELECT l.id, l.user_id, l.slug, l.name, l.kind, l.source, l.external_id,
		       l.created_at, l.updated_at,
		       COUNT(i.media_id) AS item_count
		FROM user_lists l
		LEFT JOIN user_list_items i ON i.list_id = l.id
		WHERE l.user_id = ? AND l.source = 'local' AND l.slug IN (?, ?)
		GROUP BY l.id`,
		userID, DefaultWatchlistSlug, DefaultWatchedSlug,
	)
	if err != nil {
		return UserList{}, UserList{}, fmt.Errorf("read default lists: %w", err)
	}

	var watchlist, watched UserList
	for _, r := range rows {
		switch r.Slug {
		case DefaultWatchlistSlug:
			watchlist = r
		case DefaultWatchedSlug:
			watched = r
		}
	}
	return watchlist, watched, nil
}

// ListUserLists ensures default lists exist and returns all local and synced
// lists owned by userID with accurate item counts.
func (s *Store) ListUserLists(ctx context.Context, userID int) ([]UserList, error) {
	if _, _, err := s.EnsureDefaultLists(ctx, userID); err != nil {
		return nil, err
	}

	var lists []UserList
	err := s.db.SelectContext(ctx, &lists, `
		SELECT l.id, l.user_id, l.slug, l.name, l.kind, l.source, l.external_id,
		       l.created_at, l.updated_at,
		       COUNT(i.media_id) AS item_count
		FROM user_lists l
		LEFT JOIN user_list_items i ON i.list_id = l.id
		WHERE l.user_id = ?
		GROUP BY l.id
		ORDER BY
			CASE l.source WHEN 'local' THEN 0 ELSE 1 END,
			CASE l.kind WHEN 'watchlist' THEN 0 WHEN 'watched' THEN 1 ELSE 2 END,
			l.source ASC,
			LOWER(l.name) ASC`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list user_lists: %w", err)
	}
	if lists == nil {
		lists = []UserList{}
	}
	return lists, nil
}

// GetUserList resolves listRef by numeric list ID OR by system slug
// ("watchlist" / "watched"). Returns ErrNotFound if absent or owned by another user.
func (s *Store) GetUserList(ctx context.Context, userID int, listRef string) (UserList, error) {
	if s == nil || s.db == nil {
		return UserList{}, errors.New("database not initialized")
	}

	ref := strings.TrimSpace(listRef)
	if ref == "" {
		return UserList{}, ErrNotFound
	}

	if ref == DefaultWatchlistSlug || ref == DefaultWatchedSlug {
		watchlist, watched, err := s.EnsureDefaultLists(ctx, userID)
		if err != nil {
			return UserList{}, err
		}
		if ref == DefaultWatchlistSlug {
			return watchlist, nil
		}
		return watched, nil
	}

	id, err := strconv.Atoi(ref)
	if err != nil || id <= 0 {
		return UserList{}, ErrNotFound
	}

	var list UserList
	err = s.db.GetContext(ctx, &list, `
		SELECT l.id, l.user_id, l.slug, l.name, l.kind, l.source, l.external_id,
		       l.created_at, l.updated_at,
		       COUNT(i.media_id) AS item_count
		FROM user_lists l
		LEFT JOIN user_list_items i ON i.list_id = l.id
		WHERE l.id = ? AND l.user_id = ?
		GROUP BY l.id`,
		id, userID,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return UserList{}, ErrNotFound
		}
		return UserList{}, fmt.Errorf("get user_list: %w", err)
	}
	return list, nil
}

// CreateCustomList creates a new local custom collection for userID.
func (s *Store) CreateCustomList(ctx context.Context, userID int, name string) (UserList, error) {
	if s == nil || s.db == nil {
		return UserList{}, errors.New("database not initialized")
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return UserList{}, fmt.Errorf("%w: list name must be 1..120 characters", ErrInvalidInput)
	}

	baseSlug := Slugify(name)
	if baseSlug == DefaultWatchlistSlug || baseSlug == DefaultWatchedSlug {
		baseSlug = baseSlug + "-collection"
	}

	slug := baseSlug
	for attempt := 2; attempt <= 50; attempt++ {
		var exists int
		if err := s.db.GetContext(ctx, &exists,
			"SELECT COUNT(*) FROM user_lists WHERE user_id = ? AND source = 'local' AND slug = ?",
			userID, slug); err != nil {
			return UserList{}, fmt.Errorf("check slug uniqueness: %w", err)
		}
		if exists == 0 {
			break
		}
		slug = fmt.Sprintf("%s-%d", baseSlug, attempt)
	}

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO user_lists (user_id, slug, name, kind, source, external_id)
		VALUES (?, ?, ?, ?, 'local', '')`,
		userID, slug, name, KindCollection,
	)
	if err != nil {
		return UserList{}, fmt.Errorf("create custom list: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return UserList{}, fmt.Errorf("read created list id: %w", err)
	}
	return s.GetUserList(ctx, userID, strconv.FormatInt(id, 10))
}

// UpsertExternalList creates or updates a synced external collection for userID.
func (s *Store) UpsertExternalList(ctx context.Context, userID int, source, kind, externalID, slug, name string) (UserList, error) {
	if s == nil || s.db == nil {
		return UserList{}, errors.New("database not initialized")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Koleksiyon"
	}
	slug = strings.TrimSpace(slug)
	if slug == "" {
		slug = Slugify(name)
	}
	if externalID != "" {
		slug = slug + "-" + Slugify(externalID)
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_lists (user_id, slug, name, kind, source, external_id, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, source, slug) DO UPDATE SET
			name        = excluded.name,
			kind        = excluded.kind,
			external_id = excluded.external_id,
			updated_at  = CURRENT_TIMESTAMP`,
		userID, slug, name, kind, source, externalID,
	)
	if err != nil {
		return UserList{}, fmt.Errorf("upsert external list: %w", err)
	}

	var list UserList
	err = s.db.GetContext(ctx, &list, `
		SELECT l.id, l.user_id, l.slug, l.name, l.kind, l.source, l.external_id,
		       l.created_at, l.updated_at,
		       COUNT(i.media_id) AS item_count
		FROM user_lists l
		LEFT JOIN user_list_items i ON i.list_id = l.id
		WHERE l.user_id = ? AND l.source = ? AND l.slug = ?
		GROUP BY l.id`,
		userID, source, slug,
	)
	if err != nil {
		return UserList{}, fmt.Errorf("read external list: %w", err)
	}
	return list, nil
}

// DeleteUserList deletes a custom collection owned by userID.
// Refuses deleting the protected system local watchlist or watched lists.
func (s *Store) DeleteUserList(ctx context.Context, userID, listID int) error {
	if s == nil || s.db == nil {
		return errors.New("database not initialized")
	}

	list, err := s.GetUserList(ctx, userID, strconv.Itoa(listID))
	if err != nil {
		return err
	}
	if list.Source == SourceLocal && (list.Kind == KindWatchlist || list.Kind == KindWatched) {
		return ErrProtectedList
	}

	_, err = s.db.ExecContext(ctx, "DELETE FROM user_lists WHERE id = ? AND user_id = ?", listID, userID)
	if err != nil {
		return fmt.Errorf("delete user_list: %w", err)
	}
	return nil
}

// ListItems returns all items in listID ordered by added_at DESC.
func (s *Store) ListItems(ctx context.Context, listID int) ([]ListItem, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("database not initialized")
	}
	var items []ListItem
	err := s.db.SelectContext(ctx, &items, `
		SELECT list_id, media_id, media_type, imdb_id, tmdb_id,
		       title, poster, year, vote_average, added_at
		FROM user_list_items
		WHERE list_id = ?
		ORDER BY added_at DESC`,
		listID,
	)
	if err != nil {
		return nil, fmt.Errorf("list user_list_items: %w", err)
	}
	if items == nil {
		items = []ListItem{}
	}
	for i := range items {
		items[i].Poster = models.SecureImageURL(items[i].Poster)
	}
	return items, nil
}

// UpsertListItem adds or updates one item in listID.
func (s *Store) UpsertListItem(ctx context.Context, listID int, item ListItem) error {
	if s == nil || s.db == nil {
		return errors.New("database not initialized")
	}
	owner, err := s.watchedMovieOwner(ctx, listID, item.MediaID)
	if err != nil {
		return err
	}
	if owner != 0 {
		item.MediaType = "movie"
		provider, _ := ctx.Value(watchImportKey{}).(string)
		if provider != "" {
			// Unknown import providers have no assigned source bit yet.
			var source int
			switch provider {
			case ProviderTrakt:
				source = WatchTrakt
			case ProviderSimkl:
				source = WatchSimkl
			case ProviderMDBList:
				source = WatchMDBList
			}
			// Legacy title-only pulls have no reliable watch timestamp.
			return s.upsertWatched(ctx, owner, item, WatchedItem{WatchedAt: "1970-01-01T00:00:01Z", Sources: source})
		}
		_, err = s.ChangeWatched(ctx, owner, item, []EpisodeKey{{}}, nil, "mark")
		return err
	}
	_, err = s.changeList(ctx, listID, item, false)
	return err
}

func upsertListItem(ctx context.Context, db sqlx.ExecerContext, listID int, item ListItem) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO user_list_items (
			list_id, media_id, media_type, imdb_id, tmdb_id,
			title, poster, year, vote_average, added_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(list_id, media_id) DO UPDATE SET
			media_type   = excluded.media_type,
			imdb_id      = CASE WHEN excluded.imdb_id != '' THEN excluded.imdb_id ELSE user_list_items.imdb_id END,
			tmdb_id      = CASE WHEN excluded.tmdb_id > 0 THEN excluded.tmdb_id ELSE user_list_items.tmdb_id END,
			title        = CASE WHEN excluded.title != '' THEN excluded.title ELSE user_list_items.title END,
			poster       = CASE WHEN excluded.poster != '' THEN excluded.poster ELSE user_list_items.poster END,
			year         = CASE WHEN excluded.year != '' THEN excluded.year ELSE user_list_items.year END,
			vote_average = CASE WHEN excluded.vote_average > 0 THEN excluded.vote_average ELSE user_list_items.vote_average END`,
		listID, item.MediaID, item.MediaType, item.IMDbID, item.TMDBID,
		item.Title, models.SecureImageURL(item.Poster), item.Year, item.VoteAverage,
	)
	if err != nil {
		return fmt.Errorf("upsert user_list_item: %w", err)
	}
	_, _ = db.ExecContext(ctx, "UPDATE user_lists SET updated_at = CURRENT_TIMESTAMP WHERE id = ?", listID)
	return nil
}

// ReplaceListItems replaces all items of an external synced collection inside a transaction.
func (s *Store) ReplaceListItems(ctx context.Context, listID int, items []ListItem) error {
	if s == nil || s.db == nil {
		return errors.New("database not initialized")
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin replace list items: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, "DELETE FROM user_list_items WHERE list_id = ?", listID); err != nil {
		return fmt.Errorf("clear list items: %w", err)
	}
	for _, item := range items {
		if item.MediaID == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO user_list_items (
				list_id, media_id, media_type, imdb_id, tmdb_id,
				title, poster, year, vote_average, added_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(list_id, media_id) DO UPDATE SET
				title        = CASE WHEN excluded.title != '' THEN excluded.title ELSE user_list_items.title END,
				poster       = CASE WHEN excluded.poster != '' THEN excluded.poster ELSE user_list_items.poster END,
				year         = CASE WHEN excluded.year != '' THEN excluded.year ELSE user_list_items.year END,
				vote_average = CASE WHEN excluded.vote_average > 0 THEN excluded.vote_average ELSE user_list_items.vote_average END`,
			listID, item.MediaID, item.MediaType, item.IMDbID, item.TMDBID,
			item.Title, models.SecureImageURL(item.Poster), item.Year, item.VoteAverage,
		); err != nil {
			return fmt.Errorf("insert list item %s: %w", item.MediaID, err)
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE user_lists SET updated_at = CURRENT_TIMESTAMP WHERE id = ?", listID); err != nil {
		return fmt.Errorf("touch user_list: %w", err)
	}
	return tx.Commit()
}

// RemoveListItem removes mediaID from listID and reports whether a row was deleted.
func (s *Store) RemoveListItem(ctx context.Context, listID int, mediaID string) (bool, error) {
	if s == nil || s.db == nil {
		return false, errors.New("database not initialized")
	}
	owner, err := s.watchedMovieOwner(ctx, listID, mediaID)
	if err != nil {
		return false, err
	}
	if owner != 0 {
		return s.ChangeWatched(ctx, owner, ListItem{MediaID: mediaID, MediaType: "movie"}, []EpisodeKey{{}}, nil, "unmark")
	}
	return s.changeList(ctx, listID, ListItem{MediaID: mediaID}, true)
}

func removeListItem(ctx context.Context, tx *sqlx.Tx, listID int, mediaID string) (string, bool, error) {
	var title string
	err := tx.GetContext(ctx, &title, "DELETE FROM user_list_items WHERE list_id=? AND media_id=? RETURNING title", listID, mediaID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("remove user_list_item: %w", err)
	}
	_, err = tx.ExecContext(ctx, "UPDATE user_lists SET updated_at=CURRENT_TIMESTAMP WHERE id=?", listID)
	return title, true, err
}

// UpdateListItemMetadata fills missing title, poster, year, and vote_average
// on a user_list_items row without disturbing added_at ordering.
func (s *Store) UpdateListItemMetadata(ctx context.Context, listID int, mediaID, title, poster, year string, voteAverage float64) error {
	if s == nil || s.db == nil {
		return errors.New("database not initialized")
	}
	return updateListItemMetadata(ctx, s.db, listID, mediaID, title, poster, year, voteAverage)
}

func updateListItemMetadata(ctx context.Context, db sqlx.ExecerContext, listID int, mediaID, title, poster, year string, voteAverage float64) error {
	title = strings.TrimSpace(title)
	poster = models.SecureImageURL(poster)
	year = strings.TrimSpace(year)
	if listID <= 0 || mediaID == "" || (title == "" && poster == "" && year == "" && voteAverage <= 0) {
		return nil
	}
	_, err := db.ExecContext(ctx, `
		UPDATE user_list_items
		SET title        = CASE WHEN title = '' AND ? != '' THEN ? ELSE title END,
		    poster       = CASE WHEN poster = '' AND ? != '' THEN ? ELSE poster END,
		    year         = CASE WHEN year = '' AND ? != '' THEN ? ELSE year END,
		    vote_average = CASE WHEN vote_average <= 0 AND ? > 0 THEN ? ELSE vote_average END
		WHERE list_id = ? AND media_id = ?`,
		title, title, poster, poster, year, year, voteAverage, voteAverage,
		listID, mediaID,
	)
	if err != nil {
		return fmt.Errorf("update user_list_item metadata: %w", err)
	}
	return nil
}

// UpdateListItemPoster fills a missing poster path on a user_list_items row.
func (s *Store) UpdateListItemPoster(ctx context.Context, listID int, mediaID, poster string) error {
	return s.UpdateListItemMetadata(ctx, listID, mediaID, "", poster, "", 0)
}

// ListMissingMetadataListItems returns up to limit user_list_items across all
// lists owned by userID that lack poster, vote_average, year, or title.
func (s *Store) ListMissingMetadataListItems(ctx context.Context, userID int, limit int) ([]ListItem, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("database not initialized")
	}
	if limit <= 0 {
		limit = 300
	}
	var items []ListItem
	err := s.db.SelectContext(ctx, &items, `
		SELECT i.list_id, i.media_id, i.media_type, i.imdb_id, i.tmdb_id,
		       i.title, i.poster, i.year, i.vote_average, i.added_at
		FROM user_list_items i
		INNER JOIN user_lists l ON l.id = i.list_id
		WHERE l.user_id = ?
		  AND (i.poster = '' OR i.vote_average <= 0 OR i.year = '' OR i.title = '')
		ORDER BY i.added_at DESC
		LIMIT ?`,
		userID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list missing metadata list items: %w", err)
	}
	if items == nil {
		items = []ListItem{}
	}
	for i := range items {
		items[i].Poster = models.SecureImageURL(items[i].Poster)
	}
	return items, nil
}

// GetMediaListMembership checks whether mediaID is in the user's watchlist,
// watched list, and any collections in a single SQL query.
func (s *Store) GetMediaListMembership(ctx context.Context, userID int, mediaID string) (inWatchlist bool, isWatched bool, collectionIDs []int, err error) {
	if s == nil || s.db == nil {
		return false, false, []int{}, errors.New("database not initialized")
	}
	collectionIDs = []int{}

	var rows []struct {
		ID   int    `db:"id"`
		Kind string `db:"kind"`
	}
	err = s.db.SelectContext(ctx, &rows, `
		SELECT l.id, l.kind
		FROM user_lists l
		INNER JOIN user_list_items i ON i.list_id = l.id
		WHERE l.user_id = ? AND i.media_id = ?
		ORDER BY l.id ASC`,
		userID, mediaID,
	)
	if err != nil {
		return false, false, collectionIDs, fmt.Errorf("get media list membership: %w", err)
	}
	for _, r := range rows {
		switch r.Kind {
		case KindWatchlist:
			inWatchlist = true
		case KindWatched:
			isWatched = true
		case KindCollection:
			collectionIDs = append(collectionIDs, r.ID)
		}
	}
	return inWatchlist, isWatched, collectionIDs, nil
}
