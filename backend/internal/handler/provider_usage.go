package handler

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
)

const (
	providerUsageFlushInterval = 5 * time.Second
	providerUsageWriteTimeout  = 5 * time.Second
)

// ProviderUsageRow mirrors one row of the provider_usage table.
type ProviderUsageRow struct {
	ProviderKey     string  `db:"provider_key"     json:"provider_key"`
	ProviderName    string  `db:"provider_name"    json:"provider_name"`
	BytesStreamed   int64   `db:"bytes_streamed"   json:"bytes_streamed"`
	BytesDownloaded int64   `db:"bytes_downloaded" json:"bytes_downloaded"`
	PlayCount       int     `db:"play_count"       json:"play_count"`
	DownloadCount   int     `db:"download_count"   json:"download_count"`
	LastUsedAt      *string `db:"last_used_at"     json:"last_used_at"`
}

// ProviderMetricOut is the admin overview representation of per-provider
// popularity and byte transfer metrics.
type ProviderMetricOut struct {
	ProviderKey     string  `json:"provider_key"`
	ProviderName    string  `json:"provider_name"`
	BytesStreamed   int64   `json:"bytes_streamed"`
	BytesDownloaded int64   `json:"bytes_downloaded"`
	TotalBytes      int64   `json:"total_bytes"`
	StreamedGB      float64 `json:"streamed_gb"`
	DownloadedGB    float64 `json:"downloaded_gb"`
	TotalGB         float64 `json:"total_gb"`
	PlayCount       int     `json:"play_count"`
	DownloadCount   int     `json:"download_count"`
	LastUsedAt      *string `json:"last_used_at"`
}

type providerUsageDelta struct {
	providerName    string
	bytesStreamed   int64
	bytesDownloaded int64
	playCount       int64
	downloadCount   int64
	lastUsedAt      string
}

// providerUsageTracker batches provider usage deltas in memory and flushes them
// to SQLite in a single transaction every providerUsageFlushInterval (or on
// explicit Flush).
//
// Lock ordering: always acquire flushMu before mu, never mu before flushMu.
type providerUsageTracker struct {
	db      *sqlx.DB
	flushMu sync.Mutex

	mu      sync.Mutex
	pending map[string]*providerUsageDelta
	timer   *time.Timer
}

var (
	providerUsageRegistryMu sync.Mutex
	providerUsageRegistry   = map[*sqlx.DB]*providerUsageTracker{}
)

func getProviderUsageTracker(db *sqlx.DB, create bool) *providerUsageTracker {
	if db == nil {
		return nil
	}
	providerUsageRegistryMu.Lock()
	defer providerUsageRegistryMu.Unlock()

	tracker, ok := providerUsageRegistry[db]
	if !ok && create {
		tracker = &providerUsageTracker{
			db:      db,
			pending: make(map[string]*providerUsageDelta),
		}
		providerUsageRegistry[db] = tracker
	}
	return tracker
}

func unregisterProviderUsageTracker(db *sqlx.DB, tracker *providerUsageTracker) {
	providerUsageRegistryMu.Lock()
	defer providerUsageRegistryMu.Unlock()
	if cur, ok := providerUsageRegistry[db]; ok && cur == tracker {
		delete(providerUsageRegistry, db)
	}
}

func (t *providerUsageTracker) add(providerKey, providerName string, bytes int64, isDownload, isStart bool) {
	key := strings.TrimSpace(providerKey)
	if key == "" {
		return
	}
	if !isStart && bytes <= 0 {
		return
	}
	name := strings.TrimSpace(providerName)
	now := time.Now().UTC().Format(time.RFC3339)

	t.mu.Lock()
	defer t.mu.Unlock()

	d, ok := t.pending[key]
	if !ok {
		d = &providerUsageDelta{}
		t.pending[key] = d
	}
	if name != "" {
		d.providerName = name
	}
	if bytes > 0 {
		if isDownload {
			d.bytesDownloaded += bytes
		} else {
			d.bytesStreamed += bytes
		}
	}
	if isStart {
		if isDownload {
			d.downloadCount++
		} else {
			d.playCount++
		}
	}
	if now > d.lastUsedAt {
		d.lastUsedAt = now
	}
	if t.timer == nil {
		t.timer = time.AfterFunc(providerUsageFlushInterval, func() {
			t.flush()
		})
	}
}

func (t *providerUsageTracker) takePending() map[string]*providerUsageDelta {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	if len(t.pending) == 0 {
		return nil
	}
	batch := t.pending
	t.pending = make(map[string]*providerUsageDelta)
	return batch
}

