package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/models"
	"geekmovievault/internal/provider"
)

func testProbe(t *testing.T, h *Handler, stream bool, candidates ...provider.Candidate) *httptest.ResponseRecorder {
	t.Helper()
	run := &streamRun{}
	var ids []string
	for _, c := range candidates {
		run.recordCandidate(c)
		ids = append(ids, provider.SourceID(c))
	}
	key := h.Providers.CacheKey(h.streamRequestFor(context.Background(), 603, "movie", 0, 0, false))
	h.streamRuns = map[string]*streamRun{key: run}
	body, _ := json.Marshal(probeRequest{Media: "tmdb:movie:603", Type: "movie", IDs: ids})
	return doRequest(h.ProbeSources, "POST", "/api/media/sources/probe", string(body), withUser(&models.User{ID: 1}), func(r *http.Request) {
		if stream {
			r.Header.Set("Accept", "application/x-ndjson")
		}
	})
}

func TestSourceProbeRejectsURLsAndUnlistedSources(t *testing.T) {
	h, f := playbackHandler(t, nil)
	statusIs(t, doRequest(h.ProbeSources, "POST", "/", "{}"), 401)
	for _, body := range []string{
		`{"media":"tmdb:movie:603","url":"https://example.com","source_ids":["a:b:c"]}`,
		`{"media":"tmdb:movie:603","source_ids":["https://example.com"]}`,
		`{"media":"tmdb:movie:603","source_ids":["a:b:c","a:b:c"]}`,
		`{"media":"tmdb:movie:603","season":1,"episode":1,"source_ids":["a:b:c"]}`,
		`{"media":"tmdb:movie:603","source_ids":[` + strings.Repeat(`"a:b:c",`, 20) + `"a:b:c"]}`,
	} {
		statusIs(t, doRequest(h.ProbeSources, "POST", "/", body, withUser(&models.User{ID: 1})), 400)
	}
	rec := doRequest(h.ProbeSources, "POST", "/", `{"media":"tmdb:movie:603","source_ids":["unknown:hd:abc"]}`, withUser(&models.User{ID: 1}))
	statusIs(t, rec, 200)
	if len(f.resolvedIDs()) > 0 || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatal("unlisted ID triggered resolve")
	}
	rec = testProbe(t, h, false, provider.Candidate{Provider: "stub", URL: "http://127.0.0.1/secret.m3u8"})
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatal("plain HTTP allowed")
	}
}

func TestSourceProbePlaylistBoundedAndCached(t *testing.T) {
	h, _ := playbackHandler(t, nil)
	var calls, active, peak atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		time.Sleep(30 * time.Millisecond)
		_, _ = w.Write([]byte(`#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,NAME="Turkish, 5.1",LANGUAGE="tr",URI="https://secret.test/track"
#EXT-X-MEDIA:TYPE=SUBTITLES,LANGUAGE="en",NAME="https://secret.test/hidden",URI="sub"
#EXT-X-STREAM-INF:BANDWIDTH=4200000,AVERAGE-BANDWIDTH=2000000
high
#EXT-X-STREAM-INF:BANDWIDTH=1200000
low`))
	}))
	defer srv.Close()
	var candidates []provider.Candidate
	for i := range 10 {
		candidates = append(candidates, provider.Candidate{URL: fmt.Sprintf("%s/%d.m3u8?secret", srv.URL, i), Provider: "stub", Format: provider.FormatHLS, Headers: map[string]string{"Cookie": "secret"}})
	}
	for range 2 {
		rec := testProbe(t, h, false, candidates...)
		statusIs(t, rec, 200)
		var rows []sourceInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil || len(rows) != 10 {
			t.Fatalf("rows %s, %v", rec.Body, err)
		}
		row := rows[0]
		if row.Bitrate != 4.2 || row.Direct || row.Audio[0].Title != "Turkish, 5.1" || row.Subtitles[0].Language != "en" || strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), srv.URL) {
			t.Fatal(rec.Body)
		}
	}
	if calls.Load() != 10 || peak.Load() > 4 || peak.Load() < 2 {
		t.Fatalf("calls=%d peak=%d", calls.Load(), peak.Load())
	}
	t.Logf("two ten-source scans, %d upstream calls, peak concurrency %d", calls.Load(), peak.Load())
}

func TestSourceProbeFileUsesPipeAndStreamsMetadata(t *testing.T) {
	h, _ := playbackHandler(t, nil)
	dir := t.TempDir()
	binary := filepath.Join(dir, "ffprobe")
	err := os.WriteFile(binary, []byte(`#!/bin/sh
case "$*" in *https*|*secret*) exit 1;; esac
case "$*" in *"-probesize 2M -analyzeduration 2M"*"-i pipe:0") ;; *) exit 2;; esac
[ "$(cat)" = sample ] || exit 3
echo '{"format":{"format_name":"mov,mp4,m4a","duration":"2"},"streams":[{"codec_type":"video","codec_name":"h264","height":1080},{"codec_type":"audio","codec_name":"aac","channels":6,"tags":{"language":"tur"}}]}'
`), 0755)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=0-2097151" {
			t.Error("wrong sample range")
		}
		w.Header().Set("Content-Range", "bytes 0-5/1050000")
		w.WriteHeader(206)
		_, _ = w.Write([]byte("sample"))
	}))
	defer srv.Close()
	c := provider.Candidate{Provider: "stub", URL: srv.URL + "/film.mp4?secret", Format: provider.FormatMP4}
	rec := testProbe(t, h, true, c)
	var row sourceInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &row); err != nil || !rec.Flushed || row.ID != provider.SourceID(c) || !row.Direct || row.Height != 1080 || row.Bitrate != 4.2 || row.Audio[0].Channels != 6 {
		t.Fatalf("response %s %v", rec.Body, err)
	}
}

func TestSourceProbeScrubsUnknownTrackTags(t *testing.T) {
	h, _ := playbackHandler(t, nil)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,NAME="Unknown",LANGUAGE="unknown",URI="audio1"
#EXT-X-MEDIA:TYPE=AUDIO,NAME="Türkçe",LANGUAGE="tr",URI="audio2"
#EXT-X-MEDIA:TYPE=SUBTITLES,NAME="Untitled",LANGUAGE="und",URI="sub1"
#EXT-X-STREAM-INF:BANDWIDTH=3000000
stream.m3u8`))
	}))
	defer srv.Close()
	rec := testProbe(t, h, false, provider.Candidate{URL: srv.URL + "/master.m3u8", Provider: "provider-a", Format: provider.FormatHLS})
	statusIs(t, rec, 200)
	var rows []sourceInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("rows %s, %v", rec.Body, err)
	}
	row := rows[0]
	if len(row.Audio) != 2 || row.Audio[0].Language != "" || row.Audio[0].Title != "" || row.Audio[1].Language != "tr" {
		t.Fatalf("unexpected audio tracks: %+v", row.Audio)
	}
	if len(row.Subtitles) != 1 || row.Subtitles[0].Language != "" || row.Subtitles[0].Title != "" {
		t.Fatalf("unexpected subtitle tracks: %+v", row.Subtitles)
	}
}
