package handler

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/ttlcache"
)

const (
	maxDownloads   = 4
	prepareTimeout = 90 * time.Second
	ticketTTL      = 15 * time.Second
)

type downloadState struct {
	remux, preparing atomic.Int32
	tickets          ttlcache.Cache[downloadKey, *downloadTicket]
}

type downloadKey struct {
	user  int
	token string
}

type downloadTicket struct {
	reader *io.PipeReader
	body   io.Reader
	header http.Header
	cancel context.CancelFunc
	expiry *time.Timer
}

func (t *downloadTicket) close() {
	t.cancel()
	_ = t.reader.Close()
}

func (h *Handler) acquireRemuxDownload(w http.ResponseWriter) bool {
	return acquireDownload(w, &h.downloads.remux)
}

func acquireDownload(w http.ResponseWriter, n *atomic.Int32) bool {
	if n.Add(1) <= maxDownloads {
		return true
	}
	n.Add(-1)
	httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeServerBusy, "Sunucu meşgul, lütfen daha sonra tekrar deneyin")
	return false
}

// Download preserves the single-request API for external players. The web
// interface checks for a successful first write before starting a native download.
func (h *Handler) Download(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !q.Has("ticket") && q.Get("prepare") != "1" {
		if err := h.downloadStream(w, r); err != nil {
			panic(http.ErrAbortHandler)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	user := middleware.RequireUser(w, r)
	if user == nil {
		return
	}
	if q.Has("ticket") {
		h.redeemDownload(w, r, downloadKey{user.ID, q.Get("ticket")})
		return
	}
	if !acquireDownload(w, &h.downloads.preparing) {
		return
	}

	// Only the viewer, language and URL survive the preparing request. Its body, cookies,
	// pooled router state, and cancellation must not follow the ticket.
	base := h.SyncBase
	if base == nil {
		base = context.Background()
	}
	base = catalog.WithLanguage(base, downloadLanguage(r))
	ctx, cancel := context.WithCancel(context.WithValue(base, middleware.UserContextKey, user))
	u := *r.URL
	req := &http.Request{Method: http.MethodGet, URL: &u, Header: make(http.Header)}
	rd, wr := io.Pipe()
	t := &downloadTicket{reader: rd, body: rd, cancel: cancel}
	out := &preparingWriter{header: make(http.Header), pipe: wr, ready: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if recover() != nil {
				slog.Error("download producer stopped unexpectedly")
				_ = wr.CloseWithError(http.ErrAbortHandler)
			}
		}()
		// Preserve a producer failure across the request boundary. A clean
		// close would tell the browser a truncated response was complete.
		err := h.downloadStream(out, req.WithContext(ctx))
		_ = wr.CloseWithError(err)
	}()

	timer := time.NewTimer(prepareTimeout)
	defer timer.Stop()
	select {
	case <-out.ready:
		if out.status >= 400 && strings.HasPrefix(out.header.Get("Content-Type"), "application/json") {
			w.Header().Set("Content-Type", out.header.Get("Content-Type"))
			w.WriteHeader(out.status)
			_, _ = io.Copy(w, io.LimitReader(rd, 64<<10))
			t.close()
			h.downloads.preparing.Add(-1)
			return
		}
		if out.status == http.StatusOK && strings.HasPrefix(out.header.Get("Content-Disposition"), "attachment") && r.Context().Err() == nil {
			if out.header.Get("Content-Type") == "application/octet-stream" && !t.checkDirectBody(r.Context()) {
				break
			}
			t.header = out.header.Clone()
			key := downloadKey{user.ID, rand.Text()}
			t.expiry = time.AfterFunc(ticketTTL, func() {
				h.downloads.preparing.Add(-1)
				t.close()
			})
			// A server shutdown can interrupt either side of the handoff.
			// Closing the pipe releases a producer blocked in its first Write.
			context.AfterFunc(ctx, func() {
				if t.expiry.Stop() {
					h.downloads.preparing.Add(-1)
				}
				_ = rd.Close()
			})
			h.downloads.tickets.Put(key, t, time.Now().Add(ticketTTL), maxDownloads)
			httputil.JSON(w, http.StatusOK, map[string]string{"ticket": key.token})
			return
		}
	case <-done: // No body was produced.
	case <-timer.C:
	case <-r.Context().Done():
	case <-ctx.Done():
	}
	t.close()
	h.downloads.preparing.Add(-1)
	httputil.ErrorCode(w, http.StatusBadGateway, httputil.CodeDownloadStartFailed, "İndirme başlatılamadı")
}

// The pipe blocks the first write until the owner claims the ticket. An
// unclaimed ticket therefore holds at most the producer's current chunk.
type preparingWriter struct {
	header  http.Header
	status  int
	pipe    *io.PipeWriter
	ready   chan struct{}
	started bool
}

func (w *preparingWriter) Header() http.Header { return w.header }
func (w *preparingWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *preparingWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if !w.started {
		w.WriteHeader(http.StatusOK)
		w.started = true
		close(w.ready)
	}
	return w.pipe.Write(p)
}

func (h *Handler) redeemDownload(w http.ResponseWriter, r *http.Request, key downloadKey) {
	d := &h.downloads
	t, ok := d.tickets.Get(key)
	// Only one caller can stop the expiry callback and take its cleanup duty.
	if !ok || !t.expiry.Stop() {
		w.WriteHeader(http.StatusGone)
		return
	}
	d.tickets.Put(key, nil, time.Time{}, maxDownloads)
	d.preparing.Add(-1)
	defer t.close()
	stop := context.AfterFunc(r.Context(), t.close)
	defer stop()
	for name, values := range t.header {
		w.Header()[name] = values
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Del("Accept-Ranges")
	controller := http.NewResponseController(w)
	defer func() { _ = controller.SetWriteDeadline(time.Time{}) }()
	buf := make([]byte, 64<<10)
	for {
		n, err := t.body.Read(buf)
		if n > 0 {
			_ = controller.SetWriteDeadline(time.Now().Add(30 * time.Second))
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
		}
		if err != nil {
			if err != io.EOF && r.Context().Err() == nil {
				panic(http.ErrAbortHandler)
			}
			return
		}
	}
}

// A direct source can return an error page with HTTP 200. Its response is
// always labeled application/octet-stream by the proxy. Peek only at a small
// prefix and keep those bytes for the real download, even for an unknown format.
var jsonObjectStart = regexp.MustCompile(`^\[?\s*\{\s*"[^"\r\n]+"\s*:`)

func (t *downloadTicket) checkDirectBody(ctx context.Context) bool {
	const limit = 512
	body := bufio.NewReaderSize(t.reader, limit)
	t.body = body
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stop := context.AfterFunc(probe, t.close)
	defer stop()
	first, err := body.Peek(1)
	if err != nil {
		return false
	}
	if strings.IndexByte(" \t\r\n\xef<#{[45", first[0]) < 0 {
		available, _ := body.Peek(body.Buffered())
		if !downloadErrorText(available, true) {
			return true
		}
	}
	p, err := body.Peek(limit)
	if err != nil && err != io.EOF {
		return false
	}
	p = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(p), []byte("\ufeff")))
	mime := http.DetectContentType(p)
	if strings.HasPrefix(mime, "text/plain") && downloadErrorText(p, false) {
		return false
	}
	if bytes.HasPrefix(p, []byte("#EXTM3U")) || strings.HasPrefix(mime, "text/html") {
		return false
	}
	if len(p) > 0 && (p[0] == '[' || p[0] == '{') {
		return !json.Valid(p) && !jsonObjectStart.Match(p)
	}
	return true
}

// Only wait for more bytes if a split first chunk is consistent with a
// common error message. Unknown formats pass through unchanged.
func downloadErrorText(p []byte, partial bool) bool {
	s := strings.ToLower(string(p))
	if len(s) >= 4 && (s[0] == '4' || s[0] == '5') && s[1] >= '0' && s[1] <= '9' && s[2] >= '0' && s[2] <= '9' && s[3] == ' ' {
		s = strings.TrimSpace(s[4:])
	}
	for _, message := range []string{"access denied", "forbidden", "not found", "unauthorized", "bad gateway", "service unavailable", "gateway timeout", "internal server error"} {
		if partial && strings.HasPrefix(message, s) {
			return true
		}
		if rest, ok := strings.CutPrefix(s, message); ok && (rest == "" || strings.IndexByte(" \t\r\n.:,;!-", rest[0]) >= 0) {
			return true
		}
	}
	return false
}
