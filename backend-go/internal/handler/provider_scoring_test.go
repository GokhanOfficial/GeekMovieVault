package handler

// provider_scoring_test.go covers the handler half of provider scoring: the
// settlement translation in recordSettlement, the wiring of outcomes into the
// manifest store at the end of a stream run, the explore slots the streaming route
// asks for, and the admin telemetry the dashboard renders.
//
// The integration cases drive a REAL provider client against a fake NDJSON sidecar
// and a real SQLite store, because the thing being tested is the chain — wire line,
// client gate, settlement, transaction — and a fake provider can only prove the
// first and the last link of it.

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/config"
	"geekmovievault/internal/manifests"
	"geekmovievault/internal/models"
	"geekmovievault/internal/provider"
)

// streamScoringNow is the instant the manifest store in these tests records at, so
// a written last_attempt_at is predictable.
var streamScoringNow = time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)

// ---------------------------------------------------------------------------
// recordSettlement
// ---------------------------------------------------------------------------

// TestRecordSettlementMeasuresFromTheStartedEvent is the latency definition: a
// provider's cost is the gap between its own `started` line and its first `source`,
// not the gap from the start of the run, because providers in a fan-out begin at
// different times.
func TestRecordSettlementMeasuresFromTheStartedEvent(t *testing.T) {
	runStarted := streamScoringNow
	starts := map[string]int{}
	outcomes := map[string]manifests.ProviderOutcome{}

	recordSettlement(provider.StreamEvent{T: "started", Provider: "1-p", AtMS: 500}, runStarted, starts, outcomes)
	if starts["1-p"] != 500 {
		t.Fatalf("the started instant is %d, want 500", starts["1-p"])
	}
	if len(outcomes) != 0 {
		t.Fatalf("a `started` event recorded an outcome: %+v", outcomes)
	}

	recordSettlement(provider.StreamEvent{T: "source", Provider: "1-p", AtMS: 1500}, runStarted, starts, outcomes)
	got := outcomes["1-p"]
	if got.Kind != manifests.OutcomeSource {
		t.Fatalf("kind = %q, want source", got.Kind)
	}
	if got.LatencyMS != 1000 || got.FirstSourceMS != 1000 {
		t.Fatalf("latency = %d / first source = %d, want 1000 / 1000", got.LatencyMS, got.FirstSourceMS)
	}
}

// TestRecordSettlementFallsBackToTheRunClock covers a sidecar that omits at_ms on a
// source line: the settlement still has to carry a usable latency, so the run's own
// clock stands in.
func TestRecordSettlementFallsBackToTheRunClock(t *testing.T) {
	runStarted := time.Now().Add(-2 * time.Second)
	starts := map[string]int{}
	outcomes := map[string]manifests.ProviderOutcome{}

	recordSettlement(provider.StreamEvent{T: "started", Provider: "1-p", AtMS: 0}, runStarted, starts, outcomes)
	recordSettlement(provider.StreamEvent{T: "source", Provider: "1-p", AtMS: 0}, runStarted, starts, outcomes)

	got := outcomes["1-p"]
	if got.Kind != manifests.OutcomeSource {
		t.Fatalf("kind = %q, want source", got.Kind)
	}
	if got.LatencyMS < 1900 || got.LatencyMS > 2600 {
		t.Errorf("latency = %d, want about 2000 (the run clock)", got.LatencyMS)
	}
	if got.FirstSourceMS != got.LatencyMS {
		t.Errorf("first source = %d, want the same as latency %d", got.FirstSourceMS, got.LatencyMS)
	}
}

// TestRecordSettlementClampsANegativeLatency guards the subtraction: a sidecar whose
// at_ms values disagree (a source stamped before its own start) must not produce a
// negative sample that then drags the latency average down.
func TestRecordSettlementClampsANegativeLatency(t *testing.T) {
	starts := map[string]int{}
	outcomes := map[string]manifests.ProviderOutcome{}
	runStarted := streamScoringNow

	recordSettlement(provider.StreamEvent{T: "started", Provider: "1-p", AtMS: 900}, runStarted, starts, outcomes)
	recordSettlement(provider.StreamEvent{T: "source", Provider: "1-p", AtMS: 400}, runStarted, starts, outcomes)

	if got := outcomes["1-p"]; got.LatencyMS != 0 {
		t.Errorf("latency = %d, want 0", got.LatencyMS)
	}
}

