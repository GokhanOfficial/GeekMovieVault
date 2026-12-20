package main

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPublicCapture(t *testing.T) {
	p := probe{simkl: "private-simkl", trakt: "private-trakt", client: &http.Client{}}
	p.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.UserAgent() == "" {
			t.Fatal("unexpected request headers or method")
		}
		q := r.URL.Query()
		switch r.URL.Host {
		case "api.simkl.com":
			if q.Get("client_id") != p.simkl || q.Get("app-name") == "" || q.Get("app-version") == "" {
				t.Fatal("missing SIMKL parameters")
			}
		case "api.trakt.tv":
			if r.Header.Get("trakt-api-key") != p.trakt || r.Header.Get("trakt-api-version") != "2" || q.Has("client_id") {
				t.Fatal("bad Trakt parameters")
			}
		default:
			t.Fatal("unexpected host")
		}
		var body string
		switch r.URL.Path {
		case "/search/id":
			if q.Get("tmdb") != "37854" || q.Get("type") != "show" {
				t.Fatal("wrong search")
			}
			body = `[{"type":"anime","ids":{"simkl":123}}]`
		case "/anime/123":
			body = `{"title":"One Piece","ids":{"simkl":123,"tmdb":"37854"},"url":"?client_id=private-simkl"}`
		case "/anime/episodes/123":
			body = `[{"episode":1},{"episode":1000,"tvdb":{"season":21,"episode":109}},{"episode":1001}]`
		case "/search/tmdb/37854":
			body = `[{"show":{"title":"One Piece","ids":{"trakt":456,"tmdb":37854}}}]`
		case "/shows/456/seasons/21":
			body = `[{"season":21,"number":1000},{"season":21,"number":1001}]`
		default:
			t.Fatal("unexpected endpoint")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	out := t.TempDir()
	for _, provider := range []string{"simkl", "trakt"} {
		if err := p.capture(out, provider, samples[1]); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(out, provider, "one-piece.json"))
		if err != nil || strings.Contains(string(b), "private") || !strings.Contains(string(b), "1000") {
			t.Fatal("invalid capture")
		}
	}
	p.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) { return nil, errors.New(r.URL.String() + p.trakt) })
	err := p.capture(out, "simkl", samples[1])
	if err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("unsafe transport error")
	}
}
