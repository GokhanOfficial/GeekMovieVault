package provider

// stream_test.go exercises StreamsStream against httptest servers that emit
// NDJSON in FLUSHED chunks. Every test here is about arrival, not about the
// final collection: a version of the client that buffered the whole body and
// then decoded it would produce byte-identical results, so the assertions are on
// the order events arrive in and on the clock, not on a slice compared at the end.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// ndjsonServer serves one stream body, flushing the FIRST chunk and then waiting
// for the test to release the rest.
//
// The gate is the point: it makes "the first event was delivered before the
// answer was complete" an observable fact rather than an assumption about
// httptest's buffering. A client that waited for EOF would block until release,
// so the assertion fails by timeout instead of passing on a body that happened to
// arrive in pieces.
type ndjsonServer struct {
	t      *testing.T
	first  string
	rest   string
	status int

	release chan struct{}
	firstIn chan string // what the client sent, for the request-shape assertions

	hits atomic.Int64
}

func newNDJSONServer(t *testing.T, first, rest string) *ndjsonServer {
	t.Helper()
	return &ndjsonServer{
		t:       t,
		first:   first,
		rest:    rest,
		status:  http.StatusOK,
		release: make(chan struct{}),
		firstIn: make(chan string, 1),
	}
}

func (s *ndjsonServer) start() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != streamEndpoint {
			s.t.Errorf("unexpected path %q, want %s", r.URL.Path, streamEndpoint)
		}
		s.hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		select {
		case s.firstIn <- string(body):
		default:
		}

		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.WriteHeader(s.status)
		flusher, ok := w.(http.Flusher)
		if !ok {
			s.t.Error("the test server cannot flush, so this test proves nothing")
			return
		}
		_, _ = io.WriteString(w, s.first)
		flusher.Flush()

		// A non-2xx answer is an error document; there is no second half to hold
		// back and nothing to release.
		if s.status < 200 || s.status >= 300 {
			return
		}

		select {
		case <-s.release:
		case <-r.Context().Done():
			return
		case <-time.After(5 * time.Second):
			s.t.Error("the test never released the rest of the stream")
			return
		}
		_, _ = io.WriteString(w, s.rest)
		flusher.Flush()
	}))
}

// client builds a client pointed at `srv` whose streaming transport has NO
// timeout — the production shape. newTestClient's httptest client has none
// either, but saying it here keeps the reason visible at the call site.
func (s *ndjsonServer) client(srv *httptest.Server) *Client {
	s.t.Helper()
	return NewClient(newTestConfig(s.t), WithBaseURL(srv.URL), WithHTTPClient(&http.Client{}))
}

const (
	readyLine = `{"t":"ready","request_id":"req-1","providers":[{"key":"7-provider-a","display":"Provider A"},{"key":"7-provider-b","display":"Provider B"}],"total":2,"budget_ms":120000,"cached":false}` + "\n"
	sourceOne = `{"t":"source","provider":"7-provider-a","provider_name":"Provider A","quality":"1080p","format":"hls","lang":"tr","headers":{"Referer":"https://pl.example.test/"},"url":"https://cdn.example.test/one.m3u8?token=SECRET"}` + "\n"
	doneTwo   = `{"t":"done","count":1,"providers_with_sources":1,"partial":false,"cut_off":null,"cached":false,"elapsed_ms":1234}` + "\n"
)

