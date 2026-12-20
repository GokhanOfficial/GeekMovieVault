package integrations

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// All triggers share the same reservation, including the time spent waiting
// for one of the two global pull slots.
var activePulls sync.Map
var activeTouches sync.Map

// Serialize the eligibility check and admission without exposing a running
// job until all checks pass. The locks never cover network calls.
var admissions [64]sync.Mutex

type tasks struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func (s *Service) launch(fn func()) bool {
	t := s.tasks
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || s.SyncBase != nil && s.SyncBase.Err() != nil {
		return false
	}
	t.wg.Add(1)
	go func() { defer t.wg.Done(); fn() }()
	return true
}

func (s *Service) Wait() {
	t := s.tasks
	t.mu.Lock()
	t.closed = true
	t.mu.Unlock()
	t.wg.Wait()
}

type Trigger int

const (
	Manual Trigger = iota
	Touch
	Scheduled
	connected
)

func pullGap(p string, trigger Trigger) time.Duration {
	if trigger == Scheduled {
		if p == ProviderTrakt {
			return time.Hour
		}
		return 24 * time.Hour
	}
	if trigger == Touch && p == ProviderMDBList {
		return time.Hour
	}
	return 120 * time.Second
}

// failedRetryGap is how long an unattended (Scheduled) pull waits after any
// attempt, successful or not. A persistently failing pull (expired token,
// provider outage) must not be retried at the 120s manual rate for every user:
// SIMKL in particular suspends clients that poll unattended too aggressively.
func failedRetryGap(p string) time.Duration {
	if p == ProviderTrakt {
		return time.Hour
	}
	return 6 * time.Hour
}

func (s *Service) running(u int, p string) bool {
	_, ok := activePulls.Load(pullAccount{s.Store.db, u, p})
	return ok
}

func (s *Service) Kick(ctx context.Context, u int, p string, trigger Trigger) (string, int, error) {
	if s.SyncBase != nil && s.SyncBase.Err() != nil {
		return "", 0, context.Canceled
	}
	key := pullAccount{s.Store.db, u, p}
	gate := &admissions[uint(u)%uint(len(admissions))]
	gate.Lock()
	defer gate.Unlock()
	if s.running(u, p) {
		return "running", 0, nil
	}
	cfg, err := s.Store.GetIntegration(ctx, u, p)
	if err != nil {
		return "", 0, err
	}
	if cfg == nil || !cfg.Enabled || !cfg.Status().Connected {
		return "", 0, ErrNotConfigured
	}
	var stamp, full, attempt sql.NullString
	err = s.Store.db.QueryRowContext(ctx, "SELECT last_checked_at,last_full_sync_at,last_attempt_at FROM integration_sync_state WHERE user_id=? AND provider=?", u, p).Scan(&stamp, &full, &attempt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", 0, err
	}
	if trigger == connected {
		// New credentials need a full baseline, even after a recent manual check.
		if _, err = s.Store.db.ExecContext(ctx, "UPDATE integration_sync_state SET activities_json=NULL,last_full_sync_at=NULL WHERE user_id=? AND provider=?", u, p); err != nil {
			return "", 0, err
		}
		full.Valid = false
	} else {
		// Apply the unattended cadence only to successful checks. Attempts
		// always enforce the minimum gap, including the MDBList touch limit.
		gap := pullGap(p, trigger)
		attemptGap := gap
		if trigger == Scheduled {
			attemptGap = failedRetryGap(p)
		}
		var due time.Time
		for _, check := range []struct {
			stamp sql.NullString
			gap   time.Duration
		}{{stamp, gap}, {attempt, attemptGap}} {
			if !check.stamp.Valid {
				continue
			}
			last, err := time.Parse(time.RFC3339Nano, check.stamp.String)
			if err != nil {
				return "", 0, err
			}
			if next := last.Add(check.gap); next.After(due) {
				due = next
			}
		}
		remaining := due.Sub(s.Store.now())
		if remaining > 0 {
			return "", int((remaining + time.Second - 1) / time.Second), nil
		}
	}
	if !full.Valid {
		initialPulls.Store(key, true)
	}
	activePulls.Store(key, true)
	started := s.launch(func() {
		if !full.Valid {
			defer initialPulls.Delete(key)
		}
		defer activePulls.Delete(key)
		// Wait for the flight itself. Its actual work inherits the server context
		// and timeout in SyncProvider, independently of the HTTP request.
		_, _, err := s.SyncProvider(context.Background(), u, p)
		if err == nil && s.AfterPull != nil && (s.SyncBase == nil || s.SyncBase.Err() == nil) {
			s.AfterPull(u)
		}
	})
	if !started {
		activePulls.Delete(key)
		if !full.Valid {
			initialPulls.Delete(key)
		}
		return "", 0, context.Canceled
	}
	return "started", 0, nil
}

func (s *Service) TouchUser(u int) error {
	if s.SyncBase != nil && s.SyncBase.Err() != nil {
		return context.Canceled
	}
	key := pullAccount{db: s.Store.db, user: u}
	if _, exists := activeTouches.LoadOrStore(key, true); exists {
		return nil
	}
	if !s.launch(func() {
		defer activeTouches.Delete(key)
		ctx := s.SyncBase
		if ctx == nil {
			ctx = context.Background()
		}
		s.scan(ctx, u, Touch)
	}) {
		activeTouches.Delete(key)
		return context.Canceled
	}
	return nil
}

func (s *Service) scan(ctx context.Context, u int, trigger Trigger) {
	var pairs []struct {
		User     int `db:"user_id"`
		Provider string
	}
	err := s.Store.db.SelectContext(ctx, &pairs, `SELECT user_id,provider FROM user_integrations
 WHERE enabled=1 AND (?=0 OR user_id=?) AND ((provider='mdblist' AND api_key!='') OR (provider IN ('simkl','trakt') AND access_token!=''))`, u, u)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("integration scan failed")
		}
		return
	}
	for _, pair := range pairs {
		if ctx.Err() != nil {
			return
		}
		if trigger == Touch {
			_, err = s.Store.db.ExecContext(ctx, `INSERT INTO integration_sync_state(user_id,provider,last_user_active_at) VALUES(?,?,?)
 ON CONFLICT(user_id,provider) DO UPDATE SET last_user_active_at=excluded.last_user_active_at`, u, pair.Provider, s.Store.now().UTC().Format(time.RFC3339Nano))
			if err != nil {
				continue
			}
		}
		_, _, _ = s.Kick(ctx, pair.User, pair.Provider, trigger)
	}
}

func (s *Service) RunScheduler(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.scan(ctx, 0, Scheduled)
		}
	}
}