// TestRecordSettlementKeepsTheFirstSource is the rule that makes the sample mean
// "time to first source": a provider that emits three sources is still one scan,
// and the later ones must not overwrite the measurement.
func TestRecordSettlementKeepsTheFirstSource(t *testing.T) {
	starts := map[string]int{"1-p": 0}
	outcomes := map[string]manifests.ProviderOutcome{}
	runStarted := streamScoringNow

	recordSettlement(provider.StreamEvent{T: "source", Provider: "1-p", AtMS: 1000}, runStarted, starts, outcomes)
	recordSettlement(provider.StreamEvent{T: "source", Provider: "1-p", AtMS: 5000}, runStarted, starts, outcomes)

	if got := outcomes["1-p"]; got.FirstSourceMS != 1000 {
		t.Errorf("first source latency = %d, want the first one (1000)", got.FirstSourceMS)
	}
}

// TestRecordSettlementSourceOutranksAFailure covers both orders of the same clash.
// A `failed` before the source describes a provider that recovered (an earlier
// candidate was refused); a `failed` after it describes a provider that answered and
// then errored. Neither may erase the success.
func TestRecordSettlementSourceOutranksAFailure(t *testing.T) {
	runStarted := streamScoringNow

	earlierFailure := map[string]int{"1-p": 0}
	outcomes := map[string]manifests.ProviderOutcome{}
	recordSettlement(provider.StreamEvent{T: "failed", Provider: "1-p", Error: "boom", AtMS: 100}, runStarted, earlierFailure, outcomes)
	if outcomes["1-p"].Kind != manifests.OutcomeError {
		t.Fatalf("kind after a failure = %q, want error", outcomes["1-p"].Kind)
	}
	recordSettlement(provider.StreamEvent{T: "source", Provider: "1-p", AtMS: 200}, runStarted, earlierFailure, outcomes)
	if outcomes["1-p"].Kind != manifests.OutcomeSource {
		t.Fatalf("a later source did not replace the failure: %q", outcomes["1-p"].Kind)
	}

	laterFailure := map[string]int{"1-p": 0}
	outcomes = map[string]manifests.ProviderOutcome{}
	recordSettlement(provider.StreamEvent{T: "source", Provider: "1-p", AtMS: 200}, runStarted, laterFailure, outcomes)
	recordSettlement(provider.StreamEvent{T: "failed", Provider: "1-p", Error: "boom", AtMS: 300}, runStarted, laterFailure, outcomes)
	if outcomes["1-p"].Kind != manifests.OutcomeSource {
		t.Fatalf("a later failure overwrote the source: %q", outcomes["1-p"].Kind)
	}
}

// TestRecordSettlementClassifiesSettlements is the mapping from the wire's event
// kinds to the store's outcome kinds.
func TestRecordSettlementClassifiesSettlements(t *testing.T) {
	runStarted := streamScoringNow
	cases := []struct {
		name  string
		event provider.StreamEvent
		want  manifests.OutcomeKind
	}{
		{"empty", provider.StreamEvent{T: "empty", Provider: "1-p", AtMS: 200}, manifests.OutcomeEmpty},
		{"timeout", provider.StreamEvent{T: "failed", Provider: "1-p", Error: "timeout", AtMS: 200}, manifests.OutcomeTimeout},
		{"error", provider.StreamEvent{T: "failed", Provider: "1-p", Error: "https://x.test: 502", AtMS: 200}, manifests.OutcomeError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			starts := map[string]int{"1-p": 0}
			outcomes := map[string]manifests.ProviderOutcome{}
			recordSettlement(tc.event, runStarted, starts, outcomes)
			got, ok := outcomes["1-p"]
			if !ok {
				t.Fatalf("%s recorded no outcome", tc.name)
			}
			if got.Kind != tc.want {
				t.Fatalf("%s kind = %q, want %q", tc.name, got.Kind, tc.want)
			}
			// A settlement is not a success, so it carries no first-source latency.
			if got.FirstSourceMS != 0 {
				t.Errorf("%s recorded a first-source latency of %d", tc.name, got.FirstSourceMS)
			}
		})
	}
}