func (t *providerUsageTracker) restorePending(batch map[string]*providerUsageDelta) {
	if len(batch) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, incoming := range batch {
		cur, ok := t.pending[k]
		if !ok {
			t.pending[k] = incoming
			continue
		}
		if cur.providerName == "" && incoming.providerName != "" {
			cur.providerName = incoming.providerName
		}
		cur.bytesStreamed += incoming.bytesStreamed
		cur.bytesDownloaded += incoming.bytesDownloaded
		cur.playCount += incoming.playCount
		cur.downloadCount += incoming.downloadCount
		if incoming.lastUsedAt > cur.lastUsedAt {
			cur.lastUsedAt = incoming.lastUsedAt
		}
	}
	if t.timer == nil && len(t.pending) > 0 {
		t.timer = time.AfterFunc(providerUsageFlushInterval, func() {
			t.flush()
		})
	}
}

func (t *providerUsageTracker) snapshotPending() map[string]providerUsageDelta {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.pending) == 0 {
		return nil
	}
	out := make(map[string]providerUsageDelta, len(t.pending))
	for k, v := range t.pending {
		out[k] = *v
	}
	return out
}

func isClosedDBErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, sql.ErrConnDone) {
		return true
	}
	return strings.Contains(err.Error(), "database is closed")
}

func (t *providerUsageTracker) flush() {
	t.flushMu.Lock()
	defer t.flushMu.Unlock()

	batch := t.takePending()
	if len(batch) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), providerUsageWriteTimeout)
	defer cancel()

	tx, err := t.db.BeginTxx(ctx, nil)
	if err != nil {
		if isClosedDBErr(err) {
			unregisterProviderUsageTracker(t.db, t)
			return
		}
		slog.Warn("provider_usage: begin flush failed", "count", len(batch), "err", err)
		t.restorePending(batch)
		return
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	stmt, err := tx.PreparexContext(ctx, `
		INSERT INTO provider_usage (
			provider_key, provider_name, bytes_streamed, bytes_downloaded,
			play_count, download_count, last_used_at
		) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider_key) DO UPDATE SET
			provider_name    = CASE WHEN excluded.provider_name <> '' THEN excluded.provider_name ELSE provider_usage.provider_name END,
			bytes_streamed   = provider_usage.bytes_streamed + excluded.bytes_streamed,
			bytes_downloaded = provider_usage.bytes_downloaded + excluded.bytes_downloaded,
			play_count       = provider_usage.play_count + excluded.play_count,
			download_count   = provider_usage.download_count + excluded.download_count,
			last_used_at     = CASE
				WHEN provider_usage.last_used_at IS NULL THEN excluded.last_used_at
				WHEN excluded.last_used_at IS NULL THEN provider_usage.last_used_at
				WHEN excluded.last_used_at > provider_usage.last_used_at THEN excluded.last_used_at
				ELSE provider_usage.last_used_at
			END
	`)
	if err != nil {
		if isClosedDBErr(err) {
			unregisterProviderUsageTracker(t.db, t)
			return
		}
		slog.Warn("provider_usage: prepare flush failed", "count", len(batch), "err", err)
		t.restorePending(batch)
		return
	}
	defer stmt.Close()

	for key, d := range batch {
		var lastUsed any
		if d.lastUsedAt != "" {
			lastUsed = d.lastUsedAt
		}
		if _, err := stmt.ExecContext(ctx,
			key, d.providerName, d.bytesStreamed, d.bytesDownloaded,
			d.playCount, d.downloadCount, lastUsed,
		); err != nil {
			if isClosedDBErr(err) {
				unregisterProviderUsageTracker(t.db, t)
				return
			}
			slog.Warn("provider_usage: upsert failed", "provider_key", key, "err", err)
			t.restorePending(batch)
			return
		}
	}

	if err := tx.Commit(); err != nil {
		if isClosedDBErr(err) {
			unregisterProviderUsageTracker(t.db, t)
			return
		}
		slog.Warn("provider_usage: commit flush failed", "count", len(batch), "err", err)
		t.restorePending(batch)
		return
	}
	committed = true
}

// RecordProviderTransfer accumulates transferred bytes for one provider in
// memory; deltas are flushed to SQLite every 5 seconds or on FlushProviderUsage.
func (h *Handler) RecordProviderTransfer(providerKey, providerName string, bytes int64, isDownload bool) {
	if h == nil || h.DB == nil || bytes <= 0 {
		return
	}
	if tracker := getProviderUsageTracker(h.DB, true); tracker != nil {
		tracker.add(providerKey, providerName, bytes, isDownload, false)
	}
}

// RecordProviderStart increments the play or download counter for one provider
// in memory; deltas are flushed to SQLite every 5 seconds or on FlushProviderUsage.
func (h *Handler) RecordProviderStart(providerKey, providerName string, isDownload bool) {
	if h == nil || h.DB == nil {
		return
	}
	if tracker := getProviderUsageTracker(h.DB, true); tracker != nil {
		tracker.add(providerKey, providerName, 0, isDownload, true)
	}
}

