// Command syncprobe captures public catalogue fragments for offline pull tests.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type sample struct {
	slug, title, kind string
	tmdb, season      int
	episodes          []int
}

var samples = []sample{
	{"the-expanse", "The Expanse", "tv", 63639, 5, []int{5, 6}},
	{"one-piece", "One Piece", "anime", 37854, 21, []int{1000, 1001}},
	{"attack-on-titan", "Attack on Titan", "anime", 1429, 4, []int{16, 17}},
	{"frieren", "Frieren", "anime", 209867, 1, []int{1}},
	{"game-of-thrones", "Game of Thrones", "tv", 1399, 0, []int{1}},
	{"the-matrix", "The Matrix", "movie", 603, 0, nil},
}

// Keep only numeric fields. In particular no URLs, titles, images or headers
// from a response can be copied into a fixture.
type ids struct {
	TMDB  json.Number `json:"tmdb"`
	Simkl int         `json:"simkl,omitempty"`
	Trakt int         `json:"trakt,omitempty"`
	MAL   json.Number `json:"mal,omitempty"`
}
type media struct {
	Title string
	IDs   ids
}
type pair struct {
	Season  *int `json:"season,omitempty"`
	Episode int  `json:"episode"`
}
type episode struct {
	Absolute int   `json:"number_abs,omitempty"`
	Season   *int  `json:"season,omitempty"`
	Number   int   `json:"number,omitempty"`
	Episode  int   `json:"episode,omitempty"`
	TMDB     *pair `json:"tmdb,omitempty"`
	TVDB     *pair `json:"tvdb,omitempty"`
}
type record struct {
	IDs      ids       `json:"ids"`
	Episodes []episode `json:"episodes,omitempty"`
}

type probe struct {
	client       *http.Client
	simkl, trakt string
	delay        time.Duration
}

func (p probe) get(provider, path string, q url.Values, dst any) error {
	time.Sleep(p.delay)
	host := "https://api.trakt.tv"
	if provider == "simkl" {
		host = "https://api.simkl.com"
		q.Set("client_id", p.simkl)
		q.Set("app-name", "GeekMovieVault")
		q.Set("app-version", "1.0")
	}
	req, err := http.NewRequest(http.MethodGet, host+path+"?"+q.Encode(), nil)
	if err != nil {
		return errors.New("invalid request")
	}
	req.Header.Set("User-Agent", "GeekMovieVault-SyncProbe/1.0")
	req.Header.Set("Accept", "application/json")
	if provider == "trakt" {
		req.Header.Set("trakt-api-key", p.trakt)
		req.Header.Set("trakt-api-version", "2")
	}
	resp, err := p.client.Do(req)
	// Transport errors can include the complete URL. Never wrap them.
	if err != nil {
		return errors.New("catalogue request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("catalogue HTTP %d", resp.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(dst) != nil {
		return errors.New("invalid catalogue response")
	}
	return nil
}

func (s sample) lookupType() string {
	if s.kind == "movie" {
		return "movie"
	}
	return "show"
}

func (s sample) matches(title string) bool {
	for _, name := range []string{s.title, map[string]string{"attack-on-titan": "Shingeki no Kyojin", "frieren": "Sousou no Frieren"}[s.slug]} {
		if name != "" && strings.HasPrefix(strings.ToLower(title), strings.ToLower(name)) {
			return true
		}
	}
	return false
}

func (p probe) traktRecords(s sample) ([]record, error) {
	var hits []struct{ Show, Movie media }
	if err := p.get("trakt", "/search/tmdb/"+strconv.Itoa(s.tmdb), url.Values{"type": {s.lookupType()}}, &hits); err != nil {
		return nil, err
	}
	for _, hit := range hits {
		m := hit.Show
		if s.kind == "movie" {
			m = hit.Movie
		}
		if m.IDs.TMDB.String() != strconv.Itoa(s.tmdb) || m.IDs.Trakt <= 0 || !s.matches(m.Title) {
			continue
		}
		r := record{IDs: m.IDs}
		if s.kind != "movie" {
			var eps []episode
			path := fmt.Sprintf("/shows/%d/seasons/%d", m.IDs.Trakt, s.season)
			if err := p.get("trakt", path, url.Values{"extended": {"full"}}, &eps); err != nil {
				return nil, err
			}
			for _, n := range s.episodes {
				for _, ep := range eps {
					if ep.Season != nil && *ep.Season == s.season && ep.Number == n {
						r.Episodes = append(r.Episodes, ep)
						break
					}
				}
			}
			if len(r.Episodes) != len(s.episodes) {
				return nil, errors.New("missing Trakt episode anchor")
			}
		}
		return []record{r}, nil
	}
	return nil, errors.New("Trakt title or TMDB id mismatch")
}

type hit struct {
	Type string
	IDs  ids
}

func (p probe) simklRecords(s sample) ([]record, error) {
	var hits []hit
	q := url.Values{"tmdb": {strconv.Itoa(s.tmdb)}, "type": {s.lookupType()}}
	if err := p.get("simkl", "/search/id", q, &hits); err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return nil, errors.New("no SIMKL TMDB lookup result")
	}
	// A TMDB show may resolve to only the first cour. Resolve both final
	// season parts independently and require each detail to link back to TMDB.
	if s.slug == "attack-on-titan" {
		valid := false
		for _, h := range hits {
			if h.Type == "anime" && h.IDs.Simkl > 0 {
				valid = true
			}
		}
		if !valid {
			return nil, errors.New("expected anime for TMDB lookup")
		}
		hits = nil
		for _, mal := range []string{"40028", "48583"} {
			var part []hit
			if err := p.get("simkl", "/search/id", url.Values{"mal": {mal}}, &part); err != nil {
				return nil, err
			}
			hits = append(hits, part...)
		}
	}
	var records []record
	for _, h := range hits {
		if h.IDs.Simkl <= 0 || h.Type != s.kind && !(s.kind == "tv" && h.Type == "show") {
			continue
		}
		kind := s.kind
		if kind == "movie" {
			kind = "movies"
		}
		id := strconv.Itoa(h.IDs.Simkl)
		var m media
		if err := p.get("simkl", "/"+kind+"/"+id, url.Values{}, &m); err != nil {
			return nil, err
		}
		if !s.matches(m.Title) || m.IDs.Simkl != h.IDs.Simkl || m.IDs.TMDB.String() != strconv.Itoa(s.tmdb) {
			continue
		}
		r := record{IDs: m.IDs}
		if s.kind != "movie" {
			var eps []episode
			if err := p.get("simkl", "/"+kind+"/episodes/"+id, url.Values{}, &eps); err != nil {
				return nil, err
			}
			targets := s.episodes
			if s.slug == "attack-on-titan" {
				switch m.IDs.MAL.String() {
				case "40028":
					targets = []int{16}
				case "48583":
					targets = []int{1}
				default:
					continue
				}
			}
			for _, n := range targets {
				for _, ep := range eps {
					regular := ep.Season == nil || *ep.Season > 0
					if ep.Episode == n && (s.kind == "anime" && regular || s.kind == "tv" && ep.Season != nil && *ep.Season == s.season) {
						r.Episodes = append(r.Episodes, ep)
						break
					}
				}
			}
			if len(r.Episodes) != len(targets) {
				continue
			}
		}
		records = append(records, r)
		if s.slug != "attack-on-titan" {
			break
		}
	}
	if len(records) == 0 || s.slug == "attack-on-titan" && len(records) != 2 {
		return nil, errors.New("missing SIMKL detail, TMDB link or episode anchor")
	}
	return records, nil
}

