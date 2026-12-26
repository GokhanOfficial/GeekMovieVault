package handler

// sources_stream_test.go covers the relay: the run registry, the client-facing
// projection, and the two properties the phase is graded on — that a second tab
// joins one upstream fan-out, and that a cached title answers with cached:true.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"geekmovievault/internal/provider"
)

// streamOut is the decoded shape of one NDJSON line.
type streamOut struct {
	T                    string `json:"t"`
	RequestID            string `json:"request_id"`
	Provider             string `json:"provider"`
	Error                string `json:"error"`
	Count                int    `json:"count"`
	ProvidersWithSources int    `json:"providers_with_sources"`
	Partial              bool   `json:"partial"`
	CutOff               string `json:"cut_off"`
	Cached               bool   `json:"cached"`
	Total                int    `json:"total"`
	Source               *struct {
		ID       string `json:"id"`
		Provider string `json:"provider"`
		Quality  string `json:"quality"`
		Format   string `json:"format"`
	} `json:"source"`
}

// decodeStream splits an NDJSON body into its events.
func decodeStream(t *testing.T, rec *httptest.ResponseRecorder) []streamOut {
	t.Helper()
	var out []streamOut
	for _, line := range strings.Split(strings.TrimSpace(rec.Body.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var event streamOut
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("line %q is not JSON: %v", line, err)
		}
		out = append(out, event)
	}
	return out
}

// streamRequest builds the request the route receives.
func streamRequest(t *testing.T, h *Handler, id, query string, opts ...reqOpt) *httptest.ResponseRecorder {
	t.Helper()
	target := "/api/media/" + id + "/sources/stream"
	if query != "" {
		target += "?" + query
	}
	opts = append(opts, withPathValue("mediaID", id))
	return doGet(h.SourcesStream, target, opts...)
}

// TestSourcesStreamRequiresAuthentication runs before any bytes are written, which
// is why it can answer a real 401. A stream that opened and then closed would be
// indistinguishable from an empty pool.
func TestSourcesStreamRequiresAuthentication(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	id := mediaID(603, "movie")

	rec := streamRequest(t, h, id, "type=movie")
	statusIs(t, rec, http.StatusUnauthorized)
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want JSON: the head must not be an NDJSON stream", ct)
	}
	if got := len(fake.requests()); got != 0 {
		t.Errorf("%d fan-outs ran for an anonymous request", got)
	}
}

// TestSourcesStreamRejectsAValidatedBodyAsJSONBeforeStreaming is the rule the brief
// states as "never 200, then close".
func TestSourcesStreamRejectsAValidatedBodyAsJSONBeforeStreaming(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)

	cases := []struct {
		name  string
		id    string
		query string
		want  int
	}{
		{"malformed id", "603", "type=movie", http.StatusBadRequest},
		{"legacy id", "legacy:550", "type=movie", http.StatusGone},
		{"type mismatch", mediaID(603, "movie"), "type=serie", http.StatusBadRequest},
		{"season without episode", mediaID(1396, "serie"), "season=1", http.StatusBadRequest},
		{"episode on a film", mediaID(603, "movie"), "season=1&episode=1", http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := streamRequest(t, h, tc.id, tc.query, withUser(&user))
			statusIs(t, rec, tc.want)
			if ct := rec.Header().Get("Content-Type"); strings.HasPrefix(ct, "application/x-ndjson") {
				t.Errorf("Content-Type is %q, so the NDJSON head was committed before validation", ct)
			}
		})
	}
	if got := len(fake.requests()); got != 0 {
		t.Errorf("%d fan-outs ran for a rejected request", got)
	}
}

// TestSourcesStreamRefusesWithoutAProviderClient keeps a misconfigured deployment
// distinguishable from an empty shelf.
func TestSourcesStreamRefusesWithoutAProviderClient(t *testing.T) {
	h, _ := newTestHandler(t)
	h.Providers = nil
	user := newUser(t, h.DB, "alice", false)
	rec := streamRequest(t, h, mediaID(603, "movie"), "type=movie", withUser(&user))
	statusIs(t, rec, http.StatusServiceUnavailable)
}

