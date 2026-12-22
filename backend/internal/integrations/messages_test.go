package integrations

import (
	"encoding/json"
	"testing"
)

func TestLegacySyncMessages(t *testing.T) {
	db, u := openIntegrationTestDB(t)
	svc := NewService(db)
	const reason = "SIMKL: izleme geçmişi olan başlık listeden tek başına çıkarılamaz"
	db.MustExec("INSERT INTO sync_unmatched(user_id,provider,remote_key,reason,seen_at) VALUES(?, 'simkl','item-1',?,CURRENT_TIMESTAMP)", u, reason)
	items, err := svc.Store.Unmatched(t.Context(), u, "simkl")
	if err != nil || len(items) != 1 || items[0].ReasonCode != "simkl_history_removal_blocked" || *items[0].Reason != reason {
		t.Fatalf("%v %v", items, err)
	}
	db.MustExec("INSERT INTO integration_sync_state(user_id,provider,last_result_json) VALUES(?,'simkl',?)", u, `{"warnings":["3 bölüm SIMKL numarasıyla eşlendi","shows: removals skipped (ID fetch failed)"],"pulled":8}`)
	view, err := svc.View(t.Context(), u, IntegrationStatus{Provider: "simkl", LastError: "rate limited, retry after 12s"})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Pulled   int
		Warnings []string
		Codes    []string         `json:"warning_codes"`
		Params   []map[string]any `json:"warning_params"`
	}
	if json.Unmarshal(view.Sync.Result, &result) != nil || result.Pulled != 8 || len(result.Warnings) != 2 || len(result.Codes) != 2 || len(result.Params) != 2 || result.Codes[0] != "simkl_episode_fallback" || result.Params[0]["count"] != float64(3) || result.Codes[1] != "removals_id_fetch_failed" || result.Params[1]["bucket"] != "shows" {
		t.Fatal(string(view.Sync.Result))
	}
	if view.LastErrorCode != "rate_limited" || view.Sync.LastErrorParams["retry_after"] != 12 {
		t.Fatal("missing rate limit metadata")
	}
}
