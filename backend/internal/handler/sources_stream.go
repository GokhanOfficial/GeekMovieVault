package handler

// sources_stream.go relays the sidecar's NDJSON stream to the browser as NDJSON.
//
// Three things make this route different from every other JSON handler here, and
// each of them is a way it can fail while looking healthy:
//
//  1. The response is committed BEFORE the data exists. Once the status line is
//     on the wire there is no 40x and no 50x left: every failure from that moment
//     has to be an event. That is why the handler answers its rejections first and
//     only then writes the head (answerBeforeStreaming).
//  2. The run outlives its subscribers. A run is detached from the request's
//     context, shared by every tab asking the same question, replayed to a late
//     joiner and cached when it finishes — otherwise two tabs are two fan-outs and
//     the click still waits, which is exactly what this phase exists to remove.
//  3. The stream is the ONLY source of the cache entry /api/stream/play reads.
//     Nothing else refreshes it on this path, so a run that does not write to the
//     store leaves the player resolving cold.
//
// The client-facing event type below (streamEventOut) is a different type from
// provider.StreamEvent on purpose: the provider event carries a Candidate, which
// has the live CDN URL and the headers it needs. Building the outbound event field
// by field means a leak requires adding a field here, in the one place a reviewer
// reads for exactly that.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/httputil"
	"geekmovievault/internal/manifests"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/provider"
)

const (
	// maxReplayEvents bounds one run's event history.
	//
	// A late joiner is replayed from this buffer. With multiple extension
	// manifests enabled (e.g. 135+ providers per pool), each provider emits
	// `started` + (`source`… | `empty`/`failed`) plus `ready` and `done`.
	// 4096 covers large multi-manifest pools cleanly without overflowing.
	maxReplayEvents = 4096

	// heartbeatInterval keeps an idle proxy from closing a connection that is merely
	// waiting on a slow provider. 15 s is well under nginx's 180 s read timeout.
	heartbeatInterval = 15 * time.Second

	// cacheMaxRuns bounds how many runs are tracked at once. A run is far heavier
	// than a cache entry (a goroutine plus a fan-out in flight), so it is tighter
	// than provider's cacheMaxEntries: the working set is still "titles somebody is
	// looking at right now".
	cacheMaxRuns = 64

	// maxStreamSubscribers bounds concurrent readers of ONE run.
	//
	// Without it, one title held open by a hundred tabs is a hundred goroutines
	// each holding a buffered writer, and the run cannot be collected while any of
	// them lingers. The bound is the connection limit a browser already imposes,
	// times a few tabs.
	maxStreamSubscribers = 16
)

// streamEventOut is one line as the browser receives it.
//
// `omitempty` is load-bearing: these lines are small and frequent, and a
// `"provider":""` on a `hb` line is a key the frontend has to learn to ignore.
type streamEventOut struct {
	T string `json:"t"`

	RequestID string              `json:"request_id,omitempty"`
	Providers []streamProviderOut `json:"providers,omitempty"`
	Total     int                 `json:"total,omitempty"`
	BudgetMS  int64               `json:"budget_ms,omitempty"`

	Provider string `json:"provider,omitempty"`
	AtMS     int    `json:"at_ms,omitempty"`
	Code     string `json:"code,omitempty"`
	Error    string `json:"error,omitempty"`
	Reason   string `json:"reason,omitempty"`

	// Source is the client-safe source row. It carries no URL and no headers:
	// provider.Source has neither by construction.
	Source *provider.Source `json:"source,omitempty"`

	Count                int    `json:"count,omitempty"`
	ProvidersWithSources int    `json:"providers_with_sources,omitempty"`
	Partial              bool   `json:"partial,omitempty"`
	CutOff               string `json:"cut_off,omitempty"`
	Cached               bool   `json:"cached"`
	ElapsedMS            int64  `json:"elapsed_ms"`
}

// streamProviderOut is one `ready` entry: the namespaced key a `source` event
// matches, and the name a viewer reads.
type streamProviderOut struct {
	Key     string `json:"key"`
	Display string `json:"display"`
}