func (p probe) capture(out, provider string, s sample) error {
	fetch := p.traktRecords
	if provider == "simkl" {
		fetch = p.simklRecords
	}
	records, err := fetch(s)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(struct {
		Records []record `json:"records"`
	}{records}, "", "  ")
	if err != nil || bytes.Contains(data, []byte(p.simkl)) || bytes.Contains(data, []byte(p.trakt)) {
		return errors.New("unsafe fixture")
	}
	dir := filepath.Join(out, provider)
	if os.MkdirAll(dir, 0755) != nil || os.WriteFile(filepath.Join(dir, s.slug+".json"), append(data, '\n'), 0600) != nil {
		return errors.New("cannot write fixture")
	}
	return nil
}

func main() {
	out := flag.String("out", "internal/integrations/testdata/mapping/live", "output directory")
	only := flag.String("only", "", "single sample slug")
	flag.Parse()
	p := probe{client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, simkl: os.Getenv("SIMKL_CLIENT_ID"), trakt: os.Getenv("TRAKT_CLIENT_ID"), delay: 500 * time.Millisecond}
	if p.simkl == "" || p.trakt == "" {
		fmt.Fprintln(os.Stderr, "Set SIMKL_CLIENT_ID and TRAKT_CLIENT_ID")
		os.Exit(2)
	}
	found, failed := false, false
	for _, s := range samples {
		if *only != "" && s.slug != *only {
			continue
		}
		found = true
		for _, provider := range []string{"simkl", "trakt"} {
			if err := p.capture(*out, provider, s); err != nil {
				fmt.Fprintln(os.Stderr, provider, s.slug, err)
				failed = true
			}
		}
	}
	if !found {
		fmt.Fprintln(os.Stderr, "unknown sample")
		os.Exit(2)
	}
	if failed {
		os.Exit(1)
	}
}
