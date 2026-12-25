package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

// Season 0 is the specials, so it has to reach the sidecar; only a film sends none.
func TestStreamsBodySendsTheSeasonOfASpecial(t *testing.T) {
	for name, tc := range map[string]struct {
		req  StreamRequest
		want bool
	}{
		"special": {StreamRequest{TMDBID: 1, MediaType: "series", Episode: 3}, true},
		"film":    {StreamRequest{TMDBID: 1, MediaType: "movie"}, false},
	} {
		body, err := json.Marshal(requestBodyFor(tc.req))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(body), `"season":0`); got != tc.want {
			t.Errorf("%s: body %s, season 0 sent = %v, want %v", name, body, got, tc.want)
		}
	}
}