// TestSourcesStreamEmitsReadyFirstThenSourcesInArrivalOrder is the wire contract.
func TestSourcesStreamEmitsReadyFirstThenSourcesInArrivalOrder(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	rec := streamRequest(t, h, mediaID(603, "movie"), "type=movie", withUser(&user))
	statusIs(t, rec, http.StatusOK)

	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/x-ndjson") {
		t.Fatalf("Content-Type = %q, want application/x-ndjson", ct)
	}
	if rec.Header().Get("X-Accel-Buffering") != "no" {
		t.Errorf("X-Accel-Buffering = %q, want no", rec.Header().Get("X-Accel-Buffering"))
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}

	events := decodeStream(t, rec)
	if len(events) < 3 {
		t.Fatalf("only %d events: %+v", len(events), events)
	}
	if events[0].T != "ready" {
		t.Errorf("the first event is %q, want ready", events[0].T)
	}
	if events[0].Total != 2 {
		t.Errorf("ready.total = %d, want 2", events[0].Total)
	}
	if last := events[len(events)-1]; last.T != "done" {
		t.Errorf("the last event is %q, want done", last.T)
	}

	var sources []streamOut
	for _, e := range events {
		if e.T == "source" {
			sources = append(sources, e)
		}
	}
	if len(sources) != 2 {
		t.Fatalf("%d source events, want 2", len(sources))
	}
	// Arrival order is the contract: the fake emits in its own order and the relay
	// must NOT sort. A sorted list here would mean the panel reorders rows under a
	// viewer's cursor.
	if sources[0].Source.Provider != "stub" || sources[1].Source.Provider != "other" {
		t.Errorf("source order = %s,%s, want the emitter's order",
			sources[0].Source.Provider, sources[1].Source.Provider)
	}
	for i, s := range sources {
		if s.Source == nil || s.Source.ID == "" {
			t.Fatalf("sources[%d] has no id; the player cannot ask /api/stream/play for it", i)
		}
	}
	// And the id on the wire must be the one the player can resolve.
	if got := sources[0].Source.ID; got != provider.SourceID(fake.candidate) {
		t.Errorf("source id = %q, want %q (the id /api/stream/play resolves)",
			got, provider.SourceID(fake.candidate))
	}

	done := events[len(events)-1]
	if done.Count != 2 {
		t.Errorf("done.count = %d, want 2", done.Count)
	}
	if done.ProvidersWithSources != 2 {
		t.Errorf("done.providers_with_sources = %d, want 2", done.ProvidersWithSources)
	}
	if done.Cached {
		t.Error("done.cached = true on a run that had to fan out")
	}
	if done.CutOff != "" {
		t.Errorf("done.cut_off = %q, want empty for a stream that drained", done.CutOff)
	}
}

// TestSourcesStreamNeverEmitsAURLOrHeader is the security boundary on this route.
//
// streamEventOut is a different type from provider.StreamEvent for exactly this
// reason, and the client-facing `source` is provider.Source, which has no URL by
// construction. A future field added to either type is what this catches.
func TestSourcesStreamNeverEmitsAURLOrHeader(t *testing.T) {
	h, _, _ := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	rec := streamRequest(t, h, mediaID(603, "movie"), "type=movie", withUser(&user))
	statusIs(t, rec, http.StatusOK)

	raw := rec.Body.String()
	// `"headers"` is NOT in this list any more: it is a bool flag (see the key-set
	// check below), and a name-based guard would have blocked the flag while letting
	// a map through under any other name. The header NAMES and VALUES are what must
	// never appear, so those are what is asserted.
	for _, forbidden := range []string{"cdn.example", "play.m3u8", "Referer", "Cookie", "User-Agent", `"url"`} {
		if strings.Contains(raw, forbidden) {
			t.Errorf("the stream body contains %q:\n%s", forbidden, raw)
		}
	}
	// A `headers` value that is not a bool is the leak, whatever field carried it.
	for _, m := range regexp.MustCompile(`"headers":([^,}]+)`).FindAllStringSubmatch(raw, -1) {
		if m[1] != "true" && m[1] != "false" {
			t.Errorf("a source carries a non-boolean headers value %s:\n%s", m[1], raw)
		}
	}

	// The key set of a `source` line, not only the fixture's strings: a field added
	// to streamEventOut.Source ships a key nobody here listed.
	//
	// `display` is the manifest's human name, added deliberately in Task 4: `provider`
	// became the namespaced working key that SourceID and the cache use, so it is not
	// a string to show a viewer. It carries no URL and no header.
	//
	// `headers` is a BOOL — it says whether the candidate needs provider headers so the
	// row can warn that a copied direct link will not carry them. It is the only field
	// here whose name could be mistaken for the header map itself, which is why the
	// value is asserted below rather than left to the key list.
	wantKeys := []string{"display", "format", "headers", "id", "lang", "provider", "quality"}
	for _, event := range decodeStream(t, rec) {
		if event.T != "source" {
			continue
		}
		var probe struct {
			Source map[string]any `json:"source"`
		}
		if err := json.Unmarshal([]byte(rawLineFor(t, rec, event.Source.ID)), &probe); err != nil {
			t.Fatalf("decode: %v", err)
		}
		got := make([]string, 0, len(probe.Source))
		for k := range probe.Source {
			got = append(got, k)
		}
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(wantKeys, ",") {
			t.Fatalf("source keys = %v, want %v: a new field here is a new thing the browser receives",
				got, wantKeys)
		}
		if flag, ok := probe.Source["headers"].(bool); !ok || !flag {
			t.Fatalf("source.headers = %#v, want the bool true: this fixture's candidate carries headers, "+
				"and a map or string here would be the leak", probe.Source["headers"])
		}
		break
	}
}