// streamRun is one detached fan-out and its replayable history.
type streamRun struct {
	key string

	// ctx bounds the whole run and is NOT the subscriber's context. See the file
	// header: the run finishes and caches even if every tab closes.
	ctx    context.Context
	cancel context.CancelFunc

	mu         sync.Mutex
	events     []*streamEventOut
	candidates map[string]provider.Candidate
	subs       map[int]chan *streamEventOut
	nextSub    int
	done       bool
	// finishedAt is when finish ran; joinable reads it under the same lock.
	finishedAt time.Time
	// cached reports that this run's answer reached the provider cache, so a
	// replayed `done` is telling the truth when it says the viewer did not pay for
	// a fan-out. Set once, under the lock, after StoreStreamResult returns.
	cached bool
	// overflow is set when the history exceeded maxReplayEvents. A run that
	// overflowed can still serve its CURRENT subscribers; it can only be joined by
	// a new one if the joiner starts a fresh run.
	overflow bool
}

// SourcesStream handles GET /api/media/{mediaID}/sources/stream.
//
// Auth and the media-id checks run BEFORE the response head is committed, so a
// client bug still gets a real status: a 200 that closes without `ready` is
// indistinguishable from an empty pool, which is the misdiagnosis this whole
// phase is about.
func (h *Handler) SourcesStream(w http.ResponseWriter, r *http.Request) {
	if middleware.UserFromContext(r.Context()) == nil {
		writeStreamRejection(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "Kaynakları görmek için giriş yapmalısınız")
		return
	}
	if h.Providers == nil {
		writeStreamRejection(w, http.StatusServiceUnavailable, httputil.CodeProviderNotConfigured, "Sağlayıcı servisi yapılandırılmamış")
		return
	}

	id, ok := h.parseMediaID(w, r.PathValue("mediaID"), r.URL.Query().Get("type"))
	if !ok {
		return
	}
	season := parseIntParam(r, "season", 0)
	episode := parseIntParam(r, "episode", 0)
	if !validateEpisodeParams(w, id, season, episode, writeStreamRejection) {
		return
	}

	req := h.streamRequestFor(r.Context(), id.TMDBID, providerMediaType(id.Type), season, episode, true)

	// The run registry is keyed on the provider client's own cache key, so a run
	// and the cache entry it produces share one identity: a title whose cache
	// entry is live has no run, and a title whose run is live has no cache entry
	// yet, so there is exactly one source of truth at any moment.
	key := h.Providers.CacheKey(req)

	run, joined := h.joinStreamRun(r.Context(), key, req)

	sub, err := h.subscribeStream(run, joined)
	if err != nil {
		// Too many tabs on one title. A real status, because the head is not written
		// yet: the client can tell this from "no sources" and retry later.
		writeStreamRejection(w, http.StatusTooManyRequests, httputil.CodeTooManySourceRequests, "Bu başlık için çok fazla açık kaynak isteği var")
		return
	}
	defer h.unsubscribeStream(run, sub)

	// --- the head is committed from here on ---
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	// The events carry live provider URLs behind the source ids, and an id minted
	// from a cached URL stops working after the TTL. A cached stream would be a
	// list of links that fail at playback with nothing to explain it.
	w.Header().Set("Cache-Control", "no-store")
	// Belt and braces with nginx's `proxy_buffering off`.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	if err := rc.Flush(); err != nil {
		// A buffered NDJSON stream is a frozen stream as far as the viewer is
		// concerned, and the operator would have no signal. But the head is already
		// committed, so this cannot become a 500 response — the status line went out
		// with WriteHeader. Log it as the operator signal it is, and close: a client
		// that reads `ready` and then nothing is better than one waiting silently.
		slog.Error("sources stream cannot flush; the response writer does not support it", "err", err)
		return
	}

	usageMap := h.GetProviderUsageMap(r.Context())
	enc := json.NewEncoder(w)
	write := func(event streamEventOut) bool {
		if event.T == "source" && event.Source != nil && len(usageMap) > 0 {
			if u, ok := usageMap[event.Source.Provider]; ok && (u.BytesStreamed+u.BytesDownloaded) > 0 {
				cp := *event.Source
				cp.UsageBytes = u.BytesStreamed + u.BytesDownloaded
				event.Source = &cp
			}
		}
		if err := enc.Encode(event); err != nil {
			// The client went away mid-line. Not an error worth a log line at warn:
			// a closed tab is the common case.
			return false
		}
		// Flush per line. This is the whole point of the route; without it net/http
		// buffers 4 KiB and every event arrives at once.
		if err := rc.Flush(); err != nil {
			return false
		}
		return true
	}

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	// r.Context() is the SUBSCRIBER's, not the run's: a tab closing must stop this
	// loop without touching the run.
	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-sub:
			if !ok {
				// The run finished and closed the channel. `done` was pushed before
				// finish(), so it is either the last thing written or still buffered
				// here — but a subscriber whose own write was slow can see the close
				// arrive while `done` was the one event the non-blocking push dropped
				// (the channel is deep, not infinite). Replaying it from the run's own
				// history is the recovery: without it the reader exits silently and the
				// page stays on "searching" forever, which reads as a hang rather than
				// an answer.
				if last, ok := run.finalEvent(); ok {
					_ = write(last)
				}
				return
			}
			if !write(*event) {
				return
			}
			if event.T == "done" {
				return
			}
		case <-heartbeat.C:
			// Keeps an idle proxy from closing a connection that is merely waiting on
			// a slow provider. 15 s is well under nginx's 180 s read timeout.
			if !write(streamEventOut{T: "hb"}) {
				return
			}
		}
	}
}

