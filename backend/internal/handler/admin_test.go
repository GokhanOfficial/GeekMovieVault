package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"geekmovievault/internal/models"
)

// TestAdminOverviewAnswersWithAStreamerlessHandler pins that an unwired Streamer
// reads as zero active streams instead of panicking on nil dereference.
func TestAdminOverviewAnswersWithAStreamerlessHandler(t *testing.T) {
	h, _ := newTestHandler(t)
	admin := newUser(t, h.DB, "root", true)
	viewer := newUser(t, h.DB, "viewer", false)

	if h.Streamer != nil {
		t.Fatal("this test is only meaningful while the helper leaves Streamer nil; wire one up and drop the test")
	}

	rec := doRequest(h.AdminOverview, http.MethodGet, "/api/admin/overview", "", withUser(&admin))
	statusIs(t, rec, http.StatusOK)

	var body struct {
		UserCount       int   `json:"user_count"`
		AdminCount      int   `json:"admin_count"`
		TotalDownloads  int   `json:"total_downloads"`
		TotalPageVisits int   `json:"total_page_visits"`
		ActiveStreams   int64 `json:"active_streams"`
		UserMetrics     []struct {
			ID          int    `json:"id"`
			Username    string `json:"username"`
			DownloadCnt int    `json:"download_count"`
			FavoriteCnt int    `json:"favorite_count"`
		} `json:"user_metrics"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding the overview: %v", err)
	}

	if body.ActiveStreams != 0 {
		t.Errorf("active_streams = %d with no Streamer wired up, want 0", body.ActiveStreams)
	}
	if body.UserCount != 2 {
		t.Errorf("user_count = %d, want 2", body.UserCount)
	}
	if body.AdminCount != 1 {
		t.Errorf("admin_count = %d, want 1", body.AdminCount)
	}

	if len(body.UserMetrics) != 2 {
		t.Fatalf("user_metrics has %d entries, want 2 (a user with no activity must still be listed)", len(body.UserMetrics))
	}
	seen := map[int]bool{}
	for _, m := range body.UserMetrics {
		seen[m.ID] = true
	}
	for _, u := range []models.User{admin, viewer} {
		if !seen[u.ID] {
			t.Errorf("user %d (%s) is missing from user_metrics", u.ID, u.Username)
		}
	}
}
