package models

import "testing"

func TestSecureImageURL(t *testing.T) {
	cases := map[string]string{
		"":                                         "",
		"http://image.tmdb.org/t/p/w500/a.jpg":     "https://image.tmdb.org/t/p/w500/a.jpg",
		"HTTP://Image.TMDB.org/t/p/w500/A.jpg":     "https://image.tmdb.org/t/p/w500/A.jpg",
		" http://image.tmdb.org/t/p/w500/a.jpg ":   "https://image.tmdb.org/t/p/w500/a.jpg",
		"//image.tmdb.org/t/p/w500/a.jpg":          "https://image.tmdb.org/t/p/w500/a.jpg",
		"https://image.tmdb.org/t/p/w500/a.jpg":    "https://image.tmdb.org/t/p/w500/a.jpg",
		"http://cdn.example/poster.jpg":            "http://cdn.example/poster.jpg",
		"//cdn.example/poster.jpg":                 "//cdn.example/poster.jpg",
		"http://image.tmdb.org.evil.test/a.jpg":    "http://image.tmdb.org.evil.test/a.jpg",
		"http://cdn.example/?u=//image.tmdb.org/a": "http://cdn.example/?u=//image.tmdb.org/a",
		"/t/p/w500/a.jpg":                          "/t/p/w500/a.jpg",
	}
	for raw, want := range cases {
		if got := SecureImageURL(raw); got != want {
			t.Errorf("SecureImageURL(%q) = %q, want %q", raw, got, want)
		}
	}
}