// validateEpisodeParams applies the same season/episode rules /sources applies,
// reported through `reject` so this route can answer with a JSON error before it
// streams and the JSON route with its normal error body.
func validateEpisodeParams(w http.ResponseWriter, id catalog.ID, season, episode int, reject rejectFunc) bool {
	if (season > 0) != (episode > 0) {
		reject(w, http.StatusBadRequest, httputil.CodeEpisodePairRequired, "season ve episode birlikte verilmelidir")
		return false
	}
	if season > 0 && id.Type == catalog.TypeMovie {
		reject(w, http.StatusBadRequest, httputil.CodeMovieEpisodeForbidden, "Bir film için season/episode verilemez")
		return false
	}
	return true
}

// rejectFunc writes a pre-stream JSON error. It is the same signature as
// httputil.ErrorCode.
type rejectFunc func(http.ResponseWriter, int, string, string)

// --- the run registry ---

// streamReplayWindow is how long a FINISHED run stays joinable.
//
// It exists because a finished run is not the cache, and letting one stand in for it
// forever is a bug that was measured: a live `curl -sN` through nginx returned in
// 11 ms and printed `"cached":false, "elapsed_ms":21165` — the replay's `done`, not
// the cache's. For that second's worth of request the flag was a lie, and worse, the
// cache branch in newStreamRun was unreachable in a process that had ever served the
// title, so the Requirement 7 gate could not be demonstrated at all.
//
// Inside the window the run still answers, which is what spares a reload a second
// fan-out; its history is the only record of the arrival ORDER the panel was built
// on, and re-deriving rows from the cache would re-sort them. Outside it the run is
// dropped and the client's cache answers, from one place, with cached:true.
// Both paths report the same thing about the only question a viewer has.
const streamReplayWindow = 10 * time.Second

// joinStreamRun returns the run a subscriber should read, creating or joining one.
//
// Rules, in the order they apply:
//
//   - a live run for this key is joined (progressive answer already in flight);
//   - a run that finished less than streamReplayWindow ago and did not overflow its
//     history is replayed, so the tab that caused it can read it again;
//   - a live cache entry produces a run that replays rows and one `done` with
//     cached:true — the Requirement 7 path, served in microseconds;
//   - otherwise a new detached run starts.
//
// Anything finished and older is dropped, so the cache — not this map — is what
// answers a later visit.
func (h *Handler) joinStreamRun(parent context.Context, key string, req provider.StreamRequest) (*streamRun, bool) {
	h.streamRunsMu.Lock()
	defer h.streamRunsMu.Unlock()
	if h.streamRuns == nil {
		h.streamRuns = make(map[string]*streamRun)
	}

	if existing, ok := h.streamRuns[key]; ok {
		if joinable(existing) {
			return existing, true
		}
		// A finished run past its replay window, or one whose history cannot be
		// replayed. Its entry is replaced below; the run itself is closed and
		// collected.
		delete(h.streamRuns, key)
	}

	run := h.newStreamRun(key, req, parent)
	h.streamRuns[key] = run

	// Reap any run that has been done for a while but never collected (its last
	// subscriber has not left yet). Bounded so the map cannot grow with the number
	// of titles ever viewed.
	if len(h.streamRuns) > cacheMaxRuns {
		h.reapStreamRunsLocked()
	}
	return run, false
}

