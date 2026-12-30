package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	chimw "github.com/go-chi/chi/v5/middleware"

	"geekmovievault/internal/httputil"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/remux"
)

func TestPreparedDownloadOneOwnerOneTransfer(t *testing.T) {
	var requests atomic.Int32
	upstream := hlsServer(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = io.WriteString(w, "first byte and the rest")
	})
	h, fake := playbackHandler(t, nil)
	fake.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/film.mp4", Format: provider.FormatMP4}
	owner := newUser(t, h.DB, "owner", false)
	other := newUser(t, h.DB, "other", false)
	prepare := downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&prepare=1&format=mp4")
	rec := doGet(h.Download, prepare, withUser(&owner))
	statusIs(t, rec, http.StatusOK)
	var response struct {
		Ticket string `json:"ticket"`
	}
	decode(t, rec, &response)
	if response.Ticket == "" || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Disposition") != "" {
		t.Fatal("missing ticket or unsafe headers")
	}
	fetch := "/api/stream/download?ticket=" + response.Ticket
	statusIs(t, doGet(h.Download, fetch), http.StatusUnauthorized)
	statusIs(t, doGet(h.Download, fetch, withUser(&other)), http.StatusGone)
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { results <- doGet(h.Download, fetch, withUser(&owner)) }()
	}
	var ok, expired int
	for range 2 {
		got := <-results
		switch got.Code {
		case http.StatusOK:
			ok++
			if got.Body.String() != "first byte and the rest" || !strings.Contains(got.Header().Get("Content-Disposition"), "attachment") || got.Header().Get("Cache-Control") != "no-store" {
				t.Error("original stream or headers lost")
			}
		case http.StatusGone:
			expired++
			if got.Body.Len() != 0 || got.Header().Get("Content-Disposition") != "" {
				t.Error("stale ticket served a file")
			}
		}
	}
	if ok != 1 || expired != 1 || requests.Load() != 1 {
		t.Fatalf("transfers=%d, rejected=%d, upstream opens=%d", ok, expired, requests.Load())
	}
}

func TestPreparedDownloadReturnsStartupErrorsWithoutAttachment(t *testing.T) {
	upstream := hlsServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	h, fake := playbackHandler(t, nil)
	fake.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/film.mp4", Format: provider.FormatMP4}
	owner := newUser(t, h.DB, "owner", false)
	prepare := downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&prepare=1")
	statusIs(t, doGet(h.Download, prepare), http.StatusUnauthorized)
	for _, tc := range []struct {
		extra  string
		status int
		code   string
	}{
		{"&format=avi", 400, httputil.CodeInvalidDownloadFormat},
		{"", 502, httputil.CodeUpstreamUnavailable},
		{"&subtitle=missing", 422, httputil.CodeDownloadSubtitleFailed},
	} {
		rec := doGet(h.Download, prepare+tc.extra, withUser(&owner))
		statusIs(t, rec, tc.status)
		var response struct{ Code, Detail string }
		decode(t, rec, &response)
		if response.Code != tc.code || response.Detail == "" || rec.Header().Get("Content-Disposition") != "" {
			t.Errorf("startup error: %+v, headers %v", response, rec.Header())
		}
	}
}

func TestPreparedDownloadCancellation(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(stopped)
	})
	h, fake := playbackHandler(t, nil)
	fake.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/film.mp4", Format: provider.FormatMP4}
	owner := newUser(t, h.DB, "owner", false)
	prepare := downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&prepare=1")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req := withContextUser(httptest.NewRequestWithContext(ctx, http.MethodGet, prepare, nil), &owner)
	returned := make(chan struct{})
	go func() { h.Download(httptest.NewRecorder(), req); close(returned) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("upstream did not start")
	}
	cancel()
	for _, done := range []chan struct{}{returned, stopped} {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("client cancellation did not stop preparation")
		}
	}
}

func TestPreparedDownloadEmptyWriteDoesNotBlock(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	out := &preparingWriter{pipe: writer, ready: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		_, _ = out.Write(nil)
		close(done)
	}()
	select {
	case <-done:
	case <-out.ready:
		t.Fatal("an empty write announced a ticket")
	case <-time.After(time.Second):
		t.Fatal("empty write blocked before a ticket was available")
	}
}

