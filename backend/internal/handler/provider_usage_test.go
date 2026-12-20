package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"geekmovievault/internal/config"
	"geekmovievault/internal/manifests"
)

func TestProviderUsageBatchedRecordFlushAndQuery(t *testing.T) {
	h, _ := newTestHandler(t)
	ctx := context.Background()

	// Concurrent recording from many goroutines should be race-free and batched in memory.
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.RecordProviderStart("3-imu", "Imu", false)
			h.RecordProviderTransfer("3-imu", "Imu", 1024*1024, false)
			h.RecordProviderStart("4-provider-b", "ProviderB", true)
			h.RecordProviderTransfer("4-provider-b", "ProviderB", 2*1024*1024, true)
		}()
	}
	wg.Wait()

	// Nothing flushed to SQLite yet (proving batching avoids per-segment SQLite writes).
	var rowCount int
	if err := h.DB.Get(&rowCount, `SELECT COUNT(*) FROM provider_usage`); err != nil {
		t.Fatalf("count provider_usage before flush: %v", err)
	}
	if rowCount != 0 {
		t.Fatalf("provider_usage has %d rows before flush, want 0 (expected batched writes)", rowCount)
	}

	// Live read merges pending deltas so admin UI stays up-to-the-second.
	live := h.GetProviderUsageMap(ctx)
	if live["3-imu"].PlayCount != 10 || live["3-imu"].BytesStreamed != 10*1024*1024 {
		t.Errorf("live 3-imu = %+v, want 10 plays and 10 MiB streamed", live["3-imu"])
	}

	// Explicit flush commits to SQLite.
	h.FlushProviderUsage()

	if err := h.DB.Get(&rowCount, `SELECT COUNT(*) FROM provider_usage`); err != nil {
		t.Fatalf("count provider_usage after flush: %v", err)
	}
	if rowCount != 2 {
		t.Fatalf("provider_usage has %d rows after flush, want 2", rowCount)
	}

	// A subsequent record with an empty providerName must NOT blank the stored name.
	h.RecordProviderTransfer("3-imu", "", 5*1024*1024, true)
	h.FlushProviderUsage()

	top := h.ListTopProviderUsage(ctx, 10)
	if len(top) != 2 {
		t.Fatalf("ListTopProviderUsage returned %d rows, want 2", len(top))
	}
	// 4-provider-b has 20 MiB, 3-imu has 15 MiB -> 4-provider-b first.
	if top[0].ProviderKey != "4-provider-b" || top[0].TotalBytes != 20*1024*1024 || top[0].DownloadCount != 10 {
		t.Errorf("top[0] = %+v, want 4-provider-b with 20 MiB and 10 downloads", top[0])
	}
	if top[1].ProviderKey != "3-imu" || top[1].ProviderName != "Imu" ||
		top[1].BytesStreamed != 10*1024*1024 || top[1].BytesDownloaded != 5*1024*1024 ||
		top[1].TotalBytes != 15*1024*1024 || top[1].PlayCount != 10 {
		t.Errorf("top[1] = %+v, want 3-imu named Imu with 10 MiB streamed + 5 MiB downloaded", top[1])
	}
	if top[0].LastUsedAt == nil || *top[0].LastUsedAt == "" {
		t.Error("top[0].LastUsedAt is empty")
	}

	// Limit is honoured.
	limited := h.ListTopProviderUsage(ctx, 1)
	if len(limited) != 1 || limited[0].ProviderKey != "4-provider-b" {
		t.Errorf("ListTopProviderUsage(limit=1) = %+v, want [4-provider-b]", limited)
	}
}

type readerFromRecorder struct {
	*httptest.ResponseRecorder
	usedReadFrom bool
}

func (r *readerFromRecorder) ReadFrom(src io.Reader) (int64, error) {
	r.usedReadFrom = true
	return io.Copy(r.ResponseRecorder, src)
}

