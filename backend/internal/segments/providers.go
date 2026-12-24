package segments

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"geekmovievault/internal/catalog"
)

const maxResponseBytes = 128 << 10

func (c *Client) getJSON(ctx context.Context, endpoint string, query url.Values, apiKey string, out any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	return err == nil && len(body) <= maxResponseBytes && json.Unmarshal(body, out) == nil
}

func setEpisode(params url.Values, q Query) {
	if q.ID.Type != catalog.TypeMovie {
		params.Set("season", strconv.Itoa(q.Season))
		params.Set("episode", strconv.Itoa(q.Episode))
	}
}

type introDBTime struct {
	StartSec *float64 `json:"start_sec"`
	EndSec   *float64 `json:"end_sec"`
	StartMS  *int64   `json:"start_ms"`
	EndMS    *int64   `json:"end_ms"`
}

func seconds(ms *int64) *float64 {
	if ms == nil {
		return nil
	}
	sec := float64(*ms) / 1000
	return &sec
}

func (c *Client) fetchIntroDB(ctx context.Context, q Query, imdb string) []Segment {
	if imdb == "" {
		return nil
	}
	params := url.Values{"imdb_id": {imdb}}
	setEpisode(params, q)
	if q.ID.Type == catalog.TypeMovie {
		params.Set("is_movie", "true")
	}

	var payload struct {
		Intro       *introDBTime `json:"intro"`
		Recap       *introDBTime `json:"recap"`
		Outro       *introDBTime `json:"outro"`
		PostCredits *introDBTime `json:"post_credits"`
	}
	if !c.getJSON(ctx, c.introDBURL, params, "", &payload) {
		return nil
	}

	var out []Segment
	for _, item := range []struct {
		kind  string
		times *introDBTime
	}{{"intro", payload.Intro}, {"recap", payload.Recap}, {"outro", payload.Outro}, {"post_credits", payload.PostCredits}} {
		if item.times == nil {
			continue
		}
		start, end := item.times.StartSec, item.times.EndSec
		if start == nil {
			start = seconds(item.times.StartMS)
		}
		if end == nil {
			end = seconds(item.times.EndMS)
		}
		if start != nil && end != nil {
			out = append(out, Segment{Type: item.kind, Start: *start, End: end, Source: "introdb"})
		}
	}
	return out
}

type theIntroDBTime struct {
	Start *int64 `json:"start_ms"`
	End   *int64 `json:"end_ms"`
}

func (c *Client) fetchTheIntroDB(ctx context.Context, q Query) []Segment {
	params := url.Values{"tmdb_id": {strconv.Itoa(q.ID.TMDBID)}}
	setEpisode(params, q)
	var payload struct {
		Intro   []*theIntroDBTime `json:"intro"`
		Recap   []*theIntroDBTime `json:"recap"`
		Credits []*theIntroDBTime `json:"credits"`
		Preview []*theIntroDBTime `json:"preview"`
	}
	if !c.getJSON(ctx, c.theIntroDBURL, params, c.apiKey, &payload) {
		return nil
	}

	var out []Segment
	for _, group := range []struct {
		kind  string
		times []*theIntroDBTime
	}{{"intro", payload.Intro}, {"recap", payload.Recap}, {"outro", payload.Credits}, {"preview", payload.Preview}} {
		for _, interval := range group.times {
			if interval == nil {
				continue
			}
			segment := Segment{Type: group.kind, End: seconds(interval.End), Source: "theintrodb"}
			if interval.Start != nil {
				segment.Start = float64(*interval.Start) / 1000
			}
			out = append(out, segment)
		}
	}
	return out
}

func (c *Client) fetchAniSkip(ctx context.Context, q Query, imdb func() string) []Segment {
	malID := c.resolveMAL(ctx, q.ID.TMDBID, imdb)
	if malID == 0 {
		return nil
	}
	endpoint := c.aniSkipURL + "/" + strconv.Itoa(malID) + "/" + strconv.Itoa(q.Episode)
	params := url.Values{
		"types":         {"op", "ed", "mixed-op", "mixed-ed", "recap"},
		"episodeLength": {"0"},
	}
	var payload struct {
		Found   bool `json:"found"`
		Results []struct {
			SkipType string `json:"skipType"`
			Interval struct {
				Start *float64 `json:"startTime"`
				End   *float64 `json:"endTime"`
			} `json:"interval"`
		} `json:"results"`
	}
	if !c.getJSON(ctx, endpoint, params, "", &payload) || !payload.Found {
		return nil
	}

	var out []Segment
	for _, item := range payload.Results {
		kind := item.SkipType
		switch kind {
		case "op", "mixed-op":
			kind = "intro"
		case "ed", "mixed-ed":
			kind = "outro"
		case "recap":
		default:
			continue
		}
		if item.Interval.Start != nil && item.Interval.End != nil {
			out = append(out, Segment{Type: kind, Start: *item.Interval.Start, End: item.Interval.End, Source: "aniskip"})
		}
	}
	return out
}

func (c *Client) resolveMAL(ctx context.Context, tmdbID int, imdb func() string) int {
	if malID, ok := c.malIDs.Get(tmdbID); ok {
		return malID
	}

	malID := c.armLookup(ctx, "themoviedb", strconv.Itoa(tmdbID))
	if malID == 0 && ctx.Err() == nil {
		if id := imdb(); id != "" {
			malID = c.armLookup(ctx, "imdb", id)
		}
	}
	if malID > 0 {
		c.malIDs.Put(tmdbID, malID, time.Now().Add(resultTTL), cacheLimit)
	}
	return malID
}

func (c *Client) armLookup(ctx context.Context, kind, id string) int {
	var payload []struct {
		MALID int `json:"myanimelist"`
	}
	params := url.Values{"id": {id}, "include": {"myanimelist"}}
	if c.getJSON(ctx, c.armURL+"/"+kind, params, "", &payload) {
		for _, item := range payload {
			if item.MALID > 0 {
				return item.MALID
			}
		}
	}
	return 0
}