// rawLineFor finds the NDJSON line carrying one source id.
func rawLineFor(t *testing.T, rec *httptest.ResponseRecorder, id string) string {
	t.Helper()
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if strings.Contains(line, id) && strings.Contains(line, `"t":"source"`) {
			return line
		}
	}
	t.Fatalf("no source line carrying %q:\n%s", id, rec.Body.String())
	return ""
}

// TestSourcesStreamDoesNotCacheAFailedRun keeps one failed stream from becoming an
// hour of "no sources".
func TestSourcesStreamDoesNotCacheAFailedRun(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	fake.sourcesErr = fmt.Errorf("sidecar is down: %w", provider.ErrUnavailable)

	rec := streamRequest(t, h, mediaID(603, "movie"), "type=movie", withUser(&user))
	statusIs(t, rec, http.StatusOK) // the head was committed before the failure was known

	events := decodeStream(t, rec)
	done := events[len(events)-1]
	if done.T != "done" {
		t.Fatalf("the last event is %q, want done: the client's finally depends on it", done.T)
	}
	if done.CutOff != "error" {
		t.Errorf("done.cut_off = %q, want error", done.CutOff)
	}
	if got := len(fake.storedResults()); got != 0 {
		t.Errorf("%d cache writes for a failed run, want 0", got)
	}
}

// TestSourcesStreamAnswersALiveCacheEntryImmediately is Requirement 7's proof at
// the handler level: no fan-out, one replayed `done` with cached:true.
func TestSourcesStreamAnswersALiveCacheEntryImmediately(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)
	fake.cached = &provider.SourcesResult{
		Sources: []provider.Source{{
			ID: "stub:1080p:0011223344556677", Provider: "stub", Display: "Stub",
			Quality: "1080p", Format: provider.FormatHLS,
		}},
		Missing: []string{},
	}

	rec := streamRequest(t, h, mediaID(603, "movie"), "type=movie", withUser(&user))
	statusIs(t, rec, http.StatusOK)

	events := decodeStream(t, rec)
	if len(events) != 3 {
		t.Fatalf("%d events, want ready+source+done replayed from the cache: %+v", len(events), events)
	}
	if events[0].T != "ready" || events[1].T != "source" || events[2].T != "done" {
		t.Errorf("event order = %s,%s,%s", events[0].T, events[1].T, events[2].T)
	}
	if !events[2].Cached {
		t.Error("done.cached = false on a cache hit, so Requirement 7's gate cannot be proven")
	}
	if got := len(fake.requests()); got != 0 {
		t.Errorf("%d fan-outs ran for a cached title, want 0", got)
	}
}