// reapStreamRunsLocked drops finished runs. Called with h.streamRunsMu held.
func (h *Handler) reapStreamRunsLocked() {
	for key, run := range h.streamRuns {
		run.mu.Lock()
		reap := run.done && len(run.subs) == 0
		run.mu.Unlock()
		if reap {
			delete(h.streamRuns, key)
		}
	}
}

// newStreamRun starts the run and returns it with its first event already
// buffered where one can be.
func (h *Handler) newStreamRun(key string, req provider.StreamRequest, parent context.Context) *streamRun {
	// Detached from the subscriber, with its own budget. A run must survive the tab
	// that started it: the answer is cached for the next viewer either way, and
	// cancelling it on a closed tab would throw away work the viewer already paid
	// for. The cost is real and is recorded in the brief — a title nobody stays to
	// watch still costs one fan-out.
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(parent), h.streamBudget())

	run := &streamRun{
		key:        key,
		ctx:        runCtx,
		cancel:     cancel,
		candidates: make(map[string]provider.Candidate),
		subs:       make(map[int]chan *streamEventOut),
	}

	// A live cache entry answers this whole request from one replayed `done`. It is
	// the same answer /sources would give, minus the rows: the viewer has them
	// already, or is about to have them from the run that wrote the entry.
	if result, ok := h.Providers.CachedSources(req); ok {
		run.push(streamEventOut{T: "ready", Total: len(result.Sources)})
		for _, source := range result.Sources {
			run.push(streamEventOut{T: "source", Provider: source.Provider, Source: &source})
		}
		run.push(streamEventOut{
			T: "done", Count: len(result.Sources), Partial: result.Partial,
			Cached: true, ElapsedMS: 0,
		})
		run.finish()
		run.cancel()
		return run
	}

	go h.driveStreamRun(run, req)
	return run
}

