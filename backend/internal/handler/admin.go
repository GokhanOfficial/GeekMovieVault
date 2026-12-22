package handler

import (
	"log/slog"
	"math"
	"net/http"
	"time"

	"geekmovievault/internal/httputil"
	"geekmovievault/internal/manifests"
)

// --- Response types ---

type adminUserMetric struct {
	ID              int     `json:"id"`
	Username        string  `json:"username"`
	DisplayName     *string `json:"display_name"`
	IsAdmin         bool    `json:"is_admin"`
	TotalDownloadGB float64 `json:"total_downloaded_gb"`
	DownloadCount   int     `json:"download_count"`
	PageVisitCount  int     `json:"page_visit_count"`
	FavoriteCount   int     `json:"favorite_count"`
	LastActiveAt    *string `json:"last_active_at"`
}

type adminOverview struct {
	ProviderScores  []manifests.ProviderScoreOut `json:"provider_scores"`
	UserCount       int                          `json:"user_count"`
	AdminCount      int                          `json:"admin_count"`
	TotalDownloads  int                          `json:"total_downloads"`
	TotalDownloadGB float64                      `json:"total_downloaded_gb"`
	TotalPageVisits int                          `json:"total_page_visits"`
	ActiveStreams   int64                        `json:"active_stream_sessions"`
	Cache           map[string]string            `json:"cache"`
	UserMetrics     []adminUserMetric            `json:"user_metrics"`
	ProviderMetrics []ProviderMetricOut          `json:"provider_metrics"`
}

