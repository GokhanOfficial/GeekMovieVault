package integrations

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"geekmovievault/internal/catalog"
	"github.com/jmoiron/sqlx"
)

const coalesceWindow = 5 * time.Second
const queueTime = "2006-01-02T15:04:05.000000000Z"

type pushItem struct {
	EpisodeKey
	MediaID   string `json:"media_id" db:"media_id"`
	Title     string `json:"title,omitempty"`
	TMDB      int    `json:"tmdb_id"`
	WatchedAt string `json:"watched_at" db:"watched_at"`
}

// The durable sink runs before commit, independently of post-commit observers.
func (s *Store) queueChange(ctx context.Context, tx *sqlx.Tx, user int, item ListItem, keys []EpisodeKey, op string, now time.Time, watched string) error {
	id := item.MediaID
	parsed, ok := catalog.ParseID(id)
	if provider, _ := ctx.Value(watchImportKey{}).(string); provider != "" || !ok {
		return nil
	}
	items := make([]pushItem, 0, len(keys))
	for _, key := range keys {
		// Never turn a legacy title-only series marker into a whole-show removal.
		if parsed.Type != catalog.TypeMovie && key.Episode <= 0 && (op == "history_add" || op == "history_remove") {
			continue
		}
		items = append(items, pushItem{EpisodeKey: key, MediaID: id, TMDB: parsed.TMDBID, WatchedAt: watched})
	}
	provider := ""
	if op == "watchlist_remove" {
		items[0].Title = item.Title
		blocked, err := guardSimklRemoval(ctx, tx, user, id, item.Title, now)
		if err != nil {
			return err
		}
		if blocked {
			provider = ProviderTrakt
		}
	}
	return s.enqueue(ctx, tx, user, provider, op, now, items)
}

