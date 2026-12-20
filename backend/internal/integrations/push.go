package integrations

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"geekmovievault/internal/catalog"
	"golang.org/x/time/rate"
)

type pushEpisode struct {
	Number    int    `json:"number"`
	WatchedAt string `json:"watched_at,omitempty"`
}
type pushSeason struct {
	Number   int           `json:"number"`
	Episodes []pushEpisode `json:"episodes"`
}
type pushTitle struct {
	IDs         map[string]int `json:"ids"`
	Seasons     []*pushSeason  `json:"seasons,omitempty"`
	WatchedAt   string         `json:"watched_at,omitempty"`
	TMDBSeasons bool           `json:"use_tmdb_seasons,omitempty"`
	To          string         `json:"to,omitempty"`
}
type pushPayload struct {
	Movies []*pushTitle `json:"movies,omitempty"`
	Shows  []*pushTitle `json:"shows,omitempty"`
}

func pushRequest(provider, op string, items []pushItem) (string, pushPayload) {
	path := map[string]string{
		"history_add":      "/sync/history",
		"history_remove":   "/sync/history/remove",
		"watchlist_add":    "/sync/watchlist",
		"watchlist_remove": "/sync/watchlist/remove",
	}[op]
	simkl := provider == ProviderSimkl
	if simkl && op == "watchlist_add" {
		path = "/sync/add-to-list"
	}
	if simkl && op == "watchlist_remove" {
		path = "/sync/history/remove"
	}
	var body pushPayload
	titles := map[string]*pushTitle{}
	seasons := map[string]map[int]*pushSeason{}
	seen := map[string]map[EpisodeKey]bool{}
	for _, i := range items {
		id, _ := catalog.ParseID(i.MediaID)
		title := titles[i.MediaID]
		if title == nil {
			title = &pushTitle{IDs: map[string]int{"tmdb": i.TMDB}}
			titles[i.MediaID] = title
			if simkl && op == "watchlist_add" {
				title.To = "plantowatch"
			}
			if id.Type == catalog.TypeMovie {
				if op == "history_add" {
					title.WatchedAt = i.WatchedAt
				}
				body.Movies = append(body.Movies, title)
			} else {
				title.TMDBSeasons = simkl && i.Episode > 0
				body.Shows = append(body.Shows, title)
				seasons[i.MediaID] = map[int]*pushSeason{}
				seen[i.MediaID] = map[EpisodeKey]bool{}
			}
		}
		if i.Episode == 0 || id.Type == catalog.TypeMovie || seen[i.MediaID][i.EpisodeKey] {
			continue
		}
		seen[i.MediaID][i.EpisodeKey] = true
		season := seasons[i.MediaID][i.Season]
		if season == nil {
			season = &pushSeason{Number: i.Season}
			seasons[i.MediaID][i.Season] = season
			title.Seasons = append(title.Seasons, season)
		}
		ep := pushEpisode{Number: i.Episode}
		if op == "history_add" {
			ep.WatchedAt = i.WatchedAt
		}
		season.Episodes = append(season.Episodes, ep)
	}
	return path, body
}

type outboxRow struct {
	ID           int64
	User         int `db:"user_id"`
	Provider, Op string
	Data         string `db:"payload_json"`
	Attempts     int
	Created      string `db:"created_at"`
	Due          string `db:"next_attempt_at"`
}

