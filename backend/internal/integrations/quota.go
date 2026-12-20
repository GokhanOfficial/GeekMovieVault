package integrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

type quotaKey struct{}
type quotaTarget struct {
	store    *Store
	user     int
	provider string
}

func (s *Store) quotaContext(ctx context.Context, user int, provider string) context.Context {
	return context.WithValue(ctx, quotaKey{}, quotaTarget{s, user, provider})
}

func headerInt(h http.Header, name string) *int {
	v, err := strconv.Atoi(h.Get(name))
	if err != nil || v < 0 {
		return nil
	}
	return &v
}

// The runtime image installs tzdata. Construct the next civil midnight rather
// than adding 24 hours across a daylight saving transition.
func simklReset(now time.Time) string {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		return ""
	}
	y, m, d := now.In(zone).Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, zone).UTC().Format(time.RFC3339)
}

func captureQuota(ctx context.Context, h http.Header) {
	q, ok := ctx.Value(quotaKey{}).(quotaTarget)
	if !ok {
		return
	}
	var limit, remaining *int
	var reset string
	if q.provider == ProviderTrakt {
		var rate struct {
			Limit, Remaining *int
			Until            string
		}
		if json.Unmarshal([]byte(h.Get("X-Ratelimit")), &rate) != nil {
			return
		}
		limit, remaining, reset = rate.Limit, rate.Remaining, rate.Until
	} else {
		limit = headerInt(h, "X-RateLimit-Limit")
		remaining = headerInt(h, "X-RateLimit-Remaining")
		reset = h.Get("X-RateLimit-Reset")
		if limit == nil && remaining == nil && reset == "" {
			return
		}
		if q.provider == ProviderSimkl && reset == "" {
			reset = simklReset(q.store.now())
		}
	}
	if unix, err := strconv.ParseInt(reset, 10, 64); err == nil {
		reset = time.Unix(unix, 0).UTC().Format(time.RFC3339)
	}
	if _, err := time.Parse(time.RFC3339, reset); err != nil {
		reset = ""
	}
	if limit == nil && remaining == nil && reset == "" {
		return
	}
	_, err := q.store.db.ExecContext(ctx, `INSERT INTO integration_sync_state(user_id,provider,quota_limit,quota_remaining,quota_reset_at)
 VALUES(?,?,?,?,NULLIF(?,''))
 ON CONFLICT(user_id,provider) DO UPDATE SET
 quota_limit=COALESCE(excluded.quota_limit,quota_limit),
 quota_remaining=COALESCE(excluded.quota_remaining,quota_remaining),
 quota_reset_at=COALESCE(excluded.quota_reset_at,quota_reset_at)`, q.user, q.provider, limit, remaining, reset)
	if err != nil {
		slog.Warn("saving provider quota failed", "provider", q.provider, "err", err)
	}
}

var settingsLocks = newTokenRefreshLocker()

// settings is shared by connection verification and pulls. The timestamp is
// independent of the activity snapshot, including after a later pull failure.
func (s *Service) settings(ctx context.Context, cfg IntegrationConfig) (string, error) {
	unlock := settingsLocks.Lock(cfg.UserID, cfg.Provider)
	defer unlock()
	now := s.Store.now().UTC()
	var checked string
	err := s.Store.db.GetContext(ctx, &checked, `SELECT COALESCE(settings_checked_at,'') FROM integration_sync_state WHERE user_id=? AND provider=?`, cfg.UserID, cfg.Provider)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if last, parseErr := time.Parse(time.RFC3339, checked); parseErr == nil && now.Before(last.Add(24*time.Hour)) {
		return cfg.Username, nil
	}
	var data *struct {
		User struct {
			Name, Username string
			VIP            bool
			IDs            struct{ Slug string }
		}
		Account struct {
			Type string
			ID   flexInt
		}
		Limits json.RawMessage
	}
	if _, err = s.fetch(ctx, cfg, "/users/settings", &data); err != nil {
		return "", err
	}
	if data == nil {
		return "", errors.New("empty provider settings")
	}
	name, tier := data.User.Name, data.Account.Type
	if cfg.Provider == ProviderTrakt {
		name = data.User.Username
		if name == "" {
			name = data.User.IDs.Slug
		}
		tier = "free"
		if data.User.VIP {
			tier = "vip"
		}
	} else if name == "" && data.Account.ID > 0 {
		name = fmt.Sprint(data.Account.ID)
	}
	_, err = s.Store.db.ExecContext(ctx, `INSERT INTO integration_sync_state(user_id,provider,account_tier,limits_json,settings_checked_at)
 VALUES(?,?,NULLIF(?,''),NULLIF(?,''),?)
 ON CONFLICT(user_id,provider) DO UPDATE SET account_tier=excluded.account_tier,limits_json=excluded.limits_json,
 settings_checked_at=excluded.settings_checked_at`, cfg.UserID, cfg.Provider, tier, string(data.Limits), now.Format(time.RFC3339))
	return name, err
}
