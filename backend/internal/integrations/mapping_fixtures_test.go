package integrations

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
)

type mappingRecord struct {
	IDs      json.RawMessage
	Episodes []struct {
		Absolute        int `json:"number_abs"`
		Season          *int
		Episode, Number int
		TMDB, TVDB      json.RawMessage
	}
}

func TestMappingFixtures(t *testing.T) {
	for _, source := range []string{"synthetic", "live"} {
		for _, provider := range []string{ProviderSimkl, ProviderTrakt} {
			for _, slug := range []string{"the-expanse", "one-piece", "attack-on-titan", "frieren", "game-of-thrones", "the-matrix"} {
				t.Run(source+"/"+provider+"/"+slug, func(t *testing.T) {
					root := "testdata/mapping"
					if source == "live" {
						root = filepath.Join(root, "live")
					}
					path := filepath.Join(root, provider, slug+".json")
					data, err := os.ReadFile(path)
					if os.IsNotExist(err) {
						t.Skipf("missing mapping fixture %s (use cmd/syncprobe for live data)", path)
					}
					if err != nil {
						t.Fatal(err)
					}
					var f struct {
						Synthetic bool `json:"_synthetic"`
						Records   []mappingRecord
					}
					if err = json.Unmarshal(data, &f); err != nil {
						t.Fatal(err)
					}
					if f.Synthetic != (source == "synthetic") {
						t.Fatal("incorrect fixture provenance")
					}
					checkMappingRecords(t, provider, slug, f.Records, f.Synthetic)
				})
			}
		}
	}
}