// TestRecordSettlementIgnoresNeutralEvents is the "do not punish the victim" rule.
//
// A provider cut off by the run's budget, one that never started because the client
// left, and a skipped one all produced no answer — and none of them is the
// provider's fault. Recording them would teach the ranking to avoid whichever
// providers happen to sit late in a large pool.
func TestRecordSettlementIgnoresNeutralEvents(t *testing.T) {
	runStarted := streamScoringNow
	events := []provider.StreamEvent{
		{T: "failed", Provider: "1-budget", Error: "cut off: budget", AtMS: 9000},
		{T: "failed", Provider: "1-gone", Error: "client gone", AtMS: 9000},
		{T: "skipped", Provider: "1-skipped", Reason: "budget"},
		{T: "ready", AtMS: 1},
		{T: "hb"},
		{T: "unknown-kind", Provider: "1-unknown"},
		{T: "empty", Provider: "", AtMS: 5}, // a settlement with no provider named
	}
	starts := map[string]int{"1-budget": 10, "1-gone": 10, "1-skipped": 10}
	outcomes := map[string]manifests.ProviderOutcome{}

	for _, event := range events {
		recordSettlement(event, runStarted, starts, outcomes)
	}
	if len(outcomes) != 0 {
		t.Fatalf("%d outcomes recorded for events that carry none: %+v", len(outcomes), outcomes)
	}
	if starts["1-budget"] != 10 {
		t.Errorf("a neutral failure moved the start instant to %d", starts["1-budget"])
	}
}

// ---------------------------------------------------------------------------
// The stream route's outcome wiring
// ---------------------------------------------------------------------------

// handlerStatRow is one provider_stats row, as these tests read it back.
type handlerStatRow struct {
	ProviderKey   string     `db:"provider_key"`
	MediaType     string     `db:"media_type"`
	Attempts      int64      `db:"attempts"`
	Successes     int64      `db:"successes"`
	Empties       int64      `db:"empties"`
	Timeouts      int64      `db:"timeouts"`
	Failures      int64      `db:"failures"`
	EWMAHit       float64    `db:"ewma_hit"`
	EWMALatencyMS float64    `db:"ewma_latency_ms"`
	LastSuccessAt *time.Time `db:"last_success_at"`
	LastAttemptAt *time.Time `db:"last_attempt_at"`
}

func readHandlerStats(t *testing.T, db *sqlx.DB) map[string]handlerStatRow {
	t.Helper()
	var rows []handlerStatRow
	if err := db.Select(&rows,
		`SELECT provider_key, media_type, attempts, successes, empties, timeouts, failures,
		        ewma_hit, ewma_latency_ms, last_success_at, last_attempt_at
		   FROM provider_stats ORDER BY provider_key`); err != nil {
		t.Fatalf("read provider_stats: %v", err)
	}
	out := make(map[string]handlerStatRow, len(rows))
	for _, row := range rows {
		out[row.ProviderKey] = row
	}
	return out
}

// waitForStreamRun blocks until every run this handler started has FINISHED.
//
// The route releases its subscriber when `done` is pushed, and the outcome write
// happens just after — so asserting on provider_stats the moment the response
// returns is a race, in either direction. finish() runs after that write, which
// makes the run's own flag the signal to wait on, and it is why the absence cases
// are provable at all: there is no row to poll for.
func waitForStreamRun(t *testing.T, h *Handler) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.streamRunsMu.Lock()
		runs := make([]*streamRun, 0, len(h.streamRuns))
		for _, run := range h.streamRuns {
			runs = append(runs, run)
		}
		h.streamRunsMu.Unlock()

		finished := len(runs) > 0
		for _, run := range runs {
			run.mu.Lock()
			done := run.done
			run.mu.Unlock()
			if !done {
				finished = false
			}
		}
		if finished {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the stream run never finished")
		}
		time.Sleep(time.Millisecond)
	}
}

