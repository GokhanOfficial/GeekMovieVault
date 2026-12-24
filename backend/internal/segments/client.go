// Package segments aggregates playback skip markers from external providers.
package segments

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/ttlcache"
)

const (
	requestBudget = 4 * time.Second
	resultTTL     = 6 * time.Hour
	emptyTTL      = 15 * time.Minute
	cacheLimit    = 1024
)

type Query struct {
	ID      catalog.ID
	Season  int
	Episode int
}

type Segment struct {
	Type   string   `json:"type"`
	Start  float64  `json:"start"`
	End    *float64 `json:"end"`
	Source string   `json:"source"`
}

type Result struct {
	Segments []Segment `json:"segments"`
	Sources  []string  `json:"sources"`
}

type Client struct {
	http          *http.Client
	apiKey        string
	resolveIMDb   func(context.Context, catalog.ID) string
	timeout       time.Duration
	introDBURL    string
	theIntroDBURL string
	armURL        string
	aniSkipURL    string

	results ttlcache.Cache[Query, Result]
	malIDs  ttlcache.Cache[int, int]
	flights singleflight.Group
}

func NewClient(apiKey string, resolveIMDb func(context.Context, catalog.ID) string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{
			// Requests are only intended for the fixed provider endpoints.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return &Client{
		http:          httpClient,
		apiKey:        strings.TrimSpace(apiKey),
		resolveIMDb:   resolveIMDb,
		timeout:       requestBudget,
		introDBURL:    "https://api.introdb.app/segments",
		theIntroDBURL: "https://api.theintrodb.org/v4/media",
		armURL:        "https://arm.haglund.dev/api/v2",
		aniSkipURL:    "https://api.aniskip.com/v2/skip-times",
	}
}

func emptyResult() Result {
	return Result{Segments: []Segment{}, Sources: []string{}}
}

// Fetch shares one budgeted lookup per title/episode. A caller that leaves
// early does not cancel the underlying work for other viewers.
func (c *Client) Fetch(ctx context.Context, q Query) Result {
	if q.ID.Type == catalog.TypeMovie {
		q.Season, q.Episode = 0, 0
	}
	if result, ok := c.results.Get(q); ok {
		return cloneResult(result)
	}
	if ctx.Err() != nil {
		return emptyResult()
	}

	key := q.ID.String() + "/" + strconv.Itoa(q.Season) + "/" + strconv.Itoa(q.Episode)
	wait := c.flights.DoChan(key, func() (any, error) {
		if result, ok := c.results.Get(q); ok {
			return result, nil
		}
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
		defer cancel()
		result := c.fetch(fetchCtx, q)
		ttl := resultTTL
		if len(result.Segments) == 0 {
			ttl = emptyTTL
		}
		c.results.Put(q, result, time.Now().Add(ttl), cacheLimit)
		return result, nil
	})

	select {
	case <-ctx.Done():
		return emptyResult()
	case result := <-wait:
		return cloneResult(result.Val.(Result))
	}
}

func cloneResult(result Result) Result {
	result.Sources = slices.Clone(result.Sources)
	result.Segments = slices.Clone(result.Segments)
	for i, segment := range result.Segments {
		if segment.End != nil {
			end := *segment.End
			result.Segments[i].End = &end
		}
	}
	return result
}

// IMDb resolution is shared by IntroDB and ARM's fallback. TheIntroDB and
// ARM's TMDB lookup can run while that resolution is in flight.
func (c *Client) fetch(ctx context.Context, q Query) Result {
	imdb := sync.OnceValue(func() string {
		if c.resolveIMDb == nil {
			return ""
		}
		return c.resolveIMDb(ctx, q.ID)
	})
	results := make(chan []Segment, 3)
	go func() { results <- c.fetchIntroDB(ctx, q, imdb()) }()
	go func() { results <- c.fetchTheIntroDB(ctx, q) }()
	pending := 2
	if q.ID.Type == catalog.TypeAnime {
		pending++
		go func() { results <- c.fetchAniSkip(ctx, q, imdb) }()
	}

	var segments []Segment
	for range pending {
		select {
		case result := <-results:
			segments = append(segments, result...)
		case <-ctx.Done():
			// Keep every completed provider payload already queued.
			for len(results) > 0 {
				segments = append(segments, (<-results)...)
			}
			return merge(segments)
		}
	}
	return merge(segments)
}
