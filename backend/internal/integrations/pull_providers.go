package integrations

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Both APIs wrap the TMDB identifiers in show/movie and put episode history
// alongside it. SIMKL's alternate numbering lives on each episode.
type pullMedia struct {
	Title string
	Year  flexInt
	IDs   struct {
		TMDB, Simkl, Trakt flexInt
		IMDb               json.RawMessage
	}
}
type pullEpisode struct {
	Number  flexInt
	Watched string `json:"watched_at"`
	Last    string `json:"last_watched_at"`
	TMDB    *struct {
		Season  *flexInt
		Episode flexInt
	}
}
type pullEntry struct {
	Status      string
	Movie, Show *pullMedia
	Last        string `json:"last_watched_at"`
	Watched     string `json:"watched_at"`
	Seasons     []struct {
		Number   *flexInt
		Episodes []pullEpisode
	}
}

func (e pullEntry) media(bucket string) (*pullMedia, string) {
	if e.Movie != nil {
		return e.Movie, "movie"
	}
	if bucket == "anime" {
		return e.Show, "anime"
	}
	return e.Show, "serie"
}

func (m *pullMedia) item(kind string) ListItem {
	tmdb := int(m.IDs.TMDB)
	item := ListItem{MediaID: CanonicalMediaID(kind, tmdb), MediaType: kind, TMDBID: tmdb, Title: m.Title}
	if m.Year > 0 {
		item.Year = strconv.Itoa(int(m.Year))
	}
	if len(m.IDs.IMDb) > 0 && string(m.IDs.IMDb) != "null" {
		item.IMDbID = strings.Trim(string(m.IDs.IMDb), `"`)
	}
	return item
}

func (b *pullBatch) episodes(entry pullEntry, item ListItem, key string, bit int) {
	// A combined TMDB episode can occupy the same coordinate as an
	// unmapped TVDB episode (e.g. Medium 3x2). Prefer the explicit mapping.
	var mapped map[EpisodeKey]bool
	if bit == WatchSimkl && item.MediaType == "serie" {
		mapped = make(map[EpisodeKey]bool)
		for _, season := range entry.Seasons {
			for _, ep := range season.Episodes {
				if ep.TMDB != nil && ep.TMDB.Season != nil && ep.TMDB.Episode > 0 {
					mapped[EpisodeKey{int(*ep.TMDB.Season), int(ep.TMDB.Episode)}] = true
				}
			}
		}
	}
	for _, season := range entry.Seasons {
		for _, ep := range season.Episodes {
			// A season the service did not number is unknown, not the specials.
			number := -1
			if season.Number != nil {
				number = int(*season.Number)
			}
			coord := EpisodeKey{number, int(ep.Number)}
			remote := func() string { return fmt.Sprintf("%s:s%de%d", key, coord.Season, coord.Episode) }
			fallback := bit == WatchSimkl && item.MediaType == "serie" && ep.TMDB == nil && !mapped[coord]
			if bit == WatchSimkl && !fallback {
				if ep.TMDB == nil || ep.TMDB.Season == nil || *ep.TMDB.Season < 0 || ep.TMDB.Episode <= 0 {
					b.missing = append(b.missing, unmatched{remote(), item.Title, "missing TMDB episode mapping"})
					continue
				}
				coord = EpisodeKey{int(*ep.TMDB.Season), int(ep.TMDB.Episode)}
			}
			if coord.Season < 0 || coord.Episode <= 0 {
				b.missing = append(b.missing, unmatched{remote(), item.Title, "invalid episode number"})
				continue
			}
			if fallback {
				b.simklFallbacks++
			}
			date := ep.Watched
			if date == "" {
				date = ep.Last
			}
			b.add(&item, coord, date, bit)
		}
	}
}

func moved(old, cur activity, bucket string, fields ...string) bool {
	if old == nil {
		return true
	}
	for _, f := range fields {
		if stamp := cur.stamp(bucket, f); stamp != "" && stamp != old.stamp(bucket, f) {
			return true
		}
	}
	return false
}

func (s *Service) pullTrakt(ctx context.Context, cfg IntegrationConfig, old, cur activity, b *pullBatch, sum *SyncSummary) error {
	if moved(old, cur, "episodes", "watched_at") || moved(old, cur, "movies", "watched_at") {
		for _, kind := range []string{"shows", "movies"} {
			if err := s.traktPages(ctx, cfg, "/sync/watched/"+kind, false, b); err != nil {
				return err
			}
		}
	}
	watchlistChanged := moved(old, cur, "watchlist", "updated_at")
	for _, bucket := range []string{"movies", "shows", "episodes", "seasons"} {
		watchlistChanged = watchlistChanged || moved(old, cur, bucket, "watchlisted_at")
	}
	if watchlistChanged {
		b.present["watchlist"] = map[string]bool{}
		if err := s.traktPages(ctx, cfg, "/sync/watchlist", true, b); err != nil {
			return err
		}
	}
	if cur["lists"] != nil && moved(old, cur, "lists", "updated_at", "liked_at") {
		lists, err := s.Trakt.GetCustomLists(ctx, cfg)
		if err != nil {
			return err
		}
		for _, ext := range lists {
			list, err := s.Store.UpsertExternalList(ctx, cfg.UserID, SourceTrakt, KindCollection, ext.ExternalID, ext.Slug, ext.Name)
			if err != nil {
				return err
			}
			if err = s.Store.ReplaceListItems(ctx, list.ID, ext.Items); err != nil {
				return err
			}
			sum.Collections++
			sum.CollectionItems += len(ext.Items)
		}
	}
	return nil
}