// TestStreamsStreamDeliversEventsBeforeTheBodyEnds is the property the whole
// route exists for.
//
// `ready` and the `source` line are in the FIRST chunk; `done` is held back. So
// the assertion is not merely "events arrived" but "the source was handed to the
// caller while the answer was still incomplete" — which a buffering client cannot
// do, because it would block on the held-back half before emitting anything.
func TestStreamsStreamDeliversEventsBeforeTheBodyEnds(t *testing.T) {
	s := newNDJSONServer(t, readyLine+sourceOne, doneTwo)
	srv := s.start()
	defer srv.Close()

	c := s.client(srv)

	type arrival struct {
		event StreamEvent
		at    time.Time
	}
	events := make(chan arrival, 8)
	done := make(chan error, 1)

	go func() {
		_, err := c.StreamsStream(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"},
			func(e StreamEvent) error {
				events <- arrival{event: e, at: time.Now()}
				return nil
			})
		done <- err
	}()

	// The first two lines must arrive while the server is still holding `rest`.
	var first, second arrival
	select {
	case first = <-events:
	case <-time.After(2 * time.Second):
		t.Fatal("no event arrived before the body was released, so the client buffered the stream")
	}
	select {
	case second = <-events:
	case <-time.After(2 * time.Second):
		t.Fatal("the first event arrived but the loop then blocked; the decode is not incremental")
	}

	if first.event.T != "ready" {
		t.Fatalf("the first event is %q, want ready", first.event.T)
	}
	if second.event.T != "source" {
		t.Fatalf("the second event is %q, want source", second.event.T)
	}
	// And nothing else may have arrived: the terminal event is still being held.
	select {
	case extra := <-events:
		t.Fatalf("a third event (%q) arrived before the body was released, so the server answered in one piece", extra.event.T)
	case <-time.After(100 * time.Millisecond):
	}
	if second.event.Candidate == nil {
		t.Fatal("the source event carries no candidate")
	}
	if second.event.Candidate.URL == "" {
		t.Error("the candidate lost its URL; the relay cannot play it")
	}
	if got := second.event.Candidate.Headers["Referer"]; got != "https://pl.example.test/" {
		t.Errorf("Referer = %q, want the provider's header preserved for the proxy", got)
	}
	if second.event.Candidate.Display != "Provider A" {
		t.Errorf("Display = %q, want the manifest name", second.event.Candidate.Display)
	}

	close(s.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("StreamsStream: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("StreamsStream did not return after the body completed")
	}
}

// TestStreamsStreamReturnsTheCollectableResult pins the cache write's input.
//
// Part C writes this value to the store Sources reads, and it is the only thing
// that makes a second viewer of the title free. A version that returned only an
// error would force the relay to re-derive candidates from raw wire fields,
// i.e. to have its own copy of the URL and header gates.
func TestStreamsStreamReturnsTheCollectableResult(t *testing.T) {
	s := newNDJSONServer(t, readyLine, sourceOne+doneTwo)
	srv := s.start()
	defer srv.Close()
	close(s.release) // nothing to hold back for a whole-body read

	c := s.client(srv)
	var kinds []string
	result, err := c.StreamsStream(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"},
		func(e StreamEvent) error {
			kinds = append(kinds, e.T)
			return nil
		})
	if err != nil {
		t.Fatalf("StreamsStream: %v", err)
	}

	if strings.Join(kinds, ",") != "ready,source,done" {
		t.Errorf("events = %v, want ready,source,done", kinds)
	}
	if len(result.Candidates) != 1 {
		t.Fatalf("candidates = %d, want 1", len(result.Candidates))
	}
	if result.truncated {
		t.Error("a complete stream is marked truncated, so it would never be cached")
	}
	if result.Candidates[0].Format != FormatHLS {
		t.Errorf("format = %q, want hls from the declared value", result.Candidates[0].Format)
	}
}

// TestStreamsStreamNeverEmitsARejectedCandidate is the security boundary on this
// path: the gate is this client's, not the sidecar's, and a candidate it refuses
// must not reach the relay's emitter even as a failure payload.
func TestStreamsStreamNeverEmitsARejectedCandidate(t *testing.T) {
	// an http:// URL: refused unconditionally by config.ValidateMediaURL, whatever
	// the allow-list says.
	bad := `{"t":"source","provider":"7-provider-a","quality":"1080p","format":"hls","url":"http://cdn.example.test/insecure.m3u8"}` + "\n"
	s := newNDJSONServer(t, readyLine, bad+doneTwo)
	srv := s.start()
	defer srv.Close()
	close(s.release)

	c := s.client(srv)
	var events []StreamEvent
	result, err := c.StreamsStream(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"},
		func(e StreamEvent) error {
			events = append(events, e)
			return nil
		})
	if err != nil {
		t.Fatalf("StreamsStream: %v", err)
	}

	for _, e := range events {
		if e.T == "source" {
			t.Fatalf("a rejected candidate was emitted as a source: %+v", e.Candidate)
		}
	}
	if len(result.Candidates) != 0 {
		t.Errorf("candidates = %d, want 0 after the gate", len(result.Candidates))
	}
	var refused bool
	for _, f := range result.Failed {
		if strings.HasPrefix(f.Error, "candidate rejected:") {
			refused = true
		}
	}
	if !refused {
		t.Errorf("failed = %+v, want a candidate-rejected entry so the UI can name the provider", result.Failed)
	}
	// And the relay still learns the provider is done, or its row never resolves.
	var sawFailure bool
	for _, e := range events {
		if e.T == "failed" && e.Provider == "7-provider-a" {
			sawFailure = true
		}
	}
	if !sawFailure {
		t.Error("no failed event for the provider whose candidate was refused; its row would hang")
	}
}

// TestStreamsStreamIgnoresAnUnknownEventType keeps a newer sidecar from breaking
// an older server. The rule is in the brief because the failure mode is a
// deployment-order accident, not a bug anybody would write on purpose.
// TestStreamsStreamRecordsSkippedAndFailedProviders pins the two lines the cache
// reads.
//
// `partial` and `missing_providers` are DERIVED from the collected Failed list
// (buildSourcesResult), so anything that only reached the browser is lost the moment
// the answer is stored: the next visit reads an answer that says every provider
// replied. Found live, comparing the two routes on the same cached title — the stream
// said "partial":true and /sources said partial false, missing [].
func TestStreamsStreamRecordsSkippedAndFailedProviders(t *testing.T) {
	body := `{"t":"failed","provider":"7-down","error":"timeout"}` + "\n" +
		`{"t":"skipped","provider":"7-neverasked","reason":"budget"}` + "\n" +
		`{"t":"done","count":0,"providers_with_sources":0,"partial":true,"cut_off":"budget","cached":false}` + "\n"
	s := newNDJSONServer(t, readyLine, body)
	srv := s.start()
	defer srv.Close()
	close(s.release)

	c := s.client(srv)
	result, err := c.StreamsStream(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"},
		func(StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("StreamsStream: %v", err)
	}

	byProvider := make(map[string]string, len(result.Failed))
	for _, failure := range result.Failed {
		byProvider[failure.Provider] = failure.Error
	}
	if got := byProvider["7-down"]; got != "timeout" {
		t.Errorf("the failed provider was not recorded (got %q); the stored answer would claim it replied", got)
	}
	// A provider that was never asked is not a provider that answered. It carries the
	// same `cut off:` prefix normaliseStreams uses, which is what marks the answer
	// shortened — so this line does double duty as the truncated rule's input.
	if got := byProvider["7-neverasked"]; !strings.HasPrefix(got, "cut off:") {
		t.Errorf("the skipped provider was recorded as %q, want a cut-off failure", got)
	}
	// And it must reach the client-facing view as missing, not be swallowed.
	view := buildSourcesResult(result)
	if !view.Partial {
		t.Error("partial = false over a run with a timeout and a skipped provider")
	}
	if len(view.Missing) != 2 {
		t.Errorf("missing = %v, want both providers named", view.Missing)
	}
}

func TestStreamsStreamIgnoresAnUnknownEventType(t *testing.T) {
	odd := `{"t":"provider_stats","provider":"7-provider-a","ms":42}` + "\n" + `{"t":"hb"}` + "\n"
	s := newNDJSONServer(t, readyLine, sourceOne+odd+doneTwo)
	srv := s.start()
	defer srv.Close()
	close(s.release)

	c := s.client(srv)
	var kinds []string
	result, err := c.StreamsStream(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"},
		func(e StreamEvent) error {
			kinds = append(kinds, e.T)
			return nil
		})
	if err != nil {
		t.Fatalf("an unknown event type failed the stream: %v", err)
	}
	if strings.Join(kinds, ",") != "ready,source,done" {
		t.Errorf("events = %v, want the unknown type and the heartbeat both skipped", kinds)
	}
	if len(result.Candidates) != 1 {
		t.Errorf("candidates = %d, want 1: an unknown line must not stop the decode", len(result.Candidates))
	}
}

// TestStreamsStreamMarksACutOffAnswerTruncated pins the cache rule on this path.
//
// `cut_off` non-null means the pool did not drain. Caching that as a complete
// answer is what turns one slow fan-out into an hour of "these are all the
// sources" once P5 raises the TTL.
func TestStreamsStreamMarksACutOffAnswerTruncated(t *testing.T) {
	cut := `{"t":"done","count":1,"providers_with_sources":1,"partial":true,"cut_off":"budget","cached":false,"elapsed_ms":900}` + "\n"
	s := newNDJSONServer(t, readyLine, sourceOne+cut)
	srv := s.start()
	defer srv.Close()
	close(s.release)

	c := s.client(srv)
	result, err := c.StreamsStream(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"},
		func(StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("StreamsStream: %v", err)
	}
	if !result.truncated {
		t.Error("a cut-off stream is not marked truncated, so a shortened list would be cached as complete")
	}
}

// TestStreamsStreamEndsWithoutDoneIsTruncated covers the sidecar dying mid-stream.
//
// The relay's `finally` depends on a terminal event, and a body that stops after
// two lines is indistinguishable from a complete one at the decoder. Recording it
// as a cut-off makes it visible AND keeps it out of the cache.
func TestStreamsStreamEndsWithoutDoneIsTruncated(t *testing.T) {
	s := newNDJSONServer(t, readyLine, sourceOne) // no done line
	srv := s.start()
	defer srv.Close()
	close(s.release)

	c := s.client(srv)
	var last StreamEvent
	result, err := c.StreamsStream(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"},
		func(e StreamEvent) error {
			if e.T == "done" {
				t.Error("a done event was emitted for a stream that never sent one")
			}
			last = e
			return nil
		})
	if err != nil {
		t.Fatalf("StreamsStream: %v", err)
	}
	if last.T != "source" {
		t.Errorf("the last event is %q, want source", last.T)
	}
	if !result.truncated {
		t.Error("a stream that ended without done is not marked truncated")
	}
	var flagged bool
	for _, f := range result.Failed {
		if f.Provider == sidecarFailureProvider && strings.HasPrefix(f.Error, "cut off:") {
			flagged = true
		}
	}
	if !flagged {
		t.Errorf("failed = %+v, want a cut-off entry from this client", result.Failed)
	}
}

// TestStreamsStreamSendsTheOrderedPool keeps the body in step with requestBodyFor.
//
// The relay's cache key is built from Order and Cap, so a body that did not carry
// them would be answered by a different scan than the key describes.
func TestStreamsStreamSendsTheOrderedPool(t *testing.T) {
	s := newNDJSONServer(t, readyLine, doneTwo)
	srv := s.start()
	defer srv.Close()
	close(s.release)

	c := s.client(srv)
	_, err := c.StreamsStream(context.Background(), StreamRequest{
		TMDBID: 603, MediaType: "movie", Order: []string{"7-provider-a"}, Cap: 3,
	}, func(StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("StreamsStream: %v", err)
	}

	var body map[string]any
	select {
	case raw := <-s.firstIn:
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatalf("the request body is not JSON: %v (%s)", err, raw)
		}
	default:
		t.Fatal("the server saw no request")
	}
	if body["id"] != "603" {
		t.Errorf("id = %v, want the numeric TMDB id as a string", body["id"])
	}
	if body["type"] != "movie" {
		t.Errorf("type = %v, want the wire value movie", body["type"])
	}
	if body["cap"] != float64(3) {
		t.Errorf("cap = %v, want 3", body["cap"])
	}
	order, ok := body["order"].([]any)
	if !ok || len(order) != 1 || order[0] != "7-provider-a" {
		t.Errorf("order = %v, want [7-provider-a]", body["order"])
	}
}

// TestStreamsStreamMapsARejectedBodyToBadRequest keeps "the sidecar refused this
// request" from being rendered as "this title has no sources".
func TestStreamsStreamMapsARejectedBodyToBadRequest(t *testing.T) {
	s := newNDJSONServer(t, `{"error":"bad_request","detail":"\"type\" must be one of movie, series, anime"}`, "")
	s.status = http.StatusBadRequest
	srv := s.start()
	defer srv.Close()

	c := s.client(srv)
	_, err := c.StreamsStream(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"},
		func(StreamEvent) error { return nil })
	if !errors.Is(err, ErrBadRequest) {
		t.Fatalf("err = %v, want ErrBadRequest", err)
	}
	if err != nil && strings.Contains(err.Error(), "https://") {
		t.Errorf("the error carries a URL: %v", err)
	}
}

// TestStreamsStreamIsNotBoundedByTheFanOutTimeout is the regression guard for the
// single most likely "tidy-up" in this package: pointing the streaming path at
// c.http, whose 32 s timeout would cut a 120 s stream.
//
// Two claims, because they fail independently: the WIRING (a client built from
// configuration gives the stream transport no timeout at all) and the BEHAVIOUR (a
// body held open past the fan-out deadline still completes).
func TestStreamsStreamIsNotBoundedByTheFanOutTimeout(t *testing.T) {
	built := NewClient(newTestConfig(t))
	if built.http.Timeout <= 0 {
		t.Fatal("the JSON transport has no timeout; this test would prove nothing")
	}
	if built.stream == nil {
		t.Fatal("NewClient left the streaming transport nil")
	}
	if built.stream.Timeout != 0 {
		t.Errorf("the streaming transport carries Timeout %s; a 120 s stream would be cut mid-answer",
			built.stream.Timeout)
	}

	// Behaviour. A budget of 1 ms builds a fan-out client that would time out
	// almost immediately; the stream must outlive it.
	s := newNDJSONServer(t, readyLine, doneTwo)
	srv := s.start()
	defer srv.Close()

	c := NewClient(newTestConfig(t), WithBaseURL(srv.URL), WithBudget(time.Millisecond),
		WithHTTPClient(&http.Client{}))
	if c.requestDeadline() > 100*time.Millisecond {
		t.Fatalf("requestDeadline = %s; this test needs a budget smaller than the hold", c.requestDeadline())
	}

	var reached bool
	done := make(chan error, 1)
	go func() {
		_, err := c.StreamsStream(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"},
			func(e StreamEvent) error {
				if e.T == "ready" {
					reached = true
				}
				return nil
			})
		done <- err
	}()

	// Hold the rest for longer than the fan-out deadline would allow, then release.
	time.Sleep(150 * time.Millisecond)
	close(s.release)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the stream was cut by the fan-out deadline: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("StreamsStream never returned")
	}
	if !reached {
		t.Error("no ready event was delivered")
	}
}

// TestStreamsStreamProducesTheSameResultAsTheJSONPath is the equivalence check.
//
// The stream is a second transport for the same question. If the two disagree
// about candidates, source ids or failures, the relay's cache would hold
// whichever shape wrote last and Play would resolve ids from a different list
// than the one the viewer is looking at.
func TestStreamsStreamProducesTheSameResultAsTheJSONPath(t *testing.T) {
	payload := map[string]any{
		"streams": []map[string]any{{
			"provider": "7-provider-a", "provider_name": "Provider A",
			"url":     "https://cdn.example.test/one.m3u8?token=SECRET",
			"headers": map[string]string{"Referer": "https://pl.example.test/"},
			"quality": "1080p", "format": "hls", "lang": "tr",
		}},
		"failed": []map[string]string{{"provider": "7-provider-b", "error": "timeout"}},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}

	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/streams":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(body)
		case streamEndpoint:
			w.Header().Set("Content-Type", "application/x-ndjson")
			fl := w.(http.Flusher)
			_, _ = io.WriteString(w, sourceOne)
			fl.Flush()
			_, _ = io.WriteString(w, `{"t":"failed","provider":"7-provider-b","error":"timeout"}`+"\n"+
				`{"t":"done","count":1,"providers_with_sources":1,"partial":true,"cut_off":null,"cached":false}`+"\n")
			fl.Flush()
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := NewClient(newTestConfig(t), WithBaseURL(srv.URL), WithHTTPClient(&http.Client{}))

	jsonResult, err := c.Streams(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"})
	if err != nil {
		t.Fatalf("Streams: %v", err)
	}
	streamResult, err := c.StreamsStream(context.Background(), StreamRequest{TMDBID: 603, MediaType: "movie"},
		func(StreamEvent) error { return nil })
	if err != nil {
		t.Fatalf("StreamsStream: %v", err)
	}

	if len(jsonResult.Candidates) != len(streamResult.Candidates) {
		t.Fatalf("candidates: json=%d stream=%d", len(jsonResult.Candidates), len(streamResult.Candidates))
	}
	// The fixtures are different URLs on purpose, so the ids differ; what must match
	// is everything the UI and the cache key on.
	for i := range jsonResult.Candidates {
		j, s := jsonResult.Candidates[i], streamResult.Candidates[i]
		if j.Provider != s.Provider || j.Quality != s.Quality || j.Format != s.Format ||
			j.Lang != s.Lang || j.Display != s.Display {
			t.Errorf("candidate %d differs: json=%+v stream=%+v", i, j, s)
		}
		if fmt.Sprint(j.Headers) != fmt.Sprint(s.Headers) {
			t.Errorf("candidate %d headers differ: json=%v stream=%v", i, j.Headers, s.Headers)
		}
	}
	if jsonResult.truncated != streamResult.truncated {
		t.Errorf("truncated differs: json=%v stream=%v", jsonResult.truncated, streamResult.truncated)
	}

	// The failures, not just the candidates. This is what the cache stores, and
	// `partial`/`missing_providers` are DERIVED from it (buildSourcesResult): a stream
	// that drops the wire's `failed` events stores an answer that says every provider
	// answered, so the next visit reports partial:false over a list that is short.
	//
	// Measured live, which is why this assertion exists: the streaming route said
	// `"partial":true` and the `/sources` answer for the same cached title said
	// `partial False, missing []`.
	if len(jsonResult.Failed) != len(streamResult.Failed) {
		t.Fatalf("failures: json=%+v stream=%+v", jsonResult.Failed, streamResult.Failed)
	}
	for i := range jsonResult.Failed {
		if jsonResult.Failed[i].Provider != streamResult.Failed[i].Provider {
			t.Errorf("failure %d provider: json=%q stream=%q",
				i, jsonResult.Failed[i].Provider, streamResult.Failed[i].Provider)
		}
	}
}

// TestStoreStreamResultReportsWhatItKept is the signal the relay replays from.
//
// The relay marks a late reader's `done` as cached:true only when this call said the
// answer was kept. A bool that always said true would let a cut-off answer be
// advertised as an hour of coverage it does not have — which is exactly the failure
// the truncated rule exists to prevent, reintroduced through the return value.
func TestStoreStreamResultReportsWhatItKept(t *testing.T) {
	c := NewClient(newTestConfig(t), WithBaseURL("https://provider.example.test"))
	req := StreamRequest{TMDBID: 603, MediaType: "movie"}

	complete := StreamsResult{Candidates: []Candidate{{
		Provider: "7-provider-a", URL: "https://cdn.example.test/a.m3u8", Quality: "1080p", Format: FormatHLS,
	}}}
	if ok := c.StoreStreamResult(req, complete); !ok {
		t.Error("a complete answer reported that it was not kept")
	}
	if _, hit := c.CachedSources(req); !hit {
		t.Error("a kept answer is not readable from the cache that was just written")
	}

	cutOff := StreamsResult{
		Candidates: complete.Candidates,
		Failed:     []Failure{{Provider: "sidecar", Error: "cut off: budget"}},
		truncated:  true,
	}
	other := StreamRequest{TMDBID: 604, MediaType: "movie"}
	if ok := c.StoreStreamResult(other, cutOff); ok {
		t.Error("a truncated answer reported that it was kept")
	}
	if _, hit := c.CachedSources(other); hit {
		t.Error("a truncated answer reached the cache")
	}
}

// TestCappedReaderAcceptsABodyThatExactlyFillsTheBudget is the boundary the cap used
// to get wrong, and it is not a hypothetical: a run that is truncated exactly at the
// limit is the one size a size limit must handle.
//
// cappedReader returned errStreamTooLarge the moment `remaining` hit 0, without asking
// the underlying reader whether anything was left. json.Decoder reads ahead after the
// last complete value, so a body of exactly maxStreamBytes bytes — complete, in budget,
// every event well-formed — was classified as "stream exceeds the size cap" and the
// whole run failed. The probe read is what distinguishes "the budget is spent and there
// is more" from "the budget is spent and the answer ended".
func TestCappedReaderAcceptsABodyThatExactlyFillsTheBudget(t *testing.T) {
	body := []byte(`{"t":"done","count":0}`)
	cr := &cappedReader{r: bytes.NewReader(body), remaining: int64(len(body))}

	got, err := io.ReadAll(cr)
	if err != nil {
		t.Fatalf("reading a body that exactly fills the budget: %v — an in-budget answer "+
			"must not be reported as oversized", err)
	}
	if !bytes.Equal(got, body) {
		t.Errorf("read %q, want the whole body", got)
	}
}

// TestCappedReaderStillRefusesTheBytePastTheBudget is the other direction, and the one
// the cap exists for. The probe must not turn "one byte too many" into a silent
// truncation: a sidecar that ignores the limit has to be refused, not shortened.
func TestCappedReaderStillRefusesTheBytePastTheBudget(t *testing.T) {
	body := []byte(`{"t":"done","count":0}`)
	cr := &cappedReader{r: bytes.NewReader(body), remaining: int64(len(body) - 1)}

	if _, err := io.ReadAll(cr); !errors.Is(err, errStreamTooLarge) {
		t.Fatalf("err = %v, want errStreamTooLarge for a body one byte over the budget", err)
	}
}