// streamScoringHandler wires a real provider client to a fake sidecar that answers
// one NDJSON body, and replaces the manifest store with one on a frozen clock.
func streamScoringHandler(t *testing.T, body string) (*Handler, *manifests.Store) {
	t.Helper()
	h, _, _ := newTestHandlerWithSources(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/streams/stream" {
			t.Errorf("the sidecar was asked for %q, want /streams/stream", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)

	h.Providers = provider.NewClient(&config.Config{},
		provider.WithBaseURL(srv.URL),
		// No Timeout: the streaming transport is the caller's deadline only, and a
		// client with one would cut the body rather than test it.
		provider.WithHTTPClient(&http.Client{}))
	store := manifests.NewStore(h.DB, manifests.WithClock(func() time.Time { return streamScoringNow }))
	h.Manifests = store
	return h, store
}

// scoredStreamBody is one fan-out that settles every provider kind the store knows.
func scoredStreamBody() string {
	lines := []string{
		`{"t":"ready","request_id":"run-1","providers":[{"key":"1-good","display":"Good"},{"key":"1-empty","display":"Empty"},{"key":"1-slow","display":"Slow"},{"key":"1-broken","display":"Broken"},{"key":"1-budget","display":"Budget"},{"key":"1-skip","display":"Skip"}],"total":6,"budget_ms":120000}`,
		`{"t":"started","provider":"1-good","at_ms":10}`,
		`{"t":"source","provider":"1-good","at_ms":120,"url":"https://cdn.example.test/good.m3u8","quality":"1080p","format":"hls","lang":"tr"}`,
		`{"t":"started","provider":"1-empty","at_ms":20}`,
		`{"t":"empty","provider":"1-empty","at_ms":220}`,
		`{"t":"started","provider":"1-slow","at_ms":30}`,
		`{"t":"failed","provider":"1-slow","at_ms":900,"error":"timeout"}`,
		`{"t":"started","provider":"1-broken","at_ms":40}`,
		`{"t":"failed","provider":"1-broken","at_ms":340,"error":"https://provider.example.test: 502"}`,
		`{"t":"started","provider":"1-budget","at_ms":50}`,
		`{"t":"failed","provider":"1-budget","at_ms":9000,"error":"cut off: budget"}`,
		`{"t":"skipped","provider":"1-skip","reason":"budget"}`,
		`{"t":"done","count":1,"providers_with_sources":1,"partial":false,"cut_off":null,"cached":false}`,
	}
	return strings.Join(lines, "\n") + "\n"
}

// TestSourcesStreamRecordsProviderOutcomes is the end-to-end case: every settled
// provider gets exactly one row, with the counters its outcome implies and the
// latency measured from its own start.
func TestSourcesStreamRecordsProviderOutcomes(t *testing.T) {
	h, _ := streamScoringHandler(t, scoredStreamBody())
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")

	rec := streamRequest(t, h, id, "type=movie", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	events := decodeStream(t, rec)
	if len(events) == 0 || events[len(events)-1].T != "done" {
		t.Fatalf("the stream did not end with a done event: %s", rec.Body.String())
	}
	waitForStreamRun(t, h)

	stats := readHandlerStats(t, h.DB)
	if len(stats) != 4 {
		t.Fatalf("%d provider_stats rows, want 4 (one per settled provider): %+v", len(stats), stats)
	}

	good := stats["1-good"]
	if good.MediaType != "movie" {
		t.Errorf("1-good media_type = %q, want movie", good.MediaType)
	}
	if good.Attempts != 1 || good.Successes != 1 || good.Failures != 0 {
		t.Errorf("1-good attempts/successes/failures = %d/%d/%d, want 1/1/0",
			good.Attempts, good.Successes, good.Failures)
	}
	if math.Abs(good.EWMALatencyMS-110) > 1e-9 {
		t.Errorf("1-good ewma_latency_ms = %v, want 110 (source at 120, started at 10)", good.EWMALatencyMS)
	}
	if good.LastSuccessAt == nil {
		t.Error("1-good has no last_success_at")
	}
	if good.LastAttemptAt == nil || !good.LastAttemptAt.UTC().Equal(streamScoringNow) {
		t.Errorf("1-good last_attempt_at = %v, want %v", good.LastAttemptAt, streamScoringNow)
	}

	empty := stats["1-empty"]
	if empty.Attempts != 1 || empty.Successes != 0 || empty.Empties != 1 {
		t.Errorf("1-empty attempts/successes/empties = %d/%d/%d, want 1/0/1",
			empty.Attempts, empty.Successes, empty.Empties)
	}

	slow := stats["1-slow"]
	if slow.Timeouts != 1 || slow.Failures != 1 {
		t.Errorf("1-slow timeouts/failures = %d/%d, want 1/1", slow.Timeouts, slow.Failures)
	}

	broken := stats["1-broken"]
	if broken.Timeouts != 0 || broken.Failures != 1 {
		t.Errorf("1-broken timeouts/failures = %d/%d, want 0/1", broken.Timeouts, broken.Failures)
	}

	// A provider cut off by the budget and one never asked are not judged.
	for _, key := range []string{"1-budget", "1-skip"} {
		if _, ok := stats[key]; ok {
			t.Errorf("%s was penalised for a cut-off that is not its fault", key)
		}
	}

	// The recorded outcome is what the ranking will read, so the same scan must have
	// left the reliable provider ahead of the others.
	scores, err := h.Manifests.ProviderScores(context.Background(), "movie")
	if err != nil {
		t.Fatalf("ProviderScores: %v", err)
	}
	ranked := make(map[string]float64, len(scores))
	for _, row := range scores {
		ranked[row.ProviderKey] = row.Score
	}
	if ranked["1-good"] <= ranked["1-empty"] {
		t.Errorf("1-good (%.4f) did not outrank 1-empty (%.4f)", ranked["1-good"], ranked["1-empty"])
	}
}

// TestSourcesStreamDoesNotPenaliseACutOffRun is the budget case from the wire's
// side: the sidecar reports done with a cut_off and answers `skipped` for the
// providers it never reached, and the answer is not cached because it is short.
func TestSourcesStreamDoesNotPenaliseACutOffRun(t *testing.T) {
	body := strings.Join([]string{
		`{"t":"ready","request_id":"run-2","providers":[{"key":"1-fast","display":"Fast"},{"key":"1-late","display":"Late"}],"total":2,"budget_ms":50}`,
		`{"t":"started","provider":"1-fast","at_ms":5}`,
		`{"t":"empty","provider":"1-fast","at_ms":40}`,
		`{"t":"skipped","provider":"1-late","reason":"budget"}`,
		`{"t":"done","count":0,"providers_with_sources":0,"partial":true,"cut_off":"budget","cached":false}`,
	}, "\n") + "\n"

	h, _ := streamScoringHandler(t, body)
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(604, "movie")

	rec := streamRequest(t, h, id, "type=movie", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	waitForStreamRun(t, h)

	stats := readHandlerStats(t, h.DB)
	if _, ok := stats["1-late"]; ok {
		t.Error("a skipped provider was recorded as a failure")
	}
	// The one provider that DID answer is recorded — the cut-off applies to the rest.
	fast, ok := stats["1-fast"]
	if !ok {
		t.Fatalf("the provider that answered was not recorded: %+v", stats)
	}
	if fast.Empties != 1 {
		t.Errorf("1-fast empties = %d, want 1", fast.Empties)
	}
}

// TestSourcesStreamWithoutAManifestStoreStillAnswers is the nil-wiring guard: the
// recording step is an optimisation, so a Handler built without a manifest store
// must still stream its answer.
func TestSourcesStreamWithoutAManifestStoreStillAnswers(t *testing.T) {
	h, _ := streamScoringHandler(t, scoredStreamBody())
	h.Manifests = nil
	user := newUser(t, h.DB, "alice", false)
	id := mediaID(605, "movie")

	rec := streamRequest(t, h, id, "type=movie", withUser(&user))
	statusIs(t, rec, http.StatusOK)
	events := decodeStream(t, rec)
	if len(events) == 0 || events[len(events)-1].T != "done" {
		t.Fatalf("the stream did not end with a done event: %s", rec.Body.String())
	}
	waitForStreamRun(t, h)
	if stats := readHandlerStats(t, h.DB); len(stats) != 0 {
		t.Fatalf("%d rows were written without a manifest store: %+v", len(stats), stats)
	}
}

// ---------------------------------------------------------------------------
// Explore slots on the streaming path only
// ---------------------------------------------------------------------------

// seedScoringPool writes a pool whose stream order is deliberately different from
// its listing order: ten providers with a strong record (the first wave) and three
// never-measured ones behind them.
func seedScoringPool(t *testing.T, h *Handler) {
	t.Helper()
	if _, err := h.DB.Exec(
		`INSERT INTO manifests (id, url, label, enabled, sort_order) VALUES
		   (1, 'https://scoring.example.test/manifest.json', 'Scoring', 1, 10)`); err != nil {
		t.Fatalf("seed manifest: %v", err)
	}

	rows := make([]manifests.ProviderRow, 0, 13)
	for i := 0; i < 10; i++ {
		id := "a" + string(rune('a'+i))
		rows = append(rows, manifests.ProviderRow{
			ProviderID: id, Name: strings.ToUpper(id),
			Filename: "providers/" + id + ".js", Categories: []string{"movie"},
		})
	}
	for _, id := range []string{"e0", "e1", "e2"} {
		rows = append(rows, manifests.ProviderRow{
			ProviderID: id, Name: strings.ToUpper(id),
			Filename: "providers/" + id + ".js", Categories: []string{"movie"},
		})
	}
	if err := h.Manifests.ReplaceProviders(context.Background(), "1", rows); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}

	now := time.Now().UTC()
	for i := 0; i < 10; i++ {
		id := "a" + string(rune('a'+i))
		if _, err := h.DB.Exec(
			`INSERT INTO provider_stats (provider_key, media_type, attempts, successes, ewma_hit, last_attempt_at)
			 VALUES (?, 'movie', 10, 10, 1.0, ?)`, "1-"+id, now); err != nil {
			t.Fatalf("seed stat %s: %v", id, err)
		}
	}
	// e0 has no row at all; e1 was tried three hours ago, e2 one hour ago.
	for id, age := range map[string]time.Duration{"e1": 3 * time.Hour, "e2": time.Hour} {
		if _, err := h.DB.Exec(
			`INSERT INTO provider_stats (provider_key, media_type, attempts, ewma_hit, last_attempt_at)
			 VALUES (?, 'movie', 0, 0, ?)`, "1-"+id, now.Add(-age)); err != nil {
			t.Fatalf("seed stat %s: %v", id, err)
		}
	}
}

// TestStreamRouteAsksForExploreSlotsAndTheOtherRoutesDoNot is the scope of the
// feature: exploration belongs to the progressive route, which can afford a slow
// provider because its rows arrive one at a time. The JSON listing and the
// resolver are single-answer paths, and reordering them would cost the viewer
// latency for a sample nobody is waiting on.
func TestStreamRouteAsksForExploreSlotsAndTheOtherRoutesDoNot(t *testing.T) {
	h, _, fake := newTestHandlerWithSources(t)
	seedScoringPool(t, h)
	ctx := context.Background()

	listed, err := h.Manifests.ProviderOrder(ctx, "movie")
	if err != nil {
		t.Fatalf("ProviderOrder: %v", err)
	}
	streamed, err := h.Manifests.ProviderOrderForStream(ctx, "movie")
	if err != nil {
		t.Fatalf("ProviderOrderForStream: %v", err)
	}
	// The premise: the two orders differ, so an assertion below can tell which one a
	// route used.
	if strings.Join(listed, ",") == strings.Join(streamed, ",") {
		t.Fatalf("the two orders are identical, so this test proves nothing: %v", listed)
	}
	if streamed[2] != "1-e0" {
		t.Fatalf("the explore slot at index 2 holds %q, want 1-e0: %v", streamed[2], streamed)
	}

	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")

	if rec := doGet(h.Sources, "/api/media/"+id+"/sources?type=movie",
		withUser(&user), withPathValue("mediaID", id)); rec.Code != http.StatusOK {
		t.Fatalf("listing status = %d", rec.Code)
	}
	requests := fake.requests()
	if len(requests) != 1 {
		t.Fatalf("%d fan-out requests after the listing, want 1", len(requests))
	}
	if strings.Join(requests[0].Order, ",") != strings.Join(listed, ",") {
		t.Errorf("the JSON listing asked for the explore order:\n got %v\nwant %v", requests[0].Order, listed)
	}

	streamRequest(t, h, id, "type=movie", withUser(&user))
	requests = fake.requests()
	if len(requests) != 2 {
		t.Fatalf("%d fan-out requests after both routes, want 2", len(requests))
	}
	if strings.Join(requests[1].Order, ",") != strings.Join(streamed, ",") {
		t.Errorf("the streaming route did not ask for the explore order:\n got %v\nwant %v", requests[1].Order, streamed)
	}
}

// TestResolveDoesNotAskForExploreSlots is the third construction site. Resolve runs
// on playback, where the viewer is waiting for one URL: the request has to match the
// listing's order or the id it resolves belongs to a cache entry the listing never
// wrote.
func TestResolveDoesNotAskForExploreSlots(t *testing.T) {
	h, fake := playbackHandler(t, nil)
	seedScoringPool(t, h)
	ctx := context.Background()

	listed, err := h.Manifests.ProviderOrder(ctx, "movie")
	if err != nil {
		t.Fatalf("ProviderOrder: %v", err)
	}
	streamed, err := h.Manifests.ProviderOrderForStream(ctx, "movie")
	if err != nil {
		t.Fatalf("ProviderOrderForStream: %v", err)
	}
	if strings.Join(listed, ",") == strings.Join(streamed, ",") {
		t.Fatalf("the two orders are identical, so this test proves nothing: %v", listed)
	}

	user := newUser(t, h.DB, "alice", false)
	id := mediaID(603, "movie")
	src := sourceIDForTest(t, h, id, &user)
	// The status is not asserted: Play resolves the source and then relays bytes from
	// a CDN these tests do not control. The request Resolve was handed is what is
	// under test, and that is decided before any of it.
	doGet(h.Play, "/api/stream/play?src="+src+"&media="+id+"&type=movie", withUser(&user))

	resolved := fake.resolveRequestList()
	if len(resolved) != 1 {
		t.Fatalf("%d resolve calls, want 1", len(resolved))
	}
	if strings.Join(resolved[0].Order, ",") != strings.Join(listed, ",") {
		t.Errorf("Resolve asked for the explore order:\n got %v\nwant %v", resolved[0].Order, listed)
	}
}

// ---------------------------------------------------------------------------
// Admin telemetry
// ---------------------------------------------------------------------------

// TestAdminOverviewReturnsProviderScores is the dashboard's data: one entry per
// provider per pool, with the numbers the panel renders and WITHOUT the two
// internal ranking inputs.
func TestAdminOverviewReturnsProviderScores(t *testing.T) {
	h, _ := newTestHandler(t)
	if _, err := h.DB.Exec(
		`INSERT INTO manifests (id, url, label, enabled, sort_order) VALUES
		   (1, 'https://scoring.example.test/manifest.json', 'Scoring', 1, 10)`); err != nil {
		t.Fatalf("seed manifest: %v", err)
	}
	if err := h.Manifests.ReplaceProviders(context.Background(), "1", []manifests.ProviderRow{
		{ProviderID: "movieone", Name: "Movie One", Filename: "providers/movieone.js", Categories: []string{"movie"}},
		{ProviderID: "seriesone", Name: "Series One", Filename: "providers/seriesone.js", Categories: []string{"series"}},
		{ProviderID: "animeone", Name: "Anime One", Filename: "providers/animeone.js", Categories: []string{"anime"}},
	}); err != nil {
		t.Fatalf("ReplaceProviders: %v", err)
	}
	now := time.Now().UTC()
	if _, err := h.DB.Exec(
		`INSERT INTO provider_stats (provider_key, media_type, attempts, successes, ewma_hit, ewma_latency_ms, last_attempt_at)
		 VALUES ('1-movieone', 'movie', 12, 10, 0.833, 1800, ?)`, now); err != nil {
		t.Fatalf("seed stats: %v", err)
	}

	admin := newUser(t, h.DB, "root", true)
	rec := doRequest(h.AdminOverview, http.MethodGet, "/api/admin/overview", "", withUser(&admin))
	statusIs(t, rec, http.StatusOK)

	payload := decodeMap(t, rec)
	raw, ok := payload["provider_scores"].([]any)
	if !ok {
		t.Fatalf("provider_scores is %T, want an array (a null here breaks the panel)", payload["provider_scores"])
	}
	if len(raw) != 3 {
		t.Fatalf("provider_scores has %d entries, want 3 (one per pool): %v", len(raw), raw)
	}

	byMediaType := make(map[string]map[string]any, len(raw))
	for _, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("a provider_scores entry is %T, want an object", item)
		}
		mediaType, _ := entry["media_type"].(string)
		byMediaType[mediaType] = entry
	}
	for _, mediaType := range []string{"movie", "series", "anime"} {
		entry, ok := byMediaType[mediaType]
		if !ok {
			t.Fatalf("no %q entry in provider_scores: %v", mediaType, raw)
		}
		for _, field := range []string{"provider_key", "provider_name", "score", "status",
			"ewma_hit", "ewma_latency_ms", "attempts", "successes", "empties", "timeouts", "failures"} {
			if _, ok := entry[field]; !ok {
				t.Errorf("%s entry is missing %q: %v", mediaType, field, entry)
			}
		}
		// The ranking inputs are internal. prior_rank is the tie-breaker and `uses`
		// the usage signal; neither is a number the panel shows, and both are marked
		// json:"-" so a rename cannot leak them.
		for _, hidden := range []string{"prior_rank", "uses"} {
			if _, ok := entry[hidden]; ok {
				t.Errorf("%s entry exposes the internal field %q: %v", mediaType, hidden, entry)
			}
		}
	}

	movie := byMediaType["movie"]
	if name, _ := movie["provider_name"].(string); name != "Movie One" {
		t.Errorf("the movie entry's name = %q, want the manifest's name", name)
	}
	if attempts, _ := movie["attempts"].(float64); attempts != 12 {
		t.Errorf("the movie entry's attempts = %v, want 12", movie["attempts"])
	}

	t.Run("empty array on a fresh install", func(t *testing.T) {
		fresh, _ := newTestHandler(t)
		root := newUser(t, fresh.DB, "root", true)
		rec := doRequest(fresh.AdminOverview, http.MethodGet, "/api/admin/overview", "", withUser(&root))
		statusIs(t, rec, http.StatusOK)
		bodyContains(t, rec, `"provider_scores":[]`)
	})
}

