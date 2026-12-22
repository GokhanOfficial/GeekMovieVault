package integrations

import (
	"context"
	"encoding/json"
)

type SyncStatus struct {
	LastFull        *string         `json:"last_full_sync_at" db:"last_full_sync_at"`
	LastChecked     *string         `json:"last_checked_at" db:"last_checked_at"`
	Result          json.RawMessage `json:"last_result" db:"-"`
	LastError       *string         `json:"last_error" db:"last_error"`
	LastErrorCode   string          `json:"last_error_code,omitempty"`
	LastErrorParams map[string]any  `json:"last_error_params,omitempty"`
	Running         bool            `json:"running"`
	OutboxCounts
	Unmatched int `json:"unmatched_count"`
	Quota     struct {
		Limit     *int    `json:"limit" db:"quota_limit"`
		Remaining *int    `json:"remaining" db:"quota_remaining"`
		Reset     *string `json:"reset_at" db:"quota_reset_at"`
		Tier      *string `json:"tier" db:"account_tier"`
	} `json:"quota"`
	Limits struct {
		Used int  `json:"watchlist_used"`
		Max  *int `json:"watchlist_max"`
	} `json:"limits"`
}
type IntegrationView struct {
	IntegrationStatus
	Server bool       `json:"server_credentials"`
	Sync   SyncStatus `json:"sync"`
}

func (s *Service) Views(ctx context.Context, u int) ([]IntegrationView, error) {
	statuses, err := s.Store.ListIntegrations(ctx, u)
	if err != nil {
		return nil, err
	}
	views := make([]IntegrationView, 0, len(statuses))
	for _, st := range statuses {
		v, err := s.View(ctx, u, st)
		if err != nil {
			return nil, err
		}
		views = append(views, v)
	}
	return views, nil
}

func (s *Service) View(ctx context.Context, u int, st IntegrationStatus) (IntegrationView, error) {
	var err error
	p := st.Provider
	v := IntegrationView{IntegrationStatus: st, Server: s.Store.clients[p].ID != ""}
	q := &v.Sync
	q.Running = s.running(u, p)
	if st.LastError != "" {
		q.LastError = &st.LastError
		q.LastErrorCode, q.LastErrorParams = ErrorInfo(st.LastError)
		v.LastErrorCode, v.LastErrorParams = q.LastErrorCode, q.LastErrorParams
	}
	if q.OutboxCounts, err = s.Store.OutboxCounts(ctx, u, p); err != nil {
		return IntegrationView{}, err
	}
	var raw *string
	err = s.Store.db.QueryRowContext(ctx, `SELECT last_full_sync_at,last_checked_at,last_result_json,quota_limit,quota_remaining,quota_reset_at,account_tier,
 json_extract(limits_json,'$.watchlist.item_count'),
 (SELECT count(*) FROM user_list_items i JOIN user_lists l ON l.id=i.list_id
 WHERE l.user_id=?1 AND l.source='local' AND l.kind='watchlist'),
 (SELECT count(*) FROM sync_unmatched WHERE user_id=?1 AND provider=?2)
 FROM (SELECT 1) LEFT JOIN integration_sync_state ON user_id=?1 AND provider=?2`, u, p).Scan(&q.LastFull, &q.LastChecked, &raw, &q.Quota.Limit, &q.Quota.Remaining, &q.Quota.Reset, &q.Quota.Tier, &q.Limits.Max, &q.Limits.Used, &q.Unmatched)
	if err != nil {
		return IntegrationView{}, err
	}
	if raw != nil {
		q.Result = withWarningCodes(json.RawMessage(*raw))
	}
	return v, nil
}

type UnmatchedItem struct {
	Key        string  `json:"remote_key" db:"remote_key"`
	Title      *string `json:"title"`
	Reason     *string `json:"reason"`
	ReasonCode string  `json:"reason_code" db:"-"`
	Seen       string  `json:"seen_at" db:"seen_at"`
}

func (s *Store) Unmatched(ctx context.Context, u int, p string) ([]UnmatchedItem, error) {
	items := []UnmatchedItem{}
	err := s.db.SelectContext(ctx, &items, `SELECT remote_key,title,reason,seen_at FROM sync_unmatched WHERE user_id=? AND provider=? ORDER BY julianday(seen_at) DESC,remote_key LIMIT 200`, u, p)
	for i := range items {
		items[i].ReasonCode = reasonCode(items[i].Reason)
	}
	return items, err
}