func TestCountingResponseWriterCountsWriteAndCopyAndFlushes(t *testing.T) {
	rec := &readerFromRecorder{ResponseRecorder: httptest.NewRecorder()}
	cw := &countingResponseWriter{ResponseWriter: rec}

	if _, err := cw.Write([]byte("hello ")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	// Plain io.Reader (without io.WriterTo) exercises io.Copy -> ReadFrom.
	if _, err := io.Copy(cw, struct{ io.Reader }{bytes.NewBufferString("world")}); err != nil {
		t.Fatalf("io.Copy(plain reader): %v", err)
	}
	// *bytes.Buffer implements io.WriterTo, exercising WriteTo -> Write.
	if _, err := io.Copy(cw, bytes.NewBufferString("!")); err != nil {
		t.Fatalf("io.Copy(WriterTo): %v", err)
	}
	cw.Flush()

	if !rec.Flushed {
		t.Error("Flush did not forward to underlying ResponseWriter")
	}
	if !rec.usedReadFrom {
		t.Error("io.Copy did not delegate to underlying io.ReaderFrom")
	}
	if cw.BytesWritten() != 12 || cw.n != 12 {
		t.Errorf("BytesWritten = %d (n=%d), want 12", cw.BytesWritten(), cw.n)
	}
	if cw.Unwrap() != rec {
		t.Error("Unwrap did not return underlying ResponseWriter")
	}
}

func TestUpdateManifestProviderAndUsageMetricsInManifestList(t *testing.T) {
	h := newManifestHandler(t, &config.Config{})
	ctx := context.Background()

	if err := h.Manifests.ReplaceProviders(ctx, "3", []manifests.ProviderRow{
		{ProviderID: "imu", Name: "Imu", Filename: "providers/imu.js", Categories: []string{"movie"}},
		{ProviderID: "provider-series", Name: "ProviderSeries", Filename: "providers/provider-series.js", Categories: []string{"series"}},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	h.RecordProviderStart("3-imu", "Imu", false)
	h.RecordProviderTransfer("3-imu", "Imu", 4096, false)
	h.RecordProviderStart("3-imu", "Imu", true)
	h.RecordProviderTransfer("3-imu", "Imu", 8192, true)
	h.FlushProviderUsage()

	// Disable imu via PUT /api/admin/manifests/3/providers/imu
	rec := doRequest(h.UpdateManifestProvider, http.MethodPut,
		"/api/admin/manifests/3/providers/imu",
		`{"enabled":false}`,
		withPathValue("manifestID", "3"),
		withPathValue("providerID", "imu"))
	statusIs(t, rec, http.StatusOK)

	var resp manifestResponse
	decode(t, rec, &resp)
	byID := map[string]manifestProviderOut{}
	for _, p := range resp.Providers {
		byID[p.ID] = p
	}
	imu := byID["imu"]
	if imu.Enabled {
		t.Error("imu.enabled = true after disable request, want false")
	}
	if imu.BytesStreamed != 4096 || imu.BytesDownloaded != 8192 || imu.TotalBytes != 12288 ||
		imu.PlayCount != 1 || imu.DownloadCount != 1 {
		t.Errorf("imu usage fields = %+v, want streamed=4096 downloaded=8192 total=12288 plays=1 downloads=1", imu)
	}
	if !byID["provider-series"].Enabled {
		t.Error("provider-series.enabled = false, want sibling untouched")
	}

	// Re-enable imu.
	rec = doRequest(h.UpdateManifestProvider, http.MethodPut,
		"/api/admin/manifests/3/providers/imu",
		`{"enabled":true}`,
		withPathValue("manifestID", "3"),
		withPathValue("providerID", "imu"))
	statusIs(t, rec, http.StatusOK)
	decode(t, rec, &resp)
	for _, p := range resp.Providers {
		if p.ID == "imu" && !p.Enabled {
			t.Error("imu.enabled = false after re-enable request, want true")
		}
	}

	// Missing provider -> 404.
	missingProv := doRequest(h.UpdateManifestProvider, http.MethodPut,
		"/api/admin/manifests/3/providers/nope",
		`{"enabled":false}`,
		withPathValue("manifestID", "3"),
		withPathValue("providerID", "nope"))
	statusIs(t, missingProv, http.StatusNotFound)

	// Missing manifest -> 404.
	missingMan := doRequest(h.UpdateManifestProvider, http.MethodPut,
		"/api/admin/manifests/9999/providers/imu",
		`{"enabled":false}`,
		withPathValue("manifestID", "9999"),
		withPathValue("providerID", "imu"))
	statusIs(t, missingMan, http.StatusNotFound)

	// Nil store -> 503.
	empty := &Handler{}
	unwired := doRequest(empty.UpdateManifestProvider, http.MethodPut,
		"/api/admin/manifests/3/providers/imu",
		`{"enabled":false}`,
		withPathValue("manifestID", "3"),
		withPathValue("providerID", "imu"))
	statusIs(t, unwired, http.StatusServiceUnavailable)
}

func TestAdminOverviewIncludesProviderMetrics(t *testing.T) {
	h, _ := newTestHandler(t)
	admin := newUser(t, h.DB, "root", true)

	// Empty state returns [] (never null) for provider_metrics.
	rec := doRequest(h.AdminOverview, http.MethodGet, "/api/admin/overview", "", withUser(&admin))
	statusIs(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), `"provider_metrics":null`) {
		t.Fatalf("overview returned null provider_metrics: %s", rec.Body.String())
	}

	// Record 2 GB streamed on 3-imu and 1 GB downloaded on 4-provider-b.
	const giB = 1024 * 1024 * 1024
	h.RecordProviderStart("3-imu", "Imu", false)
	h.RecordProviderStart("3-imu", "Imu", false)
	h.RecordProviderTransfer("3-imu", "Imu", 2*giB, false)
	h.RecordProviderStart("4-provider-b", "ProviderB", true)
	h.RecordProviderTransfer("4-provider-b", "ProviderB", giB, true)
	h.FlushProviderUsage()

	rec = doRequest(h.AdminOverview, http.MethodGet, "/api/admin/overview", "", withUser(&admin))
	statusIs(t, rec, http.StatusOK)

	var body struct {
		ProviderMetrics []ProviderMetricOut `json:"provider_metrics"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if len(body.ProviderMetrics) != 2 {
		t.Fatalf("provider_metrics len = %d, want 2", len(body.ProviderMetrics))
	}
	if body.ProviderMetrics[0].ProviderKey != "3-imu" || body.ProviderMetrics[0].TotalGB != 2 || body.ProviderMetrics[0].PlayCount != 2 {
		t.Errorf("provider_metrics[0] = %+v, want 3-imu 2 GB 2 plays", body.ProviderMetrics[0])
	}
	if body.ProviderMetrics[1].ProviderKey != "4-provider-b" || body.ProviderMetrics[1].DownloadedGB != 1 || body.ProviderMetrics[1].DownloadCount != 1 {
		t.Errorf("provider_metrics[1] = %+v, want 4-provider-b 1 GB downloaded 1 download", body.ProviderMetrics[1])
	}
}