// Only the account's oldest non-deferred operation can run. In particular a retry
// cannot overtake an unmark, and an add/remove/add sequence stays ordered.
func (s *Store) nextBatch(ctx context.Context) ([]outboxRow, []pushItem, error) {
	var rows []outboxRow
	now := s.now().UTC()
	err := s.db.SelectContext(ctx, &rows, `WITH head AS (
 SELECT o.user_id,o.provider,o.id AS head_id FROM sync_outbox o JOIN user_integrations i USING(user_id,provider)
 WHERE o.state='pending' AND o.next_attempt_at<=? AND i.enabled=1 AND i.access_token!='' AND (i.api_key!='' OR (i.provider='trakt' AND ?) OR (i.provider='simkl' AND ?))
 AND (o.provider!='simkl' OR o.op!='watchlist_remove' OR EXISTS(
 SELECT 1 FROM integration_sync_state st WHERE st.user_id=o.user_id AND st.provider='simkl' AND st.last_full_sync_at IS NOT NULL))
 AND o.id=(SELECT min(id) FROM sync_outbox p WHERE p.user_id=o.user_id AND p.provider=o.provider AND p.state='pending'
 AND (p.provider!='simkl' OR p.op!='watchlist_remove' OR EXISTS(
 SELECT 1 FROM integration_sync_state st WHERE st.user_id=p.user_id AND st.provider='simkl' AND st.last_full_sync_at IS NOT NULL)))
 ORDER BY o.next_attempt_at,o.id LIMIT 1)
 SELECT id,user_id,provider,op,payload_json,attempts,created_at,next_attempt_at FROM sync_outbox JOIN head USING(user_id,provider)
 WHERE state='pending' AND id>=head.head_id ORDER BY id LIMIT 500`, now.Format(queueTime), s.clients[ProviderTrakt].ID != "", s.clients[ProviderSimkl].ID != "")
	if err != nil || len(rows) == 0 {
		return nil, nil, err
	}
	first := rows[0]
	start, err := time.Parse(time.RFC3339Nano, first.Created)
	if err != nil {
		return nil, nil, err
	}
	end := start.Add(coalesceWindow).Format(queueTime)
	var items []pushItem
	n := 0
	for _, row := range rows {
		if row.Op != first.Op || row.Created > end || row.Attempts != first.Attempts || row.Attempts > 0 && row.Due != first.Due {
			break
		}
		var part []pushItem
		if err = json.Unmarshal([]byte(row.Data), &part); err != nil {
			return nil, nil, err
		}
		if n > 0 && len(items)+len(part) > 500 {
			break
		}
		items = append(items, part...)
		n++
	}
	return rows[:n], items, nil
}

type pushResult struct {
	reason    string
	permanent bool
	retry     time.Duration
	missing   map[string][]json.RawMessage
}

func (s *Service) sendBatch(ctx context.Context, head outboxRow, items []pushItem, limiter *rate.Limiter) pushResult {
	ctx = s.Store.quotaContext(ctx, head.User, head.Provider)

	open := s.Trakt.openJSON
	if head.Provider == ProviderSimkl {
		open = s.Simkl.openJSON
	}
	for refresh := false; ; refresh = true {
		cfg, err := s.ensureToken(ctx, head.User, head.Provider, refresh, nil)
		if err != nil || !cfg.Enabled {
			return pushResult{reason: "token unavailable", permanent: refresh && errors.Is(err, ErrUnauthorized)}
		}
		if err = limiter.Wait(ctx); err != nil {
			return pushResult{reason: "limiter cancelled"}
		}
		// A disconnect deletes the original queue IDs, even if a different
		// account reconnects while we wait for a token or rate limit.
		var live bool
		if err = s.Store.db.GetContext(ctx, &live, "SELECT EXISTS(SELECT 1 FROM sync_outbox WHERE id=?)", head.ID); err != nil {
			return pushResult{reason: "queue lookup failed"}
		}
		if !live {
			return pushResult{}
		}
		if head.Provider == ProviderSimkl && head.Op == "watchlist_remove" {
			safe := items[:0]
			for _, item := range items {
				blocked, err := guardSimklRemoval(ctx, s.Store.db, head.User, item.MediaID, item.Title, s.Store.now())
				if err != nil {
					return pushResult{reason: "SIMKL history check failed"}
				}
				if !blocked {
					safe = append(safe, item)
				}
			}
			items = safe
			if len(items) == 0 {
				return pushResult{}
			}
		}
		path, payload := pushRequest(head.Provider, head.Op, items)
		resp, err := open(ctx, http.MethodPost, path, cfg, payload)
		if err != nil {
			return pushResult{reason: "network error"}
		}
		if resp.StatusCode == 401 && !refresh {
			resp.Body.Close()
			continue
		}
		defer resp.Body.Close()
		code := resp.StatusCode
		if code == 409 && head.Provider == ProviderTrakt {
			return pushResult{}
		}
		if code == 429 {
			delay := 30 * time.Second
			value := resp.Header.Get("Retry-After")
			if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 {
				delay = time.Duration(seconds) * time.Second
			} else if date, err := http.ParseTime(value); err == nil {
				delay = date.Sub(s.Store.now())
			}
			return pushResult{reason: "HTTP 429 rate limited", retry: max(time.Second, delay)}
		}
		if code < 200 || code >= 300 {
			reason := fmt.Sprintf("HTTP %d %s", code, http.StatusText(code))
			if code == 420 {
				reason = "HTTP 420 account limit"
			}
			return pushResult{reason: reason, permanent: code >= 400 && code < 500 && code != 408}
		}
		data, err := readBoundedBody(resp.Body, maxExternalBodyBytes)
		var result struct {
			Missing map[string][]json.RawMessage `json:"not_found"`
		}
		if err != nil || len(data) > 0 && json.Unmarshal(data, &result) != nil {
			return pushResult{reason: "invalid push response"}
		}
		return pushResult{missing: result.Missing}
	}
}