func (s *Store) enqueue(ctx context.Context, tx *sqlx.Tx, user int, provider, op string, now time.Time, items []pushItem) error {
	if len(items) == 0 {
		return nil
	}
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sync_outbox(user_id,provider,op,payload_json,next_attempt_at,created_at)
 SELECT user_id,provider,?,?,?,? FROM user_integrations
 WHERE user_id=? AND enabled=1 AND provider IN ('trakt','simkl') AND (api_key!='' OR (provider='trakt' AND ?) OR (provider='simkl' AND ?)) AND access_token!=''
 AND (?='' OR provider=?)`, op, string(data), now.UTC().Add(coalesceWindow).Format(queueTime), now.UTC().Format(queueTime), user, s.clients[ProviderTrakt].ID != "", s.clients[ProviderSimkl].ID != "", provider, provider)
	return err
}

func (s *Store) changeList(ctx context.Context, list int, item ListItem, remove bool) (bool, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	op, changed := "watchlist_add", true
	if remove {
		op = "watchlist_remove"
		item.Title, changed, err = removeListItem(ctx, tx, list, item.MediaID)
	} else {
		// Claim the writer before testing membership to avoid a read/write upgrade race.
		if _, err = tx.ExecContext(ctx, "UPDATE user_lists SET updated_at=CURRENT_TIMESTAMP WHERE id=?", list); err != nil {
			return false, err
		}
		if err = tx.GetContext(ctx, &changed, "SELECT NOT EXISTS(SELECT 1 FROM user_list_items WHERE list_id=? AND media_id=?)", list, item.MediaID); err != nil {
			return false, err
		}
		err = upsertListItem(ctx, tx, list, item)
	}
	if err != nil {
		return false, err
	}
	var user int
	if err = tx.GetContext(ctx, &user, `SELECT COALESCE(MAX(user_id),0) FROM user_lists WHERE id=? AND source='local' AND slug='watchlist'`, list); err != nil {
		return false, err
	}
	if user != 0 && changed {
		now := s.now().UTC()
		if err = s.queueChange(ctx, tx, user, item, []EpisodeKey{{}}, op, now, now.Format(time.RFC3339Nano)); err != nil {
			return false, err
		}
	}
	err = tx.Commit()
	if err == nil && user != 0 && changed {
		s.notifyOutbox()
	}
	return changed, err
}

type pullAccount struct {
	db       *sqlx.DB
	user     int
	provider string
}

var initialPulls sync.Map

func (s *Service) startInitialPull(user int, provider string) {
	// Only server services have a shutdown context.
	if s.SyncBase == nil {
		return
	}
	s.launch(func() { _, _, _ = s.Kick(s.SyncBase, user, provider, connected) })
}

// queueInitial runs after mirror reconciliation, in the snapshot transaction.
// Exclude local changes already queued while the first pull was in flight.
func (s *Store) queueInitial(ctx context.Context, tx *sqlx.Tx, cfg IntegrationConfig, list int) (int, error) {
	bit := WatchTrakt
	if cfg.Provider == ProviderSimkl {
		bit = WatchSimkl
	}
	if !cfg.Enabled {
		return 0, nil
	}
	var done bool
	if err := tx.GetContext(ctx, &done, `SELECT EXISTS(SELECT 1 FROM integration_sync_state WHERE user_id=? AND provider=? AND last_full_sync_at IS NOT NULL)`, cfg.UserID, cfg.Provider); err != nil || done {
		return 0, err
	}
	total := 0
	for _, op := range []string{"history_add", "watchlist_add"} {
		var items []pushItem
		query := `SELECT media_id,season,episode,watched_at FROM watched_items WHERE user_id=? AND deleted_at IS NULL AND (sources&?)=0`
		args := []any{cfg.UserID, bit}
		if op == "watchlist_add" {
			query = `SELECT media_id,0 season,0 episode,strftime('%Y-%m-%dT%H:%M:%SZ',added_at) watched_at FROM user_list_items i WHERE list_id=? AND NOT EXISTS(SELECT 1 FROM sync_watchlist w WHERE w.user_id=? AND w.provider=? AND w.media_id=i.media_id)`
			args = []any{list, cfg.UserID, cfg.Provider}
		}
		if err := tx.SelectContext(ctx, &items, query, args...); err != nil {
			return 0, err
		}
		if len(items) == 0 {
			continue
		}
		var pending []string
		if err := tx.SelectContext(ctx, &pending, "SELECT payload_json FROM sync_outbox WHERE user_id=? AND provider=? AND op=? AND state='pending'", cfg.UserID, cfg.Provider, op); err != nil {
			return 0, err
		}
		type coord struct {
			id string
			EpisodeKey
		}
		seen := map[coord]bool{}
		for _, raw := range pending {
			var queued []pushItem
			if err := json.Unmarshal([]byte(raw), &queued); err != nil {
				return 0, err
			}
			for _, i := range queued {
				seen[coord{i.MediaID, i.EpisodeKey}] = true
			}
		}
		batch := items[:0]
		for _, i := range items {
			parsed, ok := catalog.ParseID(i.MediaID)
			if !ok || op == "history_add" && parsed.Type != catalog.TypeMovie && i.Episode <= 0 || seen[coord{i.MediaID, i.EpisodeKey}] {
				continue
			}
			i.TMDB = parsed.TMDBID
			batch = append(batch, i)
		}
		for len(batch) > 0 {
			n := min(500, len(batch))
			if err := s.enqueue(ctx, tx, cfg.UserID, cfg.Provider, op, s.now(), batch[:n]); err != nil {
				return 0, err
			}
			batch = batch[n:]
			total += n
		}
	}
	return total, nil
}

type OutboxCounts struct {
	Pending int `db:"pending" json:"pending_outbox"`
	Dead    int `db:"dead" json:"dead_outbox"`
}

func (s *Store) OutboxCounts(ctx context.Context, user int, provider string) (OutboxCounts, error) {
	var counts OutboxCounts
	err := s.db.GetContext(ctx, &counts, `SELECT count(*) FILTER(WHERE state='pending') pending,count(*) FILTER(WHERE state='dead') dead FROM sync_outbox WHERE user_id=? AND provider=?`, user, provider)
	return counts, err
}

func (s *Store) RetryDead(ctx context.Context, user int, provider string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE sync_outbox SET state='pending',attempts=0,last_error=NULL,next_attempt_at=? WHERE user_id=? AND provider=? AND state='dead'`, s.now().UTC().Format(queueTime), user, provider)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if n > 0 {
		s.notifyOutbox()
	}
	return n, err
}

const simklRemovalReason = "SIMKL: izleme geçmişi olan başlık listeden tek başına çıkarılamaz"

// SIMKL has no list-only delete. Check at enqueue and again immediately before
// each POST because completion or a remote import may race the batching window.
func guardSimklRemoval(ctx context.Context, db sqlx.ExtContext, user int, id, title string, now time.Time) (bool, error) {
	res, err := db.ExecContext(ctx, `INSERT INTO sync_unmatched(user_id,provider,remote_key,title,reason,seen_at)
 SELECT user_id,provider,'watchlist_remove:'||?2,COALESCE(NULLIF(?5,''),?2),?3,?4 FROM user_integrations
 WHERE user_id=?1 AND provider='simkl' AND enabled=1 AND access_token!='' AND (
 EXISTS(SELECT 1 FROM watched_items WHERE user_id=?1 AND media_id=?2 AND (deleted_at IS NULL OR (sources&4)!=0))
 OR EXISTS(SELECT 1 FROM simkl_history_titles WHERE user_id=?1 AND media_id=?2))
 ON CONFLICT(user_id,provider,remote_key) DO UPDATE SET title=excluded.title,reason=excluded.reason,seen_at=excluded.seen_at`, user, id, simklRemovalReason, now.UTC().Format(time.RFC3339Nano), title)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