// TestSourcesStreamJoinsOneRunForTwoSubscribers is the singleflight property.
//
// Two tabs on one title must cost ONE upstream stream. The fake counts StreamsStream
// calls, and both requests must see the same events.
func TestSourcesStreamJoinsOneRunForTwoSubscribers(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)

	// Hold the first subscriber's run open long enough for the second to join.
	fake.script = &streamScript{delay: 20 * time.Millisecond}
	fake.script.events = []provider.StreamEvent{
		{T: "ready", Total: 1, Providers: []provider.StreamProvider{{Key: "stub", Display: "Stub"}}},
		{T: "source", Provider: "stub", Candidate: &provider.Candidate{
			Provider: "stub", URL: "https://cdn.example/play.m3u8",
			Quality: "1080p", Format: provider.FormatHLS,
		}},
		{T: "done", Count: 1, ProvidersWithSources: 1},
	}

	var wg sync.WaitGroup
	bodies := make([]*httptest.ResponseRecorder, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			bodies[i] = streamRequest(t, h, mediaID(603, "movie"), "type=movie", withUser(&user))
		}(i)
	}
	wg.Wait()

	if got := len(fake.requests()); got != 1 {
		t.Errorf("%d upstream streams for two tabs, want 1", got)
	}
	for i, rec := range bodies {
		events := decodeStream(t, rec)
		if len(events) != 3 {
			t.Fatalf("tab %d got %d events, want the replayed history", i, len(events))
		}
		if events[len(events)-1].T != "done" {
			t.Errorf("tab %d did not end with done", i)
		}
	}
}

// TestSourcesStreamSurvivesItsSubscriberLeaving keeps a closed tab from cancelling
// the work the next viewer needs.
//
// The run is detached from the request context on purpose. Cancelling it would
// throw away a fan-out the viewer already paid for, and the next visitor would pay
// for it again.
func TestSourcesStreamSurvivesItsSubscriberLeaving(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)

	finished := make(chan struct{})
	fake.script = &streamScript{delay: 15 * time.Millisecond}
	fake.script.events = []provider.StreamEvent{
		{T: "ready", Total: 1, Providers: []provider.StreamProvider{{Key: "stub", Display: "Stub"}}},
		{T: "source", Provider: "stub", Candidate: &provider.Candidate{
			Provider: "stub", URL: "https://cdn.example/play.m3u8",
			Quality: "1080p", Format: provider.FormatHLS,
		}},
		{T: "done", Count: 1, ProvidersWithSources: 1},
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/media/"+mediaID(603, "movie")+"/sources/stream", nil).
		WithContext(ctx)
	req.SetPathValue("mediaID", mediaID(603, "movie"))
	*req = *withContextUser(req, &user)

	go func() {
		rec := httptest.NewRecorder()
		h.SourcesStream(rec, req)
		close(finished)
	}()

	// Let the run start, then abandon it.
	time.Sleep(10 * time.Millisecond)
	cancel()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("the handler did not return after its client went away")
	}

	// The run must still complete and cache: a second request gets the answer
	// instead of starting over.
	deadline := time.Now().Add(2 * time.Second)
	for len(fake.storedResults()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(fake.storedResults()); got != 1 {
		t.Fatalf("%d cache writes after the subscriber left, want 1: the run was cancelled", got)
	}
}

// TestSourcesStreamDistinguishesATitleByItsKey keeps two titles from sharing a run.
//
// The registry joins on the cache key, so a key that ignored the episode would
// serve episode 1's sources for every episode of a show.
func TestSourcesStreamDistinguishesATitleByItsKey(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	user := newUser(t, h.DB, "alice", false)

	first := streamRequest(t, h, mediaID(1396, "serie"), "season=1&episode=1", withUser(&user))
	statusIs(t, first, http.StatusOK)
	second := streamRequest(t, h, mediaID(1396, "serie"), "season=1&episode=2", withUser(&user))
	statusIs(t, second, http.StatusOK)

	reqs := fake.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d fan-outs for two episodes, want 2", len(reqs))
	}
	if reqs[0].Episode == reqs[1].Episode {
		t.Errorf("both requests were for episode %d; the run key ignored the episode", reqs[0].Episode)
	}
}

