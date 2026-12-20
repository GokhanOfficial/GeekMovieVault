package segments

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"geekmovievault/internal/catalog"
)

func testClient(t *testing.T, key string, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := NewClient(key, func(context.Context, catalog.ID) string { return "tt0123456" }, nil)
	client.http = server.Client()
	client.introDBURL = server.URL + "/segments"
	client.theIntroDBURL = server.URL + "/v4/media"
	client.armURL = server.URL + "/api/v2"
	client.aniSkipURL = server.URL + "/v2/skip-times"
	return client
}

func TestAnimeSourcesMergeAndCacheARMFallback(t *testing.T) {
	var armCalls atomic.Int32
	client := testClient(t, "test-key", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/segments":
			if q.Get("imdb_id") != "tt0123456" || q.Get("season") != "0" || q.Get("episode") == "" || q.Has("is_movie") || r.Header.Get("Authorization") != "" {
				t.Errorf("IntroDB query = %v", q)
			}
			fmt.Fprint(w, `{"intro":{"start_sec":10.25,"end_sec":40,"start_ms":10250,"end_ms":40000},"post_credits":{"start_sec":131,"end_sec":140},"recap":{"start_sec":-1,"end_sec":2}}`)
		case "/v4/media":
			if q.Get("tmdb_id") != "500" || q.Get("season") != "0" || q.Get("episode") == "" || r.Header.Get("Authorization") != "Bearer test-key" {
				t.Errorf("TheIntroDB request = %v, authorization = %q", q, r.Header.Get("Authorization"))
			}
			fmt.Fprint(w, `{"intro":[{"start_ms":50000,"end_ms":62000},{"start_ms":65000,"end_ms":65000},{"start_ms":70000,"end_ms":80000}],"recap":[{"start_ms":null,"end_ms":8000}],"credits":[{"start_ms":120500,"end_ms":null}],"preview":[{"start_ms":95000,"end_ms":100000}]}`)
		case "/api/v2/themoviedb":
			armCalls.Add(1)
			if q.Get("id") != "500" || q.Get("include") != "myanimelist" || r.Header.Get("Authorization") != "" {
				t.Errorf("ARM TMDB query = %v", q)
			}
			fmt.Fprint(w, "null")
		case "/api/v2/imdb":
			armCalls.Add(1)
			if q.Get("id") != "tt0123456" || q.Get("include") != "myanimelist" {
				t.Errorf("ARM IMDb query = %v", q)
			}
			fmt.Fprint(w, `[{"myanimelist":null},{"myanimelist":5114}]`)
		case "/v2/skip-times/5114/1", "/v2/skip-times/5114/2":
			if !reflect.DeepEqual(q["types"], []string{"op", "ed", "mixed-op", "mixed-ed", "recap"}) || q.Get("episodeLength") != "0" || r.Header.Get("Authorization") != "" {
				t.Errorf("AniSkip query = %v", q)
			}
			fmt.Fprint(w, `{"found":true,"results":[{"interval":{"startTime":12,"endTime":45},"skipType":"mixed-op"},{"interval":{"startTime":101,"endTime":115},"skipType":"ed"},{"interval":{"startTime":0,"endTime":4},"skipType":"unknown"}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})

	query := Query{ID: catalog.ID{Type: catalog.TypeAnime, TMDBID: 500}, Episode: 1}
	ends := []float64{8, 45, 80, 100, 115, 140}
	want := Result{
		Segments: []Segment{
			{Type: "recap", Start: 0, End: &ends[0], Source: "theintrodb"},
			{Type: "intro", Start: 12, End: &ends[1], Source: "aniskip"},
			{Type: "intro", Start: 70, End: &ends[2], Source: "theintrodb"},
			{Type: "preview", Start: 95, End: &ends[3], Source: "theintrodb"},
			{Type: "outro", Start: 101, End: &ends[4], Source: "aniskip"},
			{Type: "outro", Start: 120.5, Source: "theintrodb"},
			{Type: "post_credits", Start: 131, End: &ends[5], Source: "introdb"},
		},
		Sources: []string{"aniskip", "introdb", "theintrodb"},
	}
	for _, episode := range []int{1, 2} {
		query.Episode = episode
		if got := client.Fetch(context.Background(), query); !reflect.DeepEqual(got, want) {
			t.Fatalf("episode %d: got %+v, want %+v", episode, got, want)
		}
	}
	if got := armCalls.Load(); got != 2 {
		t.Errorf("ARM calls = %d, want 2 (one TMDB and one IMDb)", got)
	}
}

func TestMoviePriorityAndNormalizedCacheKey(t *testing.T) {
	var calls atomic.Int32
	client := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		if q.Has("season") || q.Has("episode") || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected movie parameters or authorization: %v", q)
		}
		switch r.URL.Path {
		case "/segments":
			if q.Get("is_movie") != "true" || q.Get("imdb_id") != "tt0123456" {
				t.Errorf("IntroDB movie query = %v", q)
			}
			fmt.Fprint(w, `{"intro":{"start_sec":11.125,"end_sec":41.5,"start_ms":11125,"end_ms":41500}}`)
		case "/v4/media":
			if q.Get("tmdb_id") != "10" {
				t.Errorf("TheIntroDB movie query = %v", q)
			}
			fmt.Fprint(w, `{"intro":[{"start_ms":15000,"end_ms":45000}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	query := Query{ID: catalog.ID{Type: catalog.TypeMovie, TMDBID: 10}, Season: 3, Episode: 8}
	end := 41.5
	want := Result{Segments: []Segment{{Type: "intro", Start: 11.125, End: &end, Source: "introdb"}}, Sources: []string{"introdb", "theintrodb"}}
	for _, episode := range []int{8, 0} {
		query.Episode = episode
		if got := client.Fetch(context.Background(), query); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	if calls.Load() != 2 {
		t.Errorf("got %d upstream calls, want 2", calls.Load())
	}
}

func TestParallelSourcesKeepResultsWhenAnotherTimesOut(t *testing.T) {
	introStarted := make(chan struct{})
	var finish atomic.Bool
	client := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/segments":
			close(introStarted)
			<-r.Context().Done()
		case "/v4/media":
			select {
			case <-introStarted:
				finish.Store(true)
				fmt.Fprint(w, `{"intro":[{"start_ms":1000,"end_ms":4000}]}`)
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	})
	client.timeout = 250 * time.Millisecond
	got := client.Fetch(context.Background(), Query{ID: catalog.ID{Type: catalog.TypeSerie, TMDBID: 100}, Season: 1, Episode: 2})
	if !finish.Load() || len(got.Segments) != 1 || got.Segments[0].Source != "theintrodb" {
		t.Fatalf("partial result = %+v", got)
	}
}

func TestConcurrentFailuresShareOneFetchAndCacheEmptyResult(t *testing.T) {
	var requests atomic.Int32
	client := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		time.Sleep(20 * time.Millisecond)
		switch r.URL.Path {
		case "/segments":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/v4/media":
			w.WriteHeader(http.StatusNotFound)
		}
	})
	query := Query{ID: catalog.ID{Type: catalog.TypeSerie, TMDBID: 111}, Season: 1, Episode: 1}
	var waiters sync.WaitGroup
	for range 16 {
		waiters.Go(func() {
			got := client.Fetch(context.Background(), query)
			if !reflect.DeepEqual(got, Result{Segments: []Segment{}, Sources: []string{}}) {
				t.Errorf("unexpected result %+v", got)
			}
		})
	}
	waiters.Wait()
	client.Fetch(context.Background(), query)
	if got := requests.Load(); got != 2 {
		t.Errorf("got %d upstream calls, want 2", got)
	}
}

func TestCanceledCallerDoesNotCancelSharedFetch(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	client := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/segments" {
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			fmt.Fprint(w, `{"preview":[{"start_ms":10000,"end_ms":12000}]}`)
		case <-r.Context().Done():
		}
	})

	query := Query{ID: catalog.ID{Type: catalog.TypeMovie, TMDBID: 900}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan Result, 1)
	go func() { first <- client.Fetch(ctx, query) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("provider request did not start")
	}
	cancel()
	if got := <-first; !reflect.DeepEqual(got, Result{Segments: []Segment{}, Sources: []string{}}) {
		t.Errorf("canceled caller got %+v", got)
	}
	close(release)
	got := client.Fetch(context.Background(), query)
	if len(got.Segments) != 1 || got.Segments[0].Type != "preview" || calls.Load() != 1 {
		t.Fatalf("second caller got %+v from %d TheIntroDB calls", got, calls.Load())
	}
	*got.Segments[0].End = 99
	got.Sources[0] = "changed"
	cached := client.Fetch(context.Background(), query)
	if *cached.Segments[0].End != 12 || cached.Sources[0] != "theintrodb" {
		t.Fatalf("caller changed result cache: %+v", cached)
	}
}