func (s *Store) finishBatch(ctx context.Context, rows []outboxRow, res pushResult) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now().UTC()
	head := rows[0]
	for _, r := range rows {
		if res.reason == "" {
			_, err = tx.ExecContext(ctx, "DELETE FROM sync_outbox WHERE id=?", r.ID)
		} else {
			state := "pending"
			delay := res.retry
			if delay == 0 {
				delay = min(time.Hour, 30*time.Second<<min(r.Attempts, 7))
				if res.permanent || r.Attempts >= 9 {
					state = "dead"
				}
			}
			_, err = tx.ExecContext(ctx, `UPDATE sync_outbox SET attempts=attempts+?,state=?,next_attempt_at=?,last_error=? WHERE id=?`, res.retry == 0, state, now.Add(delay).Format(queueTime), res.reason, r.ID)
		}
		if err != nil {
			return err
		}
	}
	for kind, list := range res.missing {
		for _, raw := range list {
			var item struct {
				Title          string
				IDs            map[string]json.RawMessage
				Season, Number int
			}
			_ = json.Unmarshal(raw, &item)
			key := fmt.Sprintf("%s:%s:%s:s%de%d", head.Provider, kind, item.IDs["tmdb"], item.Season, item.Number)
			if len(item.IDs["tmdb"]) == 0 || kind != "movies" {
				key = fmt.Sprintf("%s:%s:%x", head.Provider, kind, sha256.Sum256(raw))
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO sync_unmatched(user_id,provider,remote_key,title,reason,seen_at)
 VALUES(?,?,?,?,'push not_found',?) ON CONFLICT(user_id,provider,remote_key) DO UPDATE SET seen_at=excluded.seen_at,reason=excluded.reason`, head.User, head.Provider, key, item.Title, now.Format(time.RFC3339Nano))
			if err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (s *Service) processOutbox(ctx context.Context, limits map[string]*rate.Limiter) (bool, error) {
	rows, items, err := s.Store.nextBatch(ctx)
	if err != nil || len(rows) == 0 {
		return false, err
	}
	head := rows[0]
	// A slow first pull must see pending local changes when it computes
	// the difference, even if the five-second batching window elapsed.
	if _, running := initialPulls.Load(pullAccount{s.Store.db, head.User, head.Provider}); running {
		_, err = s.Store.db.ExecContext(ctx, "UPDATE sync_outbox SET next_attempt_at=? WHERE id=?", s.Store.now().UTC().Add(coalesceWindow).Format(queueTime), head.ID)
		return true, err
	}
	lock := s.Store.appLock(head.User, head.Provider)
	lock.RLock()
	defer lock.RUnlock()
	result := s.sendBatch(ctx, head, items, limits[head.Provider])
	return true, s.Store.finishBatch(ctx, rows, result)
}

func pushLimits() map[string]*rate.Limiter {
	return map[string]*rate.Limiter{ProviderTrakt: rate.NewLimiter(1, 1), ProviderSimkl: rate.NewLimiter(1, 1)}
}

// Only signal after commit: an earlier wake could observe an empty queue.
// Multiple commits share one notification; the worker drains all due batches.
func (s *Store) notifyOutbox() {
	select {
	case s.outboxWake <- struct{}{}:
	default:
	}
}

// Respect coalescing and retry deadlines even when the idle fallback is long.
// Already due, ineligible accounts must not spin the worker.
func (s *Store) outboxDelay(ctx context.Context, checkedAt time.Time, fallback time.Duration) time.Duration {
	var next string
	err := s.db.GetContext(ctx, &next, "SELECT COALESCE(min(next_attempt_at),'') FROM sync_outbox WHERE state='pending' AND next_attempt_at>?", checkedAt.Format(queueTime))
	if err == nil && next != "" {
		if due, err := time.Parse(queueTime, next); err == nil {
			return min(fallback, due.Sub(s.now()))
		}
	}
	return fallback
}

func (s *Service) RunOutbox(ctx context.Context) {
	s.runOutbox(ctx, 20*time.Second)
}

func (s *Service) runOutbox(ctx context.Context, fallback time.Duration) {
	limits := pushLimits()
	for ctx.Err() == nil {
		checkedAt := s.Store.now().UTC()
		worked, err := s.processOutbox(ctx, limits)
		if err != nil && ctx.Err() == nil {
			slog.Warn("outbox transaction failed", "err", err)
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-s.Store.outboxWake:
		case <-time.After(s.Store.outboxDelay(ctx, checkedAt, fallback)):
		}
	}
}