// AdminOverview handles GET /api/admin/overview
func (h *Handler) AdminOverview(w http.ResponseWriter, r *http.Request) {
	type userRow struct {
		ID             int       `db:"id"`
		Username       string    `db:"username"`
		DisplayName    *string   `db:"display_name"`
		IsAdmin        bool      `db:"is_admin"`
		TelegramChatID *string   `db:"telegram_chat_id"`
		CreatedAt      time.Time `db:"created_at"`
	}

	var users []userRow
	if err := h.DB.Select(&users, "SELECT id, username, display_name, is_admin, telegram_chat_id, created_at FROM users ORDER BY created_at DESC"); err != nil {
		slog.Error("admin overview: list users failed", "err", err)
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}

	var totalDownloads int
	if err := h.DB.Get(&totalDownloads, "SELECT COUNT(*) FROM download_logs"); err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}

	var totalBytes int64
	if err := h.DB.Get(&totalBytes, "SELECT COALESCE(SUM(bytes_transferred), 0) FROM download_logs"); err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}

	var totalPageVisits int
	if err := h.DB.Get(&totalPageVisits, "SELECT COUNT(*) FROM page_visits"); err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}

	// Per-user counters used to be six separate queries inside the loop below,
	// so the dashboard cost 1 + 6N round trips and swallowed every error. One
	// grouped query reads the same numbers.
	//
	// A user with no activity still has to appear, hence LEFT JOIN plus
	// COALESCE: an inner join would silently drop them from the table.
	type userCounters struct {
		UserID       int     `db:"user_id"`
		TotalBytes   int64   `db:"total_bytes"`
		DownloadCnt  int     `db:"download_count"`
		PageVisits   int     `db:"page_visit_count"`
		FavoriteCnt  int     `db:"favorite_count"`
		LastVisit    *string `db:"last_visit"`
		LastDownload *string `db:"last_download"`
	}

	var counters []userCounters
	if err := h.DB.Select(&counters, `
		SELECT u.id AS user_id,
		       COALESCE(d.total_bytes, 0)     AS total_bytes,
		       COALESCE(d.download_count, 0)  AS download_count,
		       COALESCE(p.page_visit_count, 0) AS page_visit_count,
		       COALESCE(f.favorite_count, 0)  AS favorite_count,
		       p.last_visit                    AS last_visit,
		       d.last_download                 AS last_download
		  FROM users u
		  LEFT JOIN (SELECT user_id, SUM(bytes_transferred) AS total_bytes,
		                    COUNT(*) AS download_count, MAX(started_at) AS last_download
		               FROM download_logs GROUP BY user_id) d ON d.user_id = u.id
		  LEFT JOIN (SELECT user_id, COUNT(*) AS page_visit_count, MAX(visited_at) AS last_visit
		               FROM page_visits GROUP BY user_id) p ON p.user_id = u.id
		  LEFT JOIN (SELECT user_id, COUNT(*) AS favorite_count
		               FROM favorites GROUP BY user_id) f ON f.user_id = u.id
		 ORDER BY u.created_at DESC`); err != nil {
		httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
		return
	}

	byUser := make(map[int]userCounters, len(counters))
	for _, c := range counters {
		byUser[c.UserID] = c
	}

	oidcAdminByUser := make(map[int]bool)
	if h.OIDC != nil && h.Config != nil && h.Config.OIDC.HasAdmins() {
		type oidcRow struct {
			UserID   int     `db:"user_id"`
			Issuer   string  `db:"issuer"`
			Subject  *string `db:"subject"`
			Email    string  `db:"email"`
			Approved bool    `db:"approved"`
		}
		var oidcRows []oidcRow
		if err := h.DB.SelectContext(r.Context(), &oidcRows,
			"SELECT user_id, issuer, subject, email, approved FROM oidc_accounts"); err != nil {
			slog.Error("admin overview: list oidc_accounts failed", "err", err)
			httputil.ErrorCode(w, http.StatusInternalServerError, httputil.CodeDatabaseError, "Veritabanı hatası")
			return
		}
		issuer := h.oidcIssuer()
		for _, row := range oidcRows {
			if issuer == "" || row.Issuer != issuer || !row.Approved {
				continue
			}
			sub := ""
			if row.Subject != nil {
				sub = *row.Subject
			}
			if h.Config.OIDC.IsAdmin(row.Email, sub) {
				oidcAdminByUser[row.UserID] = true
			}
		}
	}

	metrics := make([]adminUserMetric, 0, len(users))
	adminCount := 0

	for _, u := range users {
		isAdmin := u.IsAdmin
		if h.OIDC != nil {
			isAdmin = oidcAdminByUser[u.ID]
		}
		if isAdmin {
			adminCount++
		}

		c := byUser[u.ID]
		metrics = append(metrics, adminUserMetric{
			ID:              u.ID,
			Username:        u.Username,
			DisplayName:     u.DisplayName,
			IsAdmin:         isAdmin,
			TotalDownloadGB: roundGB(c.TotalBytes),
			DownloadCount:   c.DownloadCnt,
			PageVisitCount:  c.PageVisits,
			FavoriteCount:   c.FavoriteCnt,
			LastActiveAt:    latestTimestamp(c.LastVisit, c.LastDownload),
		})
	}

	providerMetrics := h.ListTopProviderUsage(r.Context(), 50)
	if providerMetrics == nil {
		providerMetrics = []ProviderMetricOut{}
	}

	scores := []manifests.ProviderScoreOut{}
	if h.Manifests != nil {
		for _, mediaType := range []string{"movie", "series", "anime"} {
			rows, err := h.Manifests.ProviderScores(r.Context(), mediaType)
			if err != nil {
				slog.Warn("admin: provider scores unavailable", "media_type", mediaType)
				continue
			}
			scores = append(scores, rows...)
		}
	}
	httputil.JSON(w, http.StatusOK, adminOverview{
		ProviderScores:  scores,
		UserCount:       len(users),
		AdminCount:      adminCount,
		TotalDownloads:  totalDownloads,
		TotalDownloadGB: roundGB(totalBytes),
		TotalPageVisits: totalPageVisits,
		ActiveStreams:   activeStreams(h),
		Cache:           map[string]string{"type": "memory"},
		UserMetrics:     metrics,
		ProviderMetrics: providerMetrics,
	})
}

// activeStreams reads the live stream count, tolerating a Handler that was
// built without a Streamer.
//
// The field is a *Streamer, and ActiveSessions is an atomic.Int64 inside it, so
// reading it on a nil pointer panics. That is not hypothetical: the test helpers
// in this package construct a Handler by hand and never set the field, and the
// dashboard is the one request that touches it. A dashboard that crashes the
// process takes the whole vault with it, so "not wired up" has to read as zero
// rather than as a nil dereference.
func activeStreams(h *Handler) int64 {
	if h == nil || h.Streamer == nil {
		return 0
	}
	return h.Streamer.ActiveSessions.Load()
}

// roundGB rounds a byte count to two decimal places of gigabytes.
func roundGB(bytes int64) float64 {
	return math.Round(float64(bytes)/1073741824*100) / 100
}

// latestTimestamp returns whichever of the two timestamps is more recent, or nil
// when the user has no recorded activity. Both are SQLite DATETIME strings, so
// they compare correctly as plain text in their canonical zero-padded form.
func latestTimestamp(a, b *string) *string {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case *a > *b:
		return a
	default:
		return b
	}
}