// driveStreamRun reads the sidecar's stream and fans it out to subscribers.
func (h *Handler) driveStreamRun(run *streamRun, req provider.StreamRequest) {
	defer run.finish()
	defer run.cancel()

	started := time.Now()
	succeeded := false
	// final is the terminal event, held back until the answer is stored: a viewer who
	// has read `done` may come straight back, and must find the cache already warm.
	var final streamEventOut
	// emitted counts the source rows this relay actually forwarded. The `done` event's
	// counts are derived from THIS, not from the sidecar's numbers and not from the
	// collected result: the client may have refused a candidate at the URL or header
	// gate, and the viewer must be told how many rows it received.
	emitted := 0
	emittedProviders := make(map[string]struct{})
	providerOutcomes := make(map[string]manifests.ProviderOutcome)
	starts := make(map[string]int)

	emit := func(event provider.StreamEvent) error {
		out, keep := streamEventFor(event)
		if !keep {
			return nil
		}
		recordSettlement(event, started, starts, providerOutcomes)
		if event.T == "source" {
			emitted++
			emittedProviders[event.Provider] = struct{}{}

			if event.Candidate != nil {
				run.recordCandidate(*event.Candidate)
			}
		}
		if event.T == "done" {
			// `cached` is forced FALSE here, and this is the only place a driven run can
			// set it. That is not a forwarded wire value: the sidecar's own is always
			// false too, but for a different reason — it has no per-title cache and never
			// sees a second request. The two happen to agree, and forcing it here is what
			// keeps them agreeing if the sidecar ever grows a cache of its own: a run that
			// reached this line by definition performed the fan-out, so it is not cached.
			//
			// The `cached:true` a viewer's second visit proves comes from the OTHER
			// branch — newStreamRun replays a live cache entry and never starts a
			// goroutine at all. Putting a cache-check here instead would be a second
			// source of truth, and (measured) unreachable state: a cache hit returns
			// before this function runs.
			out.Cached = false
			out.ElapsedMS = time.Since(started).Milliseconds()
			out.Count = emitted
			out.ProvidersWithSources = len(emittedProviders)
			final = out
			succeeded = true
			return nil
		}
		run.push(out)
		return nil
	}

	collected, err := h.Providers.StreamsStream(run.ctx, req, emit)
	if err != nil {
		// The status line went out long ago, so this cannot be a 500 response. It is
		// reported as a terminal event with a fixed string: the client's `finally`
		// depends on `done`, and the error's own text can name internal hosts.
		slog.Warn("sources stream failed", "key", run.key, "err", err)
		// The failure is still the answer the player needs, so the partial result
		// (none, on this path) is cached under the same rule: only a complete answer
		// is worth an hour. A failed run writes nothing.
		run.push(streamEventOut{
			T: "done", Partial: true, CutOff: "error",
			Cached: false, ElapsedMS: time.Since(started).Milliseconds(),
		})
		return
	}

	// Write the answer to the same store Sources reads. This is the line that makes
	// the second viewer free AND the click instant: /api/stream/play resolves
	// through that cache, so without it the player would go cold while the list on
	// screen is warm. The provider client owns the TTL and the truncated rule.
	if !succeeded {
		// The sidecar's stream ended without the terminal event AND StreamsStream
		// reported no error: an empty body. Treat it as a failed run rather than
		// caching an empty list, which would show "no sources" for an hour.
		slog.Warn("sources stream produced no done event", "key", run.key)
		run.push(streamEventOut{
			T: "done", Partial: true, CutOff: "error",
			Cached: false, ElapsedMS: time.Since(started).Milliseconds(),
		})
		return
	}
	stored := h.Providers.StoreStreamResult(req, collected)
	// The client's answer, not an assumption: it declines a cut-off answer, and a run
	// that believed it had cached something it had not would mark the next reader's
	// `cached:true` over a fan-out that still has to happen.
	run.mu.Lock()
	run.cached = stored
	run.mu.Unlock()
	run.push(final)

	if h.Manifests != nil && len(providerOutcomes) > 0 {
		statCtx, statCancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := h.Manifests.RecordProviderOutcomes(statCtx, req.MediaType, providerOutcomes); err != nil {
			slog.Debug("sources stream: record provider outcomes failed", "err", err)
		}
		statCancel()
	}
}

// recordCandidate keeps a server-side copy of each streamed candidate on the
// run so clicking Play while the stream is still running (or after a budget
// cut-off) resolves immediately without triggering a redundant /streams fan-out.
func (run *streamRun) recordCandidate(c provider.Candidate) {
	id := provider.SourceID(c)
	cloned := c
	if len(c.Headers) > 0 {
		cloned.Headers = make(map[string]string, len(c.Headers))
		for k, v := range c.Headers {
			cloned.Headers[k] = v
		}
	}
	run.mu.Lock()
	if run.candidates == nil {
		run.candidates = make(map[string]provider.Candidate)
	}
	run.candidates[id] = cloned
	run.mu.Unlock()
}