func TestPreparedDownloadReleasesWaitingProducer(t *testing.T) {
	for _, when := range []string{"unclaimed", "shutdown", "disconnect"} {
		t.Run(when, func(t *testing.T) {
			stopped := make(chan struct{})
			unblock := make(chan struct{})
			upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "video/mp4")
				_, _ = io.WriteString(w, "first bytes")
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					close(stopped)
				case <-unblock:
				}
			})
			defer close(unblock)
			h, fake := playbackHandler(t, nil)
			ctx, shutdown := context.WithCancel(t.Context())
			defer shutdown()
			h.SyncBase = ctx
			fake.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/film.mp4", Format: provider.FormatMP4}
			owner := newUser(t, h.DB, "owner", false)
			prepare := downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&prepare=1")
			rec := doGet(h.Download, prepare, withUser(&owner))
			statusIs(t, rec, http.StatusOK)
			var body struct{ Ticket string }
			decode(t, rec, &body)
			fetch := "/api/stream/download?ticket=" + body.Ticket
			switch when {
			case "unclaimed":
				// Trigger the real expiry callback without a wall-clock delay.
				ticket, ok := h.downloads.tickets.Get(downloadKey{owner.ID, body.Ticket})
				if !ok || !ticket.expiry.Reset(0) {
					t.Fatal("missing expiry timer")
				}
			case "shutdown":
				shutdown()
			case "disconnect":
				reqCtx, disconnect := context.WithCancel(t.Context())
				defer disconnect()
				req := withContextUser(httptest.NewRequestWithContext(reqCtx, http.MethodGet, fetch, nil), &owner)
				got := &cancelOnWrite{httptest.NewRecorder(), disconnect}
				returned := make(chan struct{})
				go func() { h.Download(got, req); close(returned) }()
				select {
				case <-returned:
					if got.Body.String() != "first bytes" {
						t.Fatal("lost the pending chunk")
					}
				case <-time.After(2 * time.Second):
					t.Fatal("disconnect did not unblock the reader")
				}
			}
			select {
			case <-stopped:
			case <-time.After(2 * time.Second):
				t.Fatal("download did not release its upstream")
			}
			// Shutdown cancels the HTTP transport and the ticket independently.
			waitFor(t, func() bool { return h.downloads.preparing.Load() == 0 })
			statusIs(t, doGet(h.Download, fetch, withUser(&owner)), http.StatusGone)
		})
	}
}

type cancelOnWrite struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w *cancelOnWrite) Write(p []byte) (int, error) {
	defer w.cancel()
	return w.ResponseRecorder.Write(p)
}

func TestPreparedDirectDownloadDoesNotSaveErrorDocuments(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		reject     bool
	}{
		{"html", " \r\n<!DOCTYPE html><body>expired</body>", true},
		{"json", "\xef\xbb\xbf\n{\"error\":\"expired\"}", true},
		{"array", "[{\"error\":\"expired\"}]", true},
		{"playlist", "#EXTM3U\n#EXT-X-ENDLIST\n", true},
		{"denied", "Access denied. Your link expired.", true},
		{"forbidden", "403 FORBIDDEN", true},
		{"not found", "Not Found\n", true},
		{"unauthorized", "Unauthorized: expired", true},
		{"gateway", "502 Bad gateway", true},
		{"short binary", "Access denied\x00\x01", false},
		{"unknown text", "Access granted", false},
		{"binary", "{\x00\x01\x02", false},
		{"short", "#E", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := hlsServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "video/mp4")
				_, _ = io.WriteString(w, tc.body[:1])
				w.(http.Flusher).Flush()
				_, _ = io.WriteString(w, tc.body[1:])
			})
			h, fake := playbackHandler(t, nil)
			fake.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/film.mp4", Format: provider.FormatMP4}
			owner := newUser(t, h.DB, "owner", false)
			prepare := downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&prepare=1")
			rec := doGet(h.Download, prepare, withUser(&owner))
			if tc.reject {
				statusIs(t, rec, http.StatusBadGateway)
				if decodeMap(t, rec)["code"] != "download_start_failed" || rec.Header().Get("Content-Disposition") != "" {
					t.Fatal("sent a document as video")
				}
				return
			}
			statusIs(t, rec, http.StatusOK)
			var body struct{ Ticket string }
			decode(t, rec, &body)
			got := doGet(h.Download, "/api/stream/download?ticket="+body.Ticket, withUser(&owner))
			if got.Body.String() != tc.body {
				t.Fatal("lost unknown media bytes")
			}
		})
	}
}

func TestPreparedDownloadAbortsTruncatedResponse(t *testing.T) {
	for _, format := range []provider.Format{provider.FormatHLS, provider.FormatMP4} {
		t.Run(string(format), func(t *testing.T) {
			upstream := hlsServer(t, func(w http.ResponseWriter, _ *http.Request) {
				if format == provider.FormatHLS {
					_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:5\n#EXTINF:5,\npart\n#EXT-X-ENDLIST\n")
					return
				}
				_, _ = io.WriteString(w, strings.Repeat("x", 65536))
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			})
			h, fake := playbackHandler(t, nil)
			fake.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/film", Format: format}
			dir := t.TempDir()
			ffmpeg, ffprobe := writeFakeRemuxBinaries(t, dir, "")
			if err := os.WriteFile(ffmpeg, []byte("#!/bin/sh\nhead -c 65536 /dev/zero\nexit 1\n"), 0755); err != nil {
				t.Fatal(err)
			}
			attachTestRemuxManager(t, h, remux.Config{TempDir: dir, FFmpegPath: ffmpeg, FFprobePath: ffprobe})
			owner := newUser(t, h.DB, "owner", false)
			prepare := downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:603", "movie", "&prepare=1&format=mp4")
			rec := doGet(h.Download, prepare, withUser(&owner))
			statusIs(t, rec, http.StatusOK)
			var body struct{ Ticket string }
			decode(t, rec, &body)
			server := httptest.NewServer(chimw.Recoverer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				h.Download(w, withContextUser(r, &owner))
			})))
			defer server.Close()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/api/stream/download?ticket="+body.Ticket, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			n, err := io.Copy(io.Discard, resp.Body)
			if resp.StatusCode != http.StatusOK || n == 0 || !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("truncated stream status=%d bytes=%d error=%v", resp.StatusCode, n, err)
			}
		})
	}
}