// FlushProviderUsage flushes any pending in-memory provider usage deltas to
// SQLite synchronously. Safe to call on graceful shutdown and in tests.
func (h *Handler) FlushProviderUsage() {
	if h == nil || h.DB == nil {
		return
	}
	if tracker := getProviderUsageTracker(h.DB, false); tracker != nil {
		tracker.flush()
	}
}

// GetProviderUsageMap returns all recorded provider usage rows keyed by
// provider_key, including any un-flushed in-memory deltas.
func (h *Handler) GetProviderUsageMap(ctx context.Context) map[string]ProviderUsageRow {
	out := map[string]ProviderUsageRow{}
	if h == nil || h.DB == nil {
		return out
	}

	tracker := getProviderUsageTracker(h.DB, false)
	if tracker != nil {
		tracker.flushMu.Lock()
		defer tracker.flushMu.Unlock()
	}

	var rows []ProviderUsageRow
	if err := h.DB.SelectContext(ctx, &rows, `
		SELECT provider_key, provider_name, bytes_streamed, bytes_downloaded,
		       play_count, download_count, last_used_at
		  FROM provider_usage`); err != nil {
		slog.Warn("provider_usage: read failed", "err", err)
	} else {
		for _, row := range rows {
			out[row.ProviderKey] = row
		}
	}

	if tracker != nil {
		for key, d := range tracker.snapshotPending() {
			cur, ok := out[key]
			if !ok {
				cur = ProviderUsageRow{ProviderKey: key}
			}
			if d.providerName != "" {
				cur.ProviderName = d.providerName
			}
			cur.BytesStreamed += d.bytesStreamed
			cur.BytesDownloaded += d.bytesDownloaded
			cur.PlayCount += int(d.playCount)
			cur.DownloadCount += int(d.downloadCount)
			if d.lastUsedAt != "" && (cur.LastUsedAt == nil || d.lastUsedAt > *cur.LastUsedAt) {
				ts := d.lastUsedAt
				cur.LastUsedAt = &ts
			}
			out[key] = cur
		}
	}

	return out
}

// ListTopProviderUsage returns provider metrics ordered by total bytes
// transferred descending, then play_count descending, then download_count
// descending, then provider_key ascending.
func (h *Handler) ListTopProviderUsage(ctx context.Context, limit int) []ProviderMetricOut {
	usageMap := h.GetProviderUsageMap(ctx)
	if len(usageMap) == 0 {
		return []ProviderMetricOut{}
	}

	metrics := make([]ProviderMetricOut, 0, len(usageMap))
	for _, row := range usageMap {
		name := row.ProviderName
		if name == "" {
			name = row.ProviderKey
		}
		totalBytes := row.BytesStreamed + row.BytesDownloaded
		metrics = append(metrics, ProviderMetricOut{
			ProviderKey:     row.ProviderKey,
			ProviderName:    name,
			BytesStreamed:   row.BytesStreamed,
			BytesDownloaded: row.BytesDownloaded,
			TotalBytes:      totalBytes,
			StreamedGB:      roundGB(row.BytesStreamed),
			DownloadedGB:    roundGB(row.BytesDownloaded),
			TotalGB:         roundGB(totalBytes),
			PlayCount:       row.PlayCount,
			DownloadCount:   row.DownloadCount,
			LastUsedAt:      row.LastUsedAt,
		})
	}

	sort.Slice(metrics, func(i, j int) bool {
		if metrics[i].TotalBytes != metrics[j].TotalBytes {
			return metrics[i].TotalBytes > metrics[j].TotalBytes
		}
		if metrics[i].PlayCount != metrics[j].PlayCount {
			return metrics[i].PlayCount > metrics[j].PlayCount
		}
		if metrics[i].DownloadCount != metrics[j].DownloadCount {
			return metrics[i].DownloadCount > metrics[j].DownloadCount
		}
		return metrics[i].ProviderKey < metrics[j].ProviderKey
	})

	if limit > 0 && len(metrics) > limit {
		metrics = metrics[:limit]
	}
	return metrics
}

// countingResponseWriter wraps an http.ResponseWriter to count every written
// byte while preserving http.Flusher, io.ReaderFrom, and Unwrap.
type countingResponseWriter struct {
	http.ResponseWriter
	n      int64
	status int // 0 until WriteHeader is called
}

func (w *countingResponseWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *countingResponseWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.n += int64(n)
	return n, err
}

func (w *countingResponseWriter) ReadFrom(r io.Reader) (int64, error) {
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		n, err := rf.ReadFrom(r)
		w.n += n
		return n, err
	}
	return io.Copy(struct{ io.Writer }{w}, r)
}

func (w *countingResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *countingResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *countingResponseWriter) BytesWritten() int64 {
	return w.n
}