// findStreamCandidate looks up a candidate emitted by an active or recently
// finished streamRun for the same request key.
func (h *Handler) findStreamCandidate(key, sourceID string) (provider.Candidate, bool) {
	h.streamRunsMu.Lock()
	run := h.streamRuns[key]
	h.streamRunsMu.Unlock()
	if run == nil {
		return provider.Candidate{}, false
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	// Live runs are always fresh; finished runs stay valid for playback up to 15m.
	if run.done && time.Since(run.finishedAt) > 15*time.Minute {
		return provider.Candidate{}, false
	}
	c, ok := run.candidates[sourceID]
	if !ok {
		return provider.Candidate{}, false
	}
	cloned := c
	if len(c.Headers) > 0 {
		cloned.Headers = make(map[string]string, len(c.Headers))
		for k, v := range c.Headers {
			cloned.Headers[k] = v
		}
	}
	return cloned, true
}

// streamEventFor converts a provider event into the outbound shape.
//
// keep is false for events that are not for the browser. The conversion is
// field-by-field and never a struct copy: that is what keeps Candidate.URL and
// Candidate.Headers from ever being marshalled here.
func streamEventFor(event provider.StreamEvent) (streamEventOut, bool) {
	switch event.T {
	case "ready":
		providers := make([]streamProviderOut, 0, len(event.Providers))
		for _, p := range event.Providers {
			providers = append(providers, streamProviderOut{Key: p.Key, Display: p.Display})
		}
		return streamEventOut{
			T: "ready", RequestID: event.RequestID, Providers: providers,
			Total: event.Total, BudgetMS: int64(event.BudgetMS),
		}, true

	case "started":
		return streamEventOut{T: "started", Provider: event.Provider, AtMS: event.AtMS}, true
	case "empty":
		return streamEventOut{T: "empty", Provider: event.Provider, AtMS: event.AtMS}, true
	case "failed":
		return streamEventOut{T: "failed", Provider: event.Provider, Error: event.Error, Code: streamFailureCode(event.Error), AtMS: event.AtMS}, true
	case "skipped":
		return streamEventOut{T: "skipped", Provider: event.Provider, Reason: event.Reason}, true

	case "source":
		if event.Candidate == nil {
			// Unreachable from StreamsStream, which only sets T to "source" with a
			// candidate attached. Dropping it rather than emitting an empty row: a
			// source line with no id is a row the player cannot use.
			return streamEventOut{}, false
		}
		c := event.Candidate
		source := provider.NewSource(*c)
		return streamEventOut{T: "source", Provider: c.Provider, Source: &source}, true

	case "done":
		return streamEventOut{
			T: "done", Count: event.Count, ProvidersWithSources: event.ProvidersWithSources,
			Partial: event.Partial, CutOff: event.CutOff,
			Cached: event.Cached, ElapsedMS: int64(event.ElapsedMS),
		}, true
	}
	return streamEventOut{}, false
}

// push appends one event to the history and delivers it to every subscriber.
func (run *streamRun) push(event streamEventOut) {
	run.mu.Lock()
	defer run.mu.Unlock()
	if run.done {
		return
	}
	if len(run.events) >= maxReplayEvents && event.T != "done" {
		// The history is full. Marking overflow means no new subscriber can be
		// replayed from here (joinStreamRun starts a fresh run instead) while the
		// subscribers already attached keep receiving everything.
		run.overflow = true
	} else if event.T != "done" || !run.overflow {
		run.events = append(run.events, &event)
	}
	for _, ch := range run.subs {
		// Buffered and non-blocking: a subscriber that has stopped reading (a
		// half-closed socket) must not stall the run for everyone else. Dropping a
		// line for that subscriber is the lesser harm, and its own request will end
		// when the write fails.
		select {
		case ch <- &event:
		default:
		}
	}
}

// finalEvent returns the run's terminal `done` event, for a subscriber whose channel
// closed without it.
//
// Only a finished run has one, and only a non-overflowing one still holds it in its
// history: push() refuses to append `done` once the history has overflowed, because a
// replay from that point would be a replay of an incomplete list. A subscriber in that
// state gets no terminal event and its request ends — which is what an overflowing run
// already means for a late joiner.
func (run *streamRun) finalEvent() (streamEventOut, bool) {
	run.mu.Lock()
	defer run.mu.Unlock()
	if !run.done || run.overflow {
		return streamEventOut{}, false
	}
	for i := len(run.events) - 1; i >= 0; i-- {
		if run.events[i].T == "done" {
			return *run.events[i], true
		}
	}
	return streamEventOut{}, false
}

// finish closes every subscriber channel exactly once.
func (run *streamRun) finish() {
	run.mu.Lock()
	defer run.mu.Unlock()
	if run.done {
		return
	}
	run.done = true
	run.finishedAt = time.Now()
	for id, ch := range run.subs {
		close(ch)
		delete(run.subs, id)
	}
}

// joinable reports whether a later request may read this run's history.
//
// A live run always may: that is the singleflight. A finished one may only inside
// the replay window, and only if nothing was dropped from its history — a join that
// starts mid-stream would render rows that never resolve.
func joinable(run *streamRun) bool {
	run.mu.Lock()
	defer run.mu.Unlock()
	if !run.done {
		return true
	}
	if run.overflow {
		return false
	}
	return time.Since(run.finishedAt) < streamReplayWindow
}

// subscribeStream attaches a reader and replays the history into it.
//
// The replay and the live subscription happen under one lock, so an event emitted
// between them cannot be missed or delivered twice.
func (h *Handler) subscribeStream(run *streamRun, joined bool) (chan *streamEventOut, error) {
	run.mu.Lock()
	defer run.mu.Unlock()
	if len(run.subs) >= maxStreamSubscribers {
		return nil, errTooManySubscribers
	}
	// Live readers queue pointers to immutable events, retaining burst capacity.
	// A complete history can contain maxReplayEvents rows PLUS the terminal row.
	capacity := len(run.events)
	if !run.done {
		capacity = max(capacity, maxReplayEvents+1)
	}
	ch := make(chan *streamEventOut, capacity)
	for _, event := range run.events {
		if joined && event.T == "done" && run.cached {
			// This reader joined a run someone else started, after its terminal event,
			// and the answer is in the cache. The reader that started the run is never
			// told cached:true, however fast the run finished before it subscribed. It ran no fan-out, so the honest flag is
			// cached:true — the same value newStreamRun's cache branch writes.
			//
			// The events themselves are never rewritten: `run.events` is the record
			// of what happened, and a reader that was there when the rows arrived saw
			// cached:false, correctly. Only the copy handed to a LATE reader is
			// adjusted, because only that reader's experience differs.
			copyEvent := *event
			copyEvent.Cached = true
			copyEvent.ElapsedMS = 0
			event = &copyEvent
		}
		ch <- event
	}
	if run.done {
		close(ch)
		return ch, nil
	}
	id := run.nextSub
	run.nextSub++
	run.subs[id] = ch
	return ch, nil
}

// unsubscribeStream removes a reader. It never cancels the run — see the file
// header for why the cost is accepted.
func (h *Handler) unsubscribeStream(run *streamRun, ch chan *streamEventOut) {
	run.mu.Lock()
	defer run.mu.Unlock()
	for id, sub := range run.subs {
		if sub == ch {
			delete(run.subs, id)
			return
		}
	}
}

var errTooManySubscribers = errors.New("too many subscribers for one stream run")

// writeStreamRejection answers a request that arrived before the stream started.
//
// It exists so every pre-stream error on this route goes through ONE function: the
// rule is "a real status with a JSON body, never 200-then-close", and a route with
// three early returns is exactly where a fourth one gets added as a bare
// w.WriteHeader.
func writeStreamRejection(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "error": message})
}