func TestARMDirectMatchAndAniSkipNotFound(t *testing.T) {
	client := testClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/themoviedb":
			fmt.Fprint(w, `[{"myanimelist":55}]`)
		case "/v2/skip-times/55/3":
			fmt.Fprint(w, `{"found":false,"results":[{"interval":{"startTime":3,"endTime":5},"skipType":"recap"}]}`)
		case "/segments":
			fmt.Fprint(w, `{"outro":{"start_ms":10000,"end_ms":19000}}`)
		case "/v4/media":
			fmt.Fprint(w, `{broken JSON`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})

	got := client.Fetch(context.Background(), Query{ID: catalog.ID{Type: catalog.TypeAnime, TMDBID: 9}, Season: 1, Episode: 3})
	end := 19.0
	want := Result{Segments: []Segment{{Type: "outro", Start: 10, End: &end, Source: "introdb"}}, Sources: []string{"introdb"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestTTLCacheExpiresEntriesAndEvictsEarliestExpiry(t *testing.T) {
	var cache ttlCache[int, int]
	cache.put(-1, 0, -time.Second)
	if _, ok := cache.get(-1); ok {
		t.Fatal("cache returned an expired entry")
	}
	cache.put(0, 0, time.Minute)
	for i := 1; i <= 1024; i++ {
		cache.put(i, i, time.Hour)
	}
	if _, ok := cache.get(0); ok {
		t.Fatal("cache kept the earliest expiry after reaching capacity")
	}
	if got, ok := cache.get(1024); !ok || got != 1024 {
		t.Errorf("new entry = %d, found %t", got, ok)
	}
}