// The catalogue has no watch state. Wrap one observed episode at a time
// in a watched response so swapped mappings cannot pass as an unordered set.
func checkMappingRecords(t *testing.T, provider, slug string, records []mappingRecord, synthetic bool) {
	tmdb := map[string]int{"the-expanse": 63639, "one-piece": 37854, "attack-on-titan": 1429, "frieren": 209867, "game-of-thrones": 1399, "the-matrix": 603}[slug]
	anchors := map[string][]EpisodeKey{
		"the-expanse": {{5, 5}, {5, 6}}, "one-piece": {{21, 1000}, {21, 1001}},
		"attack-on-titan": {{4, 16}, {4, 17}}, "frieren": {{1, 1}}, "game-of-thrones": {{0, 1}},
	}[slug]
	simkl := provider == ProviderSimkl
	anime := simkl && (slug == "one-piece" || slug == "attack-on-titan" || slug == "frieren")
	bucket, kind := "shows", "serie"
	if anime {
		bucket, kind = "anime", "anime"
	}
	if slug == "the-matrix" {
		bucket, kind = "movies", "movie"
	}
	mediaID := fmt.Sprintf("tmdb:%s:%d", kind, tmdb)
	if kind == "movie" {
		if len(records) != 1 {
			t.Fatal("expected one movie")
		}
		entry := map[string]any{"movie": map[string]any{"ids": records[0].IDs}, "status": "completed"}
		replayMapping(t, provider, bucket, entry, mediaID, EpisodeKey{}, "")
		return
	}
	seen := 0
	for _, r := range records {
		var ids struct{ Simkl, MAL flexInt }
		if err := json.Unmarshal(r.IDs, &ids); err != nil {
			t.Fatal(err)
		}
		for _, ep := range r.Episodes {
			if seen >= len(anchors) {
				t.Fatal("unexpected extra episode")
			}
			want := anchors[seen]
			seen++
			n := ep.Number
			if simkl {
				n = ep.Episode
			}
			season := 1
			if ep.Season != nil {
				season = *ep.Season
			} else if !anime {
				t.Fatal("missing season")
			}
			sourceNumber := want.Episode
			if anime && slug == "attack-on-titan" {
				if seen == 2 {
					sourceNumber = 1
				}
				if ids.MAL != []flexInt{40028, 48583}[seen-1] {
					t.Fatal("wrong AoT cour")
				}
			}
			if !simkl && ep.Absolute > 0 && (slug == "one-piece" || slug == "attack-on-titan") {
				absolute := want.Episode
				if slug == "attack-on-titan" {
					absolute += 59
				}
				if ep.Absolute != absolute {
					t.Fatalf("absolute %d, want %d", ep.Absolute, absolute)
				}
			}
			if n != sourceNumber || (!anime && season != want.Season) {
				t.Fatalf("wrong source anchor %dx%d for %+v", season, n, want)
			}
			if slug == "the-expanse" && n == 6 {
				continue
			} // aired, still unwatched
			remote := ""
			if anime && len(ep.TMDB) == 0 {
				if synthetic && !(slug == "one-piece" && n == 1001) {
					t.Fatal("missing synthetic TMDB mapping")
				}
				remote = fmt.Sprintf("simkl:%d:s%de%d", ids.Simkl, season, n)
			}
			episode := map[string]any{"number": n, "tmdb": ep.TMDB, "tvdb": ep.TVDB}
			entry := map[string]any{"show": map[string]any{"ids": r.IDs}, "status": "completed",
				"seasons": []any{map[string]any{"number": season, "episodes": []any{episode}}}}
			watched := replayMapping(t, provider, bucket, entry, mediaID, want, remote)
			if slug == "the-expanse" || slug == "game-of-thrones" {
				next, reason := EpisodeKey{5, 6}, "next"
				if slug == "game-of-thrones" {
					next, reason = EpisodeKey{1, 1}, "start"
				}
				aired := func(k EpisodeKey) catalog.Season {
					return catalog.Season{Number: k.Season, Episodes: []catalog.Episode{{Number: k.Episode, AirDate: "2020-01-01"}}}
				}
				got := ResolveNextUp([]catalog.Season{aired(want), aired(next)}, watched, nil, false, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
				if got.EpisodeKey != next || got.Reason != reason {
					t.Fatalf("next-up = %+v", got)
				}
			}
		}
	}
	if seen != len(anchors) {
		t.Fatalf("got %d anchors, want %d", seen, len(anchors))
	}
}

func replayMapping(t *testing.T, provider, bucket string, entry map[string]any, mediaID string, want EpisodeKey, remote string) []WatchedItem {
	t.Helper()
	svc, u := pullServer(t, provider, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/activities", "/sync/last_activities":
			fmt.Fprint(w, `{"all":"2025-01-01T00:00:00Z"}`)
		case "/sync/all-items/" + bucket:
			_ = json.NewEncoder(w).Encode(map[string]any{bucket: []any{entry}})
		case "/sync/watched/" + bucket:
			w.Header().Set("X-Pagination-Page-Count", "1")
			_ = json.NewEncoder(w).Encode([]any{entry})
		case "/sync/watched/movies", "/sync/watched/shows", "/sync/watchlist":
			w.Header().Set("X-Pagination-Item-Count", "0")
			fmt.Fprint(w, "[]")
		default:
			fmt.Fprint(w, "{}")
		}
	})
	if _, _, err := svc.SyncProvider(t.Context(), u, provider); err != nil {
		t.Fatal(err)
	}
	rows, err := svc.Store.ListWatched(t.Context(), u, mediaID)
	if err != nil {
		t.Fatal(err)
	}
	var total int
	if err = svc.Store.db.Get(&total, "SELECT count(*) FROM watched_items"); err != nil {
		t.Fatal(err)
	}
	if remote != "" {
		var reason string
		err = svc.Store.db.Get(&reason, "SELECT reason FROM sync_unmatched WHERE remote_key=?", remote)
		if err != nil || reason != "missing TMDB episode mapping" || total != 0 {
			t.Fatalf("unmatched %s: %q, watched=%d, err=%v", remote, reason, total, err)
		}
	} else if total != 1 || len(rows) != 1 || rows[0].EpisodeKey != want {
		t.Fatalf("%s: got %+v, want %+v", mediaID, rows, want)
	}
	return rows
}