// streamBudget is the run's own deadline.
func (h *Handler) streamBudget() time.Duration {
	if h.Config != nil && h.Config.ProviderStreamBudget > 0 {
		return h.Config.ProviderStreamBudget
	}
	return 120 * time.Second
}

// Only explicit settlements count. A disconnect or a budget cutoff leaves
// skipped and still-running providers without a sample.
func recordSettlement(e provider.StreamEvent, runStarted time.Time, starts map[string]int, outcomes map[string]manifests.ProviderOutcome) {
	key := e.Provider
	if key == "" || outcomes[key].Kind == manifests.OutcomeSource {
		return
	}
	at := int64(e.AtMS)
	var kind manifests.OutcomeKind
	switch e.T {
	case "started":
		starts[key] = e.AtMS
		return
	case "source":
		kind = manifests.OutcomeSource
		if at <= 0 {
			at = time.Since(runStarted).Milliseconds()
		}
	case "empty":
		kind = manifests.OutcomeEmpty
	case "failed":
		switch e.Error {
		case "cut off: budget", "client gone":
			return
		case "timeout":
			kind = manifests.OutcomeTimeout
		default:
			kind = manifests.OutcomeError
		}
	default:
		return
	}
	o := manifests.ProviderOutcome{Kind: kind, LatencyMS: max(0, at-int64(starts[key]))}
	if kind == manifests.OutcomeSource {
		o.FirstSourceMS = o.LatencyMS
	}
	outcomes[key] = o
}

func streamFailureCode(message string) string {
	switch {
	case message == "timeout":
		return httputil.CodeProviderTimeout
	case strings.HasPrefix(message, "cut off:"):
		return httputil.CodeProviderCutOff
	default:
		return httputil.CodeProviderFailed
	}
}
