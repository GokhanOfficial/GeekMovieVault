package handler

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/provider"
)

func TestAttachmentKeepsEpisodeNumbersAndUsesContainer(t *testing.T) {
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/x-matroska; charset=binary")
		w.Header().Set("Content-Disposition", "attachment; filename=Source.mkv")
		_, _ = io.WriteString(w, "movie bytes")
	})
	h, f := playbackHandler(t, nil)
	f.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/no-extension?name=Source.mp4", Format: provider.FormatMP4}
	u := newUser(t, h.DB, "viewer", false)
	c := newFakeCatalog()
	c.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{
			MediaItem: catalog.MediaItem{Title: strings.Repeat("İz", 90)},
			Seasons:   []catalog.Season{{Number: 100, Episodes: []catalog.Episode{{Number: 345, Name: strings.Repeat("夜", 80)}}}},
		}, nil
	}
	h.Catalog = c
	for _, noCatalog := range []bool{false, true} {
		if noCatalog {
			h.Catalog = nil
		}
		rec := doGet(h.Download, downloadURL("stub:1080p:abcdef0123456789", "tmdb:anime:765", "anime", "&season=100&episode=345&format=mp4"), withUser(&u))
		statusIs(t, rec, http.StatusOK)
		_, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
		name := params["filename"]
		if err != nil || !strings.Contains(name, "S100E345") || !strings.HasSuffix(name, ".mkv") || strings.Contains(name, "Source") || !utf8.ValidString(name) || len(name) > maxFilenameBytes {
			t.Errorf("no catalog=%t, bad filename %q (%v)", noCatalog, name, err)
		}
		if !noCatalog && (!strings.Contains(name, "İz") || !strings.Contains(name, "夜")) {
			t.Errorf("long title lost a name: %q", name)
		}
	}
}

func TestDownloadUsesRequestedLanguageThroughPreparation(t *testing.T) {
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = io.WriteString(w, "movie bytes")
	})
	h, f := playbackHandler(t, nil)
	f.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/Old.Name.mp4", Format: provider.FormatMP4}
	u := newUser(t, h.DB, "viewer", false)
	c := newFakeCatalog()
	c.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		title := "Kış"
		if catalog.LanguageOf(ctx) == "de" {
			title = "Schnee im Winter"
		}
		return catalog.Detail{MediaItem: catalog.MediaItem{Title: title, ReleaseDate: "2022-01-01"}}, nil
	}
	h.Catalog = c
	rec := doGet(h.Download, downloadURL("stub:1080p:abcdef0123456789", "tmdb:movie:765", "movie", "&prepare=1"), withUser(&u), func(r *http.Request) { r.Header.Set("X-UI-Language", "de") })
	statusIs(t, rec, http.StatusOK)
	var response struct{ Ticket string }
	decode(t, rec, &response)
	got := doGet(h.Download, "/api/stream/download?ticket="+response.Ticket, withUser(&u))
	statusIs(t, got, http.StatusOK)
	_, params, err := mime.ParseMediaType(got.Header().Get("Content-Disposition"))
	if err != nil || params["filename"] != "Schnee im Winter (2022).mp4" {
		t.Errorf("prepared filename=%q (%v)", params["filename"], err)
	}
}

func TestDirectDownloadContainerPriority(t *testing.T) {
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		switch r.URL.Path {
		case "/misleading.mkv":
			w.Header().Set("Content-Type", "video/mp4")
		case "/fetch":
			http.Redirect(w, r, "/video.mkv", http.StatusFound)
			return
		case "/opaque":
			w.Header().Set("Content-Disposition", "attachment; filename=Source.webm")
		}
		_, _ = io.WriteString(w, "movie bytes")
	})
	h, f := playbackHandler(t, nil)
	u := newUser(t, h.DB, "viewer", false)
	c := newFakeCatalog()
	c.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{MediaItem: catalog.MediaItem{Title: "Kış"}}, nil
	}
	h.Catalog = c
	for i, tc := range []struct{ path, want string }{
		{"/misleading.mkv", "Kış.mp4"},
		{"/fetch", "Kış.mkv"},
		{"/opaque", "Kış.webm"},
		{"/unknown.txt", "Kış.mp4"},
	} {
		f.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + tc.path, Format: provider.FormatMP4}
		rec := doGet(h.Download, downloadURL("stub:1080p:abcdef0123456789", fmt.Sprintf("tmdb:movie:%d", 765+i), "movie", ""), withUser(&u))
		statusIs(t, rec, http.StatusOK)
		_, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
		if err != nil || params["filename"] != tc.want {
			t.Errorf("%s filename=%q want %q (%v)", tc.path, params["filename"], tc.want, err)
		}
	}
}

func TestPlayDownloadWithEpisodeCodeInCatalogName(t *testing.T) {
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = io.WriteString(w, "movie bytes")
	})
	h, f := playbackHandler(t, nil)
	f.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + "/Source.mp4", Format: provider.FormatMP4}
	u := newUser(t, h.DB, "viewer", false)
	c := newFakeCatalog()
	c.detailFn = func(ctx context.Context, id catalog.ID) (catalog.Detail, error) {
		return catalog.Detail{Seasons: []catalog.Season{{Number: 1, Episodes: []catalog.Episode{{Number: 1, Name: "S01E01 - Başlangıç"}}}}}, nil
	}
	h.Catalog = c
	h.mediaCache().upsert(cacheRow{cacheItem(765, "serie", "Gemi", "2022", 7), "tr"})
	rec := doGet(h.Play, playURL("stub:1080p:abcdef0123456789", "tmdb:serie:765", "serie", "&season=1&episode=1&download=1"), withUser(&u))
	statusIs(t, rec, http.StatusOK)
	_, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
	if err != nil || params["filename"] != "Gemi - S01E01 - Başlangıç.mp4" {
		t.Errorf("play download filename=%q (%v)", params["filename"], err)
	}
}
