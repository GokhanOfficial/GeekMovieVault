package models

import "strings"

// tmdbImageHost is the one image host an insecure URL is upgraded for.
const tmdbImageHost = "image.tmdb.org/"

// SecureImageURL upgrades an insecure or protocol-relative TMDB image URL to
// https, because an http image on an https page is mixed content.
//
// Only image.tmdb.org is touched. Its certificate is known and every rendition is
// served on both schemes, so the upgrade cannot break a poster; any other host is
// returned as it is, because an addon's own http-only CDN would simply go blank.
// Migration 014 applies the same rule to the rows already stored.
func SecureImageURL(raw string) string {
	raw = strings.TrimSpace(raw)
	for _, prefix := range []string{"http://", "//"} {
		full := len(prefix) + len(tmdbImageHost)
		if len(raw) >= full && strings.EqualFold(raw[:full], prefix+tmdbImageHost) {
			return "https://" + tmdbImageHost + raw[full:]
		}
	}
	return raw
}