const traktPageLimit = 100
const maxTraktPages = 1000

// Counts include every returned title. Malformed or unmapped entries make
// the set unsafe for deletions even when the reported total matches.
func (s *Service) traktPages(ctx context.Context, cfg IntegrationConfig, path string, watchlist bool, b *pullBatch) error {
	total, expected, previous := 0, -1, 0
	valid := true
	for page := 1; page <= maxTraktPages; page++ {
		q := url.Values{"page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(traktPageLimit)}}
		if path == "/sync/watched/shows" {
			q.Set("extended", "progress")
		}
		count := 0
		pageChanges := map[remoteKey]*ListItem{}
		h, err := s.readPull(ctx, cfg, path+"?"+q.Encode(), func(d *json.Decoder) error {
			return readEntries(d, func(e pullEntry) {
				count++
				m, kind := e.media("")
				if m == nil {
					valid = false
					b.invalid("trakt", []byte(fmt.Sprintf("%s:%d:%d", path, page, count)))
					return
				}
				item := m.item(kind)
				key := fmt.Sprintf("trakt:%s:%d", kind, m.IDs.Trakt)
				if item.MediaID == "" {
					valid = false
					if m.IDs.Trakt <= 0 {
						key = unidentifiedKey("trakt", []byte(kind+":"+m.Title))
					}
					b.missing = append(b.missing, unmatched{key, m.Title, "missing TMDB id"})
					return
				}
				if watchlist {
					pageChanges[remoteKey{"watchlist", item.MediaID}] = &item
				} else if kind == "movie" {
					b.add(&item, EpisodeKey{}, e.Last, WatchTrakt)
				} else {
					b.episodes(e, item, key, WatchTrakt)
				}
			})
		})
		if err != nil {
			if watchlist {
				b.skipRemovals("watchlist", "page fetch failed")
			}
			return err
		}
		total += count
		for key, item := range pageChanges {
			b.present["watchlist"][key.Key] = true
			b.changes[key] = item
		}
		pages, err := paginationCount(h, "X-Pagination-Page-Count")
		if err != nil {
			if watchlist {
				b.skipRemovals("watchlist", "invalid page count")
			}
			return err
		}
		if watchlist {
			items, err := paginationCount(h, "X-Pagination-Item-Count")
			if err != nil || items >= 0 && expected >= 0 && expected != items {
				valid = false
			}
			if items >= 0 {
				expected = items
			}
		}
		// Even a short page may be followed by more results when the
		// provider clamps the limit. Without page metadata, wait for [].
		if count == 0 || pages >= 0 && page >= pages {
			if watchlist {
				proven := expected == total || expected < 0 && count == 0 && previous == traktPageLimit
				if !valid || !proven || len(b.present["watchlist"]) != total {
					b.skipRemovals("watchlist", "incomplete pagination")
				}
			}
			return nil
		}
		previous = count
	}
	if watchlist {
		b.skipRemovals("watchlist", "page cap reached")
	}
	return errors.New("Trakt pagination exceeds 1000 pages")
}

func paginationCount(h http.Header, name string) (int, error) {
	value := h.Get(name)
	if value == "" {
		return -1, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		return -1, fmt.Errorf("invalid Trakt %s", name)
	}
	return n, nil
}

func (b *pullBatch) skipRemovals(bucket, reason string) {
	if _, ok := b.present[bucket]; !ok {
		return
	}
	delete(b.present, bucket)
	for k, item := range b.changes {
		if k.Bucket == bucket && item == nil {
			delete(b.changes, k)
		}
	}
	b.warnings = append(b.warnings, bucket+": removals skipped ("+reason+")")
}

func (s *Service) pullSimkl(ctx context.Context, cfg IntegrationConfig, old, cur activity, b *pullBatch) error {
	for _, bucket := range []string{"shows", "anime", "movies"} {
		name := bucket
		if name == "shows" {
			name = "tv_shows"
		}
		removed := old != nil && moved(old, cur, name, "removed_from_list")
		statusChanged := moved(old, cur, name, "watching", "hold", "dropped", "plantowatch", "completed")
		// Some activity snapshots only provide the aggregate bucket timestamp.
		aggregateOnly := !removed && moved(old, cur, name, "all") && !moved(old, cur, name, "rated_at", "playback")
		if statusChanged || aggregateOnly {
			extended := "full"
			if bucket == "anime" || bucket == "shows" {
				extended += ",full_seasons_tmdb"
			}
			q := url.Values{"extended": {extended}, "episode_watched_at": {"yes"}, "include_all_episodes": {"yes"}}
			if since := old.stamp("", "all"); since != "" {
				q.Set("date_from", since)
			}
			if err := s.simklBucket(ctx, cfg, bucket, "", q, b); err != nil {
				return err
			}
		}
		if removed {
			b.present[bucket] = map[string]bool{}
			if err := s.simklBucket(ctx, cfg, bucket, "", url.Values{"extended": {"simkl_ids_only"}}, b); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) simklBucket(ctx context.Context, cfg IntegrationConfig, bucket, status string, q url.Values, b *pullBatch) error {
	path := "/sync/all-items/" + bucket
	if status != "" {
		path += "/" + status
	}
	idsOnly := q.Get("extended") == "simkl_ids_only"
	_, err := s.readPull(ctx, cfg, path+"?"+q.Encode(), func(d *json.Decoder) error {
		if err := expectToken(d, '{'); err != nil {
			return err
		}
		// SIMKL's documented empty result is {}, even after the last removal.
		if d.More() {
			token, err := d.Token()
			if err != nil {
				return err
			}
			if token != bucket {
				return fmt.Errorf("unexpected SIMKL %s response", bucket)
			}
			index := 0
			if err = readEntries(d, func(e pullEntry) {
				index++
				b.simklEntry(e, bucket, status, idsOnly, index)
			}); err != nil {
				return err
			}
		}
		return expectToken(d, '}')
	})
	if errors.Is(err, errMaxItems) && status == "" {
		statuses := []string{"plantowatch", "completed", "dropped"}
		if bucket != "movies" {
			statuses = append(statuses, "watching", "hold")
		}
		for _, st := range statuses {
			if err = s.simklBucket(ctx, cfg, bucket, st, q, b); err != nil {
				return err
			}
		}
		return nil
	}
	if err != nil && idsOnly {
		b.skipRemovals(bucket, "ID fetch failed")
	}
	return err
}

func (b *pullBatch) simklEntry(e pullEntry, bucket, status string, idsOnly bool, index int) {
	m, kind := e.media(bucket)
	if m == nil {
		if idsOnly {
			b.skipRemovals(bucket, "invalid SIMKL id")
		}
		b.invalid("simkl", []byte(fmt.Sprintf("%s:%s:%d", bucket, status, index)))
		return
	}
	key := fmt.Sprintf("simkl:%d", m.IDs.Simkl)
	if idsOnly {
		// An incomplete ID set cannot prove any deletion in this bucket.
		if m.IDs.Simkl <= 0 {
			b.invalid("simkl", []byte(fmt.Sprintf("%s:%s:%d", bucket, status, index)))
			b.skipRemovals(bucket, "invalid SIMKL id")
		} else if present := b.present[bucket]; present != nil {
			present[key] = true
		}
		return
	}
	item := m.item(kind)
	if m.IDs.Simkl <= 0 {
		key = "simkl:" + item.MediaID
		if item.MediaID == "" {
			key = unidentifiedKey("simkl", []byte(kind+":"+m.Title))
		}
	}
	if item.MediaID == "" {
		b.missing = append(b.missing, unmatched{key, m.Title, "missing TMDB id"})
		return
	}
	if e.Status == "" {
		e.Status = status
	}
	k := remoteKey{bucket, key}
	if b.simklHistory == nil {
		b.simklHistory = make(map[string]bool)
	}
	switch e.Status {
	case "plantowatch":
		b.simklHistory[item.MediaID] = false
		b.changes[k] = &item
	case "watching", "hold", "dropped", "completed":
		b.simklHistory[item.MediaID] = true
		b.changes[k] = nil
		if kind == "movie" {
			if e.Status == "completed" {
				date := e.Last
				if date == "" {
					date = e.Watched
				}
				b.add(&item, EpisodeKey{}, date, WatchSimkl)
			}
		} else {
			b.episodes(e, item, key, WatchSimkl)
		}
	}
}

// A malformed item may have no usable ID. Hash it for stable deduplication
// without storing the provider payload.
func unidentifiedKey(provider string, raw []byte) string {
	return fmt.Sprintf("%s:invalid:%x", provider, sha256.Sum256(raw))
}

func (b *pullBatch) invalid(provider string, raw []byte) {
	key := unidentifiedKey(provider, raw)
	b.missing = append(b.missing, unmatched{key, "", "invalid media record"})
}