// TestSourcesStreamAnswersAFinishedRunFromTheCache is Requirement 7's gate, measured
// end to end rather than by priming the cache.
//
// The bug this pins, found with a live `curl` through nginx: the run registry joined
// ANY finished run forever, and a finished run is not a cache. So a second visit in
// the same process replayed the first run's event history — its `cached:false` and
// its elapsed time — and the `cached:true` branch in newStreamRun was unreachable
// outside a restart. `time curl -sN … | tail -1` returned `"cached":false` in 11 ms,
// which looks like a cache hit and is not one.
//
// The assertion is not just the flag: it is that the run asked the CLIENT for the
// cache at all (the fake's CachedSources now answers from what the first run
// stored), so the two halves are chained and a run that forgot to store its answer
// shows up as a second fan-out.
func TestSourcesStreamAnswersAFinishedRunFromTheCache(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	fake.serveStored = true
	user := newUser(t, h.DB, "alice", false)

	first := streamRequest(t, h, mediaID(603, "movie"), "type=movie", withUser(&user))
	statusIs(t, first, http.StatusOK)
	if events := decodeStream(t, first); events[len(events)-1].Cached {
		t.Fatal("the first visit reported cached:true; there was nothing to read")
	}
	if got := len(fake.storedResults()); got != 1 {
		t.Fatalf("%d cache writes for the first run, want 1", got)
	}

	second := streamRequest(t, h, mediaID(603, "movie"), "type=movie", withUser(&user))
	statusIs(t, second, http.StatusOK)
	events := decodeStream(t, second)
	if len(events) == 0 {
		t.Fatal("the second visit got no events")
	}
	done := events[len(events)-1]
	if done.T != "done" {
		t.Fatalf("the second visit ended with %q, want done", done.T)
	}
	if !done.Cached {
		t.Error("done.cached = false on the second visit: a finished run was replayed instead of the cache being read")
	}
	if got := len(fake.requests()); got != 1 {
		t.Errorf("%d fan-outs for one title visited twice, want 1", got)
	}
}

// TestSourcesStreamReplaysAFinishedRunThatWasTooShortToCache covers the other half.
//
// A run that ended without `done`, or that the sidecar cut off, is NOT stored. Its
// event history must still be replayable — a viewer who reloads deserves the rows
// already on screen — but the next request must start a fresh run rather than
// report the truncated answer as cached. Reading the run store as if it were the
// cache is what makes a partial answer look permanent.
func TestSourcesStreamReplaysAFailedRunWithoutCallingItCached(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	fake.serveStored = true
	// The real client refuses to keep a cut-off answer; the fake cannot see the flag
	// that decides it, so it is told.
	fake.refuseStore = true
	fake.script = &streamScript{events: []provider.StreamEvent{
		{T: "ready", Total: 1, Providers: []provider.StreamProvider{{Key: "stub", Display: "Stub"}}},
		{T: "done", Count: 0, Partial: true, CutOff: "budget"},
	}}
	user := newUser(t, h.DB, "alice", false)

	first := streamRequest(t, h, mediaID(603, "movie"), "type=movie", withUser(&user))
	statusIs(t, first, http.StatusOK)
	// The truncated rule itself is the real client's (`StoreStreamResult` returns
	// early), and a fake cannot see it: `truncated` is unexported and set by the
	// decoder. What can be asserted here is the relay's half — that it does not turn
	// the replayed history into a cache hit.

	second := streamRequest(t, h, mediaID(603, "movie"), "type=movie", withUser(&user))
	statusIs(t, second, http.StatusOK)
	events := decodeStream(t, second)
	if events[0].T != "ready" {
		t.Errorf("the first replayed event is %q, want ready", events[0].T)
	}
	if last := events[len(events)-1]; last.Cached {
		t.Error("a cut-off run was replayed as cached:true, so a shortened list looks complete for an hour")
	}
	if got := len(fake.requests()); got != 1 {
		t.Errorf("%d fan-outs; the replayed run should have spared the second request", got)
	}
}

// TestFinalEventRecoversTheDoneALateSubscriberMissed is the terminal-event recovery, at
// the layer a unit test can reach.
//
// push() delivers to a subscriber's channel non-blocking, because a request that stopped
// reading must not stall the run for everyone. That is right for every event except the
// last one: `done` is the contract ("every path ends with done"), and the reader's loop
// used to `return` on a closed channel with the comment "its done was delivered before
// the channel closed" — true of the channel, false of a subscriber whose own buffer was
// momentarily full. That reader then exits silently, the page stays on "searching", and
// the failure is indistinguishable from a hang.
func TestFinalEventRecoversTheDoneALateSubscriberMissed(t *testing.T) {
	run := &streamRun{subs: map[int]chan *streamEventOut{}}
	run.push(streamEventOut{T: "ready"})
	run.push(streamEventOut{T: "done", Count: 3})
	run.finish()

	got, ok := run.finalEvent()
	if !ok {
		t.Fatal("finalEvent found no done after a finished run; a late subscriber would exit without one")
	}
	if got.T != "done" || got.Count != 3 {
		t.Errorf("finalEvent = %+v, want the run's done with its count", got)
	}
}

