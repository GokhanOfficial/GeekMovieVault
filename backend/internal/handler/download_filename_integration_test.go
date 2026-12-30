package handler

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/remux"
)

// The browser saves the name on the ticket response, which no longer has the
// episode in its URL. Two episodes can share both the title and the source path.
func TestPreparedDownloadFilenames(t *testing.T) {
	upstream := hlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.m3u8" {
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:3\n#EXTINF:3,\npart.ts\n#EXT-X-ENDLIST\n")
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Disposition", `attachment; filename="Original-Name.mp4"`)
		_, _ = io.WriteString(w, "direct video bytes")
	})
	h, sources := playbackHandler(t, nil)
	user := newUser(t, h.DB, "viewer", false)
	dir := t.TempDir()
	ffmpeg, ffprobe := writeFakeRemuxBinaries(t, dir, "")
	attachTestRemuxManager(t, h, remux.Config{TempDir: dir, FFmpegPath: ffmpeg, FFprobePath: ffprobe})
	fake := newFakeCatalog()
	fake.detailFn = func(_ context.Context, id catalog.ID) (catalog.Detail, error) {
		item := catalog.MediaItem{ID: id.String(), Type: id.Type, Title: "Gökyüzü A.Ş"}
		switch id.Type {
		case catalog.TypeMovie:
			item.Title, item.Year = "Işık No. 7", "2024"
			return catalog.Detail{MediaItem: item}, nil
		case catalog.TypeAnime:
			if id.TMDBID == 99 {
				return catalog.Detail{}, errors.New("catalogue unavailable")
			}
			item.Title = "Gümüş Kanat"
		}
		return catalog.Detail{MediaItem: item, Seasons: []catalog.Season{
			{Number: 1, Episodes: []catalog.Episode{{Number: 2, Name: "Dönüş No. 2"}, {Number: 1, Name: "İlk Gün"}}},
			{Number: 0, Episodes: []catalog.Episode{{Number: 1, Name: "Özel Gösterim"}}},
		}}, nil
	}
	h.Catalog = fake

	for _, tc := range []struct {
		name, media, kind, query string
		source                   provider.Format
		want                     string
	}{
		{"first episode", "tmdb:serie:11", "serie", "&season=1&episode=1&format=mp4", provider.FormatHLS, "Gökyüzü A.Ş - S01E01 - İlk Gün.mp4"},
		{"next episode", "tmdb:serie:11", "serie", "&season=1&episode=2&format=mp4", provider.FormatHLS, "Gökyüzü A.Ş - S01E02 - Dönüş No. 2.mp4"},
		{"missing episode name", "tmdb:serie:11", "serie", "&season=1&episode=3&format=mkv", provider.FormatHLS, "Gökyüzü A.Ş - S01E03.mkv"},
		{"anime special", "tmdb:anime:12", "anime", "&season=0&episode=1&format=mkv", provider.FormatHLS, "Gümüş Kanat - S00E01 - Özel Gösterim.mkv"},
		{"direct anime", "tmdb:anime:12", "anime", "&season=1&episode=1&format=mkv", provider.FormatMP4, "Gümüş Kanat - S01E01 - İlk Gün.mp4"},
		{"direct movie", "tmdb:movie:13", "movie", "&format=mp4", provider.FormatMP4, "Işık No. 7 (2024).mp4"},
		{"unavailable catalogue", "tmdb:anime:99", "anime", "&season=2&episode=123&format=mp4", provider.FormatMP4, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := "/Provider-File.mp4?token=ignored"
			if tc.source == provider.FormatHLS {
				path = "/index.m3u8"
			}
			sources.candidate = provider.Candidate{Provider: "stub", URL: upstream.URL + path, Format: tc.source}
			prepare := downloadURL("stub:1080p:abcdef0123456789", tc.media, tc.kind, "&prepare=1"+tc.query)
			rec := doGet(h.Download, prepare, withUser(&user))
			statusIs(t, rec, http.StatusOK)
			var ready struct{ Ticket string }
			decode(t, rec, &ready)
			if ready.Ticket == "" {
				t.Fatal("missing ticket")
			}
			file := doGet(h.Download, "/api/stream/download?ticket="+url.QueryEscape(ready.Ticket), withUser(&user))
			statusIs(t, file, http.StatusOK)
			disposition, params, err := mime.ParseMediaType(file.Header().Get("Content-Disposition"))
			if err != nil || disposition != "attachment" {
				t.Fatalf("attachment disposition = %q, err = %v", disposition, err)
			}
			got := params["filename"]
			if tc.want != "" {
				if got != tc.want {
					t.Errorf("filename = %q, want %q", got, tc.want)
				}
			} else if !strings.Contains(got, "S02E123") || !strings.HasSuffix(got, ".mp4") || strings.Contains(got, "Provider-File") || strings.Contains(got, "Original-Name") {
				t.Errorf("fallback filename = %q, want a source-independent episode name", got)
			}
		})
	}
}