func TestStreamOrderComesFromStatsAndFallsBackOnError(t *testing.T) {
	t.Run("uses movie stats order without mixing series providers", func(t *testing.T) {
		h, _, fake := newTestHandlerWithSources(t)
		seedFourTestManifests(t, h)
		if err := h.Manifests.ReplaceProviders(context.Background(), "4", []manifests.ProviderRow{
			{ProviderID: "provider-a", Filename: "providers/provider-a.js", Categories: []string{"movie"}},
			{ProviderID: "provider-b", Filename: "providers/provider-b.js", Categories: []string{"movie"}},
			{ProviderID: "provider-c", Filename: "providers/provider-c.js", Categories: []string{"movie"}},
			{ProviderID: "provider-series", Filename: "providers/provider-series.js", Categories: []string{"series"}},
		}); err != nil {
			t.Fatalf("seed providers: %v", err)
		}
		user := newUser(t, h.DB, "alice", false)
		id := mediaID(603, "movie")

		want, err := h.Manifests.ProviderOrder(context.Background(), "movie")
		if err != nil || len(want) < 3 {
			t.Fatalf("ProviderOrder = %v (err=%v)", want, err)
		}
		rec := doGet(h.Sources, "/api/media/"+id+"/sources?type=movie", withUser(&user), withPathValue("mediaID", id))
		statusIs(t, rec, http.StatusOK)

		requests := fake.requests()
		if len(requests) != 1 {
			t.Fatalf("%d fan-out requests, want 1", len(requests))
		}
		assertSameOrder(t, requests[0].Order, want)
		for _, key := range requests[0].Order {
			if key == "4-provider-series" {
				t.Errorf("series provider appeared in movie Order: %v", requests[0].Order)
			}
		}
	})

	t.Run("falls back to empty order when stats table fails", func(t *testing.T) {
		h, _, fake := newTestHandlerWithSources(t)
		user := newUser(t, h.DB, "alice", false)
		id := mediaID(603, "movie")
		if _, err := h.DB.Exec(`DROP TABLE provider_stats`); err != nil {
			t.Fatalf("drop: %v", err)
		}
		rec := doGet(h.Sources, "/api/media/"+id+"/sources?type=movie", withUser(&user), withPathValue("mediaID", id))
		statusIs(t, rec, http.StatusOK)
		if reqs := fake.requests(); len(reqs) != 1 || len(reqs[0].Order) != 0 {
			t.Errorf("requests = %+v, want 1 request with empty Order", reqs)
		}
	})
}

func assertSameOrder(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("order has %d entries, want %d\n got: %v\nwant: %v", len(got), len(want), got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("orders diverge at %d: got %q, want %q\n got: %v\nwant: %v", i, got[i], want[i], got, want)
		}
	}
}

func (f *fakeSources) resolveRequestList() []provider.StreamRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]provider.StreamRequest, len(f.resolveReqs))
	copy(out, f.resolveReqs)
	return out
}

func sourceIDForTest(t *testing.T, h *Handler, id string, user *models.User) string {
	t.Helper()
	rec := doGet(h.Sources, "/api/media/"+id+"/sources?type=movie", withUser(user), withPathValue("mediaID", id))
	statusIs(t, rec, http.StatusOK)
	items, _ := decodeMap(t, rec)["sources"].([]any)
	if len(items) == 0 {
		t.Fatal("fake produced no sources")
	}
	first, _ := items[0].(map[string]any)
	sourceID, _ := first["id"].(string)
	if sourceID == "" {
		t.Fatal("first source has no id")
	}
	return sourceID
}