// TestFinalEventIsSilentForAnOverflowedRun is the other half, and it is deliberate: a run
// whose history overflowed cannot serve a coherent replay, which is why push() refuses to
// append done there. Handing a late subscriber a terminal event for a list it never saw
// would tell it the answer was complete.
func TestFinalEventIsSilentForAnOverflowedRun(t *testing.T) {
	run := &streamRun{subs: map[int]chan *streamEventOut{}}
	for i := 0; i <= maxReplayEvents; i++ {
		run.push(streamEventOut{T: "source"})
	}
	run.push(streamEventOut{T: "done", Count: 1})
	run.finish()

	if got, ok := run.finalEvent(); ok {
		t.Errorf("finalEvent = %+v for an overflowed run, want nothing", got)
	}
}

// TestFinalEventIsSilentWhileTheRunIsStillGoing keeps a live run from claiming finished:
// a subscriber whose channel closed for a reason other than finish() must not be handed a
// terminal event the run has not produced yet.
func TestFinalEventIsSilentWhileTheRunIsStillGoing(t *testing.T) {
	run := &streamRun{subs: map[int]chan *streamEventOut{}}
	run.push(streamEventOut{T: "ready"})

	if got, ok := run.finalEvent(); ok {
		t.Errorf("finalEvent = %+v on a live run, want nothing", got)
	}
}

func TestFullStreamReplayIncludesDone(t *testing.T) {
	h := &Handler{}
	run := &streamRun{cached: true}
	for range maxReplayEvents {
		run.push(streamEventOut{T: "source"})
	}
	run.push(streamEventOut{T: "done"})
	run.finish()
	result := make(chan int, 1)
	go func() {
		sub, _ := h.subscribeStream(run, true)
		count := 0
		for e := range sub {
			if e.T == "source" || (e.T == "done" && e.Cached) {
				count++
			}
		}
		result <- count
	}()
	select {
	case n := <-result:
		if n != maxReplayEvents+1 {
			t.Fatal(n)
		}
	case <-time.After(time.Second):
		t.Fatal("terminal event blocked replay")
	}
}

func TestReapConcurrentFinish(t *testing.T) {
	for range 100 {
		r := &streamRun{}
		h := &Handler{streamRuns: map[string]*streamRun{"key": r}}
		finished := make(chan struct{})
		go func() { r.finish(); close(finished) }()
		h.reapStreamRunsLocked()
		<-finished
		h.reapStreamRunsLocked()
		if len(h.streamRuns) != 0 {
			t.Fatal("finished run retained")
		}
	}
}

func TestClearCacheDuringStreamPreventsStaleProviderCacheStore(t *testing.T) {
	sourceSent := make(chan struct{})
	releaseDone := make(chan struct{})
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprintln(w, `{"t":"ready","total":1}`)
		_, _ = fmt.Fprintln(w, `{"t":"source","provider":"provider-a","url":"https://cdn.example.test/stale.m3u8","quality":"1080p","format":"hls"}`)
		if flusher != nil {
			flusher.Flush()
		}
		close(sourceSent)
		<-releaseDone
		_, _ = fmt.Fprintln(w, `{"t":"done","count":1,"providers_with_sources":1,"partial":false}`)
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer sidecar.Close()

	h, _ := newTestHandler(t)
	client := provider.NewClient(h.Config,
		provider.WithBaseURL(sidecar.URL),
		provider.WithHTTPClient(&http.Client{Transport: sidecar.Client().Transport}),
	)
	h.Providers = client
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")
	req := h.streamRequestFor(context.Background(), 603, "movie", 0, 0, true)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- streamRequest(t, h, id, "type=movie", withUser(&user))
	}()

	<-sourceSent
	// Simulate provider cache invalidation occurring after the stream started
	// (including the race window where ClearCache runs directly or concurrently
	// between ready.currentEpoch and StoreStreamResult).
	client.ClearCache()
	close(releaseDone)

	rec := <-done
	statusIs(t, rec, http.StatusOK)

	if got, ok := client.CachedSources(req); ok {
		t.Fatalf("stale stream repopulated provider cache after ClearCache: %+v", got)
	}
}
