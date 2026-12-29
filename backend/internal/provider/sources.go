package provider

// sources.go is the client-facing half of the provider client: it turns a
// fan-out answer into the SourcesResult the API renders, orders it so two
// viewers asking the same question see the same list, and resolves an opaque
// source id back to the Candidate the proxy needs.
//
// Everything here works on Candidate, which carries the live URL and the
// provider's headers. Only Source values leave the process (see types.go). The
// ordering below deliberately happens on the server-side list, so the order a
// viewer sees is decided by data the viewer cannot influence.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	// sourcesTTL is how long a COMPLETE fan-out answer may be reused.
	//
	// An hour, which is Requirement 7. It is affordable only because the two
	// callers no longer share one freshness rule — see resolveMaxAge — and because
	// an answer that was cut short does not get it (truncatedTTL).
	//
	// The measurement behind "cache this at all" is unchanged: a fan-out costs
	// seconds to tens of seconds (CONTRACT.md: 4-18 s per provider, 8-43 s for a
	// series episode), so re-running one per render is not an option.
	sourcesTTL = 60 * time.Minute

	// truncatedTTL is how long an answer one of us cut short may be reused.
	//
	// A cut-off answer is stored rather than refused — it is the same sources the
	// viewer just saw, and refusing it makes the next tab pay for a fan-out to
	// learn the same thing minus the provider that timed out. But it is not true
	// for an hour: the provider that missed the budget has answered many times by
	// then, and a list that is short because we stopped is indistinguishable from
	// a title nobody carries. A quarter of an hour is a slightly stale truth; an
	// hour would be a lie.
	truncatedTTL = 15 * time.Minute

	// resolveMaxAge is how old an entry may be and still yield a PLAYABLE URL.
	//
	// Providers sign their URLs per request and the signatures expire well inside
	// the hour a listing is kept for. Listing can afford to be stale: the rows are
	// the same rows. Playback cannot, because a cached URL that has rotted fails as
	// a CDN 403 with nothing explaining it. So the two callers ask the cache two
	// different questions about one entry, which is why cacheEntry carries
	// createdAt and not just expiresAt.
	resolveMaxAge = 15 * time.Minute

	// cacheMaxEntries bounds the sources cache.
	//
	// The key is (tmdb id, media type, season, episode), so the working set is
	// "titles somebody is looking at right now". A few hundred is several times
	// any realistic instance's worth, and the cap exists so a burst of distinct
	// titles cannot grow the map without limit. The cost of evicting a live
	// entry is one extra fan-out, which is the cheap direction to be wrong in.
	cacheMaxEntries = 256
)

// Sources is the interface a handler codes against.
//
// It is declared here, next to its implementation, so the two cannot drift: a
// signature change to *Client that the handler depends on breaks this
// declaration or the compile-time assertion below.
type Sources interface {
	// Sources fans out and returns the client-facing list: ordered, and with no
	// URL or header anywhere in it.
	Sources(ctx context.Context, req StreamRequest) (SourcesResult, error)
	// Resolve returns the server-side Candidate behind an opaque source id.
	Resolve(ctx context.Context, req StreamRequest, sourceID string) (Candidate, error)

	// StreamsStream runs the same question as a progressive stream, calling emit
	// for each event the sidecar sends, and returns what the stream collected.
	//
	// It is on this interface rather than reached through a *Client so the relay
	// handler codes against behaviour: the fake in the handler tests implements
	// these three methods and no HTTP at all.
	StreamsStream(ctx context.Context, req StreamRequest, emit func(StreamEvent) error) (StreamsResult, error)

	// CacheKey is the identity of a fan-out answer — the same key Sources reads and
	// StreamsStream's run registry joins on. Exporting it is what lets the relay put
	// a run and the cache entry it produces under ONE key instead of two keys that
	// can drift.
	CacheKey(req StreamRequest) string

	// CachedSources returns the client-facing answer for a request whose cache
	// entry is live, without running a fan-out. The streaming relay answers such a
	// request from memory, which is Requirement 7's "second visit is instant".
	CachedSources(req StreamRequest) (SourcesResult, bool)

	// StoreStreamResult writes a completed stream's answer to the same cache
	// Sources reads. Without it the list on screen would be warm while the player
	// resolved cold.
	//
	// It reports whether the answer was actually kept, and that report is load
	// bearing: the relay replays a finished run's history to a late reader, and only
	// a run whose answer reached the cache may tell that reader "cached". A cut-off
	// answer is declined here, so a bool that always said true would make the relay
	// promise an hour of coverage that does not exist.
	StoreStreamResult(req StreamRequest, streams StreamsResult) bool
}

var _ Sources = (*Client)(nil)

// CacheKey is the identity of a fan-out answer; see cacheKey.
//
// It is exported for one caller — the streaming relay's run registry — because a
// run and the cache entry it writes must be keyed identically. A second key
// function in the handler would be a second definition of "the same question", and
// two tabs on one title would then start two fan-outs, which is the exact cost this
// phase exists to remove.
func (c *Client) CacheKey(req StreamRequest) string { return cacheKey(req) }

// CachedSources returns the client-facing view of a live cache entry.
//
// A filtered request reports false: streamsCached documents why a filtered request
// never reads the cache, and answering one from a general entry would hand back
// providers the caller excluded.
func (c *Client) CachedSources(req StreamRequest) (SourcesResult, bool) {
	if len(req.Filter) > 0 {
		return SourcesResult{}, false
	}
	entry, ok := c.lookup(req, sourcesTTL)
	if !ok {
		return SourcesResult{}, false
	}
	return buildSourcesResult(cloneStreamsResult(entry.streams)), true
}

// CacheGeneration returns the current clear generation so in-flight scans can
// guard cache stores and singleflight keys against concurrent ClearCache calls.
func (c *Client) CacheGeneration() uint64 {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	return c.cacheGen
}

// ClearCache drops every cached fan-out answer and advances the cache generation
// so manifest or provider changes take effect on the next source lookup and
// pre-clear in-flight requests cannot repopulate the cache.
func (c *Client) ClearCache() {
	c.cacheMu.Lock()
	c.cacheGen++
	clear(c.cache)
	c.cacheMu.Unlock()
}

// StoreStreamResult caches a completed stream.
//
// The truncated rule is the same one fanOutOnce applies, and it is the reason this
// is a method rather than a field write at the call site: a stream the sidecar cut
// off, or one that ended without its terminal event, is a shortened list. Caching it
// as complete is what turns one slow fan-out into an hour of "these are all the
// sources" once the TTL is raised.
func (c *Client) StoreStreamResult(req StreamRequest, streams StreamsResult) bool {
	if streams.truncated {
		return false
	}
	c.store(req, cloneStreamsResult(streams))
	return true
}

// StoreStreamResultForGeneration atomically caches a completed stream only if
// ClearCache has not run since gen was captured.
func (c *Client) StoreStreamResultForGeneration(gen uint64, req StreamRequest, streams StreamsResult) bool {
	if streams.truncated {
		return false
	}
	return c.storeIfGen(gen, req, cloneStreamsResult(streams))
}

// Sources resolves a title or episode and returns the client-facing view.
//
// A partial answer is not an error — CONTRACT.md is explicit that `partial` is
// the documented success path — so the only errors that escape here are the ones
// that stopped the fan-out running at all (an unreachable sidecar, a request the
// sidecar rejected). Those deserve a visible failure; one slow bundle does not.
func (c *Client) Sources(ctx context.Context, req StreamRequest) (SourcesResult, error) {
	streams, err := c.streamsCached(ctx, req, sourcesTTL)
	if err != nil {
		return SourcesResult{}, err
	}
	return buildSourcesResult(streams), nil
}

// NewSourcesResult is buildSourcesResult for a caller that ran its own question
// (the live-TV route asks one bundle directly rather than through the fan-out), so
// that its answer is mapped, ordered and scrubbed by the same code as a title's.
func NewSourcesResult(streams StreamsResult) SourcesResult { return buildSourcesResult(streams) }

// buildSourcesResult maps candidates into the client-facing view and orders
// them.
//
// Missing names every provider that failed, including one that failed only
// because this client refused its candidate: the viewer's question is "which of
// these did not answer", and a provider whose answer was unusable did not answer
// usefully.
func buildSourcesResult(streams StreamsResult) SourcesResult {
	sources := make([]Source, 0, len(streams.Candidates))
	for _, candidate := range streams.Candidates {
		sources = append(sources, NewSource(candidate))
	}
	sortSources(sources)

	// Never nil: the frontend reads .length, and a null list would be a TypeError
	// rather than an empty shelf.
	missing := make([]string, 0, len(streams.Failed))
	seen := make(map[string]bool, len(streams.Failed))
	for _, failure := range streams.Failed {
		name := failure.Provider
		if name == "" || seen[name] {
			// Two failures can name the same provider: a bundle that answered one
			// usable and one unusable candidate produces exactly that, and the UI
			// renders a list of names. One entry per provider is what it wants.
			continue
		}
		if name == sidecarFailureProvider {
			// A Failure this client raised about the exchange itself (a cut-off
			// deadline), not about a provider. It belongs in the log and in
			// `Partial`, but not in Missing: the frontend renders those names as
			// providers, and there is no provider called "sidecar". Leaving it in
			// shows the viewer a phantom site in the "could not be reached" list.
			continue
		}
		seen[name] = true
		missing = append(missing, name)
	}
	sort.Strings(missing)

	return SourcesResult{
		Sources: sources,
		// Derived, never copied from the wire: CONTRACT.md defines `partial` as
		// exactly "failed is non-empty", so deriving it leaves one source of truth
		// instead of two that can disagree. A client-side rejection counts too,
		// because from the viewer's side a refused candidate is the same event.
		Partial: len(streams.Failed) > 0,
		Missing: missing,
	}
}

// sortSources orders the list so it is stable across calls.
//
// The order answers "which should the player try first?", and the answer must
// not depend on which provider happened to answer first: the fan-out completes
// in pool order, but a retry, a cache hit and a different concurrency window all
// reorder arrival. Three keys, in this order:
//
//  1. HLS before MP4. HLS is the only format that carries adaptive bitrates, and
//     the player already drives it; MP4 is the fallback for providers that only
//     serve one file.
//  2. Quality descending, from the leading number ("1080p" → 1080). An
//     unparseable or empty quality sorts last, because "auto" is a promise the
//     provider did not make and must never outrank a measured 1080p.
//  3. Provider name, then source id. Two candidates can share a quality; without
//     a final tiebreak their order would fall back to arrival timing, which is
//     the instability this function exists to remove. The id is the last key
//     because two candidates from one provider at one quality are still two
//     different streams.
func sortSources(sources []Source) {
	sort.SliceStable(sources, func(i, j int) bool {
		a, b := sources[i], sources[j]
		if fa, fb := formatRank(a.Format), formatRank(b.Format); fa != fb {
			return fa < fb
		}
		if qa, qb := qualityRank(a.Quality), qualityRank(b.Quality); qa != qb {
			return qa > qb
		}
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		return a.ID < b.ID
	})
}

// formatRank orders formats for presentation: HLS first, MP4 second, anything
// else last — a format this build does not know is not one to lead with.
func formatRank(f Format) int {
	switch f {
	case FormatHLS:
		return 0
	case FormatMP4:
		return 1
	default:
		return 2
	}
}

// qualityRank ranks a quality label by pixel height.
//
// Two shapes have to be understood: some providers emit the literal labels
// "4K UHD" and "2K QHD", whose leading character is not a digit at all. A
// leading-digit scan alone therefore ranked 4K as 4 and 2K as 2 — below 1080p and
// even 480p — so the best available stream sorted last and the player led with
// the worst one. Live-verified on TMDB 85937.
//
// The suffixes are mapped before the digit scan because "4K" is a width class,
// not a height: 4K is 2160 lines and 2K is 1440, which is where they belong in a
// ranking that is otherwise by height. The sidecar normalises a bare "1080" to
// "1080p" (sidecar/src/normalize.js), so the digit path has one shape to expect,
// but a bundle can still emit anything; the scan stops at the first non-digit, so
// "1080p", "1080" and "1080p60" all read as 1080. A value with no leading number
// and no known suffix ranks -1, below every measured quality.
func qualityRank(quality string) int {
	quality = strings.TrimSpace(quality)

	// Case-insensitive substring test, not a prefix test: the labels arrive as
	// "4K UHD" and "2K QHD" but also as bare "4k"/"2160p"-style variants, and a
	// prefix-only rule would miss "UHD 4K".
	lower := strings.ToLower(quality)
	if strings.Contains(lower, "4k") || strings.Contains(lower, "uhd") {
		return 2160
	}
	if strings.Contains(lower, "2k") || strings.Contains(lower, "qhd") {
		return 1440
	}

	end := 0
	for end < len(quality) && quality[end] >= '0' && quality[end] <= '9' {
		end++
	}
	if end == 0 {
		return -1
	}
	n := 0
	for i := 0; i < end; i++ {
		n = n*10 + int(quality[i]-'0')
		// A quality is a height, not an arbitrary number. Refusing to grow past
		// six digits keeps a hostile "999999999…" from overflowing int into a
		// negative rank that would sort nonsense above a real 1080p.
		if n > 999999 {
			return 999999
		}
	}
	// A leading WxH dimension (e.g. "1918×802" or "1280x536") gives width first;
	// map width/height to its canonical tier height so widescreen crops do not
	// outrank standard 1080p/1440p labels.
	if rank, ok := trailingDimensionRank(n, quality[end:]); ok {
		return rank
	}
	return n
}

func trailingDimensionRank(width int, rest string) (int, bool) {
	rest = strings.TrimSpace(rest)
	var after string
	switch {
	case strings.HasPrefix(rest, "x"), strings.HasPrefix(rest, "X"):
		after = rest[1:]
	case strings.HasPrefix(rest, "×"):
		after = strings.TrimPrefix(rest, "×")
	default:
		return 0, false
	}
	after = strings.TrimSpace(after)
	end := 0
	for end < len(after) && after[end] >= '0' && after[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	height := 0
	for i := 0; i < end; i++ {
		height = height*10 + int(after[i]-'0')
		if height > 999999 {
			height = 999999
			break
		}
	}
	if width < 200 || height < 140 {
		return 0, false
	}
	switch {
	case width >= 3600 || height >= 2000:
		return 2160, true
	case width >= 2400 || height >= 1400:
		return 1440, true
	case width >= 1700 || height >= 1000:
		return 1080, true
	case width >= 1150 || height >= 680:
		return 720, true
	case width >= 700 || height >= 460:
		return 480, true
	default:
		return 360, true
	}
}

// Resolve returns the Candidate behind an opaque source id.
//
// Prefer a fresh cached result, then the named provider. A general scan can
// stop early before it ever reaches the provider the viewer selected.
func (c *Client) Resolve(ctx context.Context, req StreamRequest, sourceID string) (Candidate, error) {
	if strings.TrimSpace(sourceID) == "" {
		return Candidate{}, ErrSourceGone
	}
	if cached, ok := c.cachedStreams(req, resolveMaxAge); ok && !req.Fresh {
		if found, err := resolveCandidate(cached.Candidates, sourceID); err != ErrSourceGone {
			return found, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Candidate{}, err
	}
	if target := resolveTargetProvider(req.Order, req.Exclude, sourceID); len(req.Filter) == 0 && target != "" {
		result, err := c.targetedStreams(ctx, req, target)
		if err == nil {
			if found, matchErr := resolveCandidate(result.Candidates, sourceID); matchErr != ErrSourceGone {
				return found, matchErr
			}
		}
		if err := ctx.Err(); err != nil {
			return Candidate{}, err
		}
		if req.Fresh { // the listing below may be the cached one that failed
			if err != nil {
				return Candidate{}, err
			}
			return Candidate{}, ErrSourceGone
		}
	}
	result, err := c.streamsCached(ctx, req, resolveMaxAge)
	if err != nil {
		return Candidate{}, err
	}
	return resolveCandidate(result.Candidates, sourceID)
}

// Concurrent clicks share the same provider refresh without ever writing
// a filtered answer to the listing cache. Leave half the play budget for fallback.
func (c *Client) targetedStreams(ctx context.Context, req StreamRequest, target string) (StreamsResult, error) {
	req.Filter = []string{target}
	req.Order = nil
	req.Exclude = nil
	req.Cap = 0
	gen := c.CacheGeneration()
	key := "target|" + strconv.FormatUint(gen, 10) + "|" + cacheKey(req) + "|" + req.IMDbID + "|" + target
	ch := c.flight.DoChan(key, func() (any, error) {
		targeted, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		return c.Streams(targeted, req)
	})
	return waitForStreams(ctx, ch)
}

func resolveCandidate(candidates []Candidate, sourceID string) (Candidate, error) {
	for _, candidate := range candidates {
		if SourceID(candidate) == sourceID {
			return cloneCandidate(candidate), nil
		}
	}
	// Signed URLs can rotate. Only a unique identity is safe to play.
	matches := matchingByIdentity(candidates, sourceID)
	switch len(matches) {
	case 0:
		return Candidate{}, ErrSourceGone
	case 1:
		return cloneCandidate(matches[0]), nil
	default:
		return Candidate{}, ErrSourceAmbiguous
	}
}

func resolveTargetProvider(order, exclude []string, sourceID string) string {
	parts := strings.SplitN(sourceID, ":", 3)
	if len(parts) != 3 || parts[0] == "" {
		return ""
	}
	want := parts[0]
	for _, key := range order {
		if idSegment(key) == want {
			return key
		}
	}
	for _, key := range exclude {
		if idSegment(key) == want {
			return key
		}
	}
	return want
}

func cloneCandidate(c Candidate) Candidate {
	out := c
	if len(c.Headers) > 0 {
		out.Headers = make(map[string]string, len(c.Headers))
		for k, v := range c.Headers {
			out.Headers[k] = v
		}
	}
	return out
}

// matchingByIdentity returns the candidates an id could still refer to after its
// URL was re-signed, or nil when the id decides nothing.
//
// The id is `provider:quality:<16 hex of sha256(url)>` (SourceID). Only the first
// two segments are legible: the digest is over the whole URL, so neither the path
// nor anything else about the URL can be recovered from it, and a re-signed URL
// shares no digest prefix with the old one. Provider and quality are therefore the
// entire signature-insensitive identity available here.
//
// That makes the match strict rather than fuzzy: an id resolves only when exactly
// ONE candidate in the fresh fan-out carries its provider and quality. Two or more
// means the id no longer names a single stream — the provider offers several
// streams at that quality — so the caller gets ErrSourceAmbiguous rather than a
// guess. Zero matches is ErrSourceGone. The single-match case is the common one for
// the measured provider (one stream per quality); this is a narrowing of the
// failure, not a guarantee.
func matchingByIdentity(candidates []Candidate, sourceID string) []Candidate {
	parts := strings.SplitN(sourceID, ":", 3)
	if len(parts) != 3 {
		return nil
	}
	wantProvider, wantQuality := parts[0], parts[1]

	var matches []Candidate
	for _, candidate := range candidates {
		quality := candidate.Quality
		if quality == "" {
			quality = "auto"
		}
		provider := idSegment(candidate.Provider)
		if provider == "" {
			provider = "unknown"
		}
		// Compared in the id's own spelling, so a provider renamed by idSegment
		// ("super flix" → "super-flix") still matches the segment it produced.
		if provider != wantProvider || idSegment(quality) != wantQuality {
			continue
		}
		matches = append(matches, candidate)
	}
	return matches
}

// cachedStreams performs no I/O and never serves a filtered request.
func (c *Client) cachedStreams(req StreamRequest, maxAge time.Duration) (StreamsResult, bool) {
	if len(req.Filter) > 0 {
		return StreamsResult{}, false
	}
	entry, ok := c.lookup(req, maxAge)
	if !ok {
		return StreamsResult{}, false
	}
	return cloneStreamsResult(entry.streams), true
}

// streamsCached returns the server-side fan-out answer, from the cache when it
// is live and from a fresh fan-out otherwise.
//
// The cache stores the server-side StreamsResult rather than the SourcesResult,
// because both public views are built from it: Sources needs the provider,
// quality and format, while Resolve needs the URL and headers, and a second cache
// for the second view would be two answers to one question that can disagree.
func (c *Client) streamsCached(ctx context.Context, req StreamRequest, maxAge time.Duration) (StreamsResult, error) {
	// A provider-filtered request bypasses the cache in both directions, and that
	// is what makes cacheKey's omission of the allow-list safe. The key is shared
	// by filtered and unfiltered requests, so an entry can only be reused safely
	// if it is always an unfiltered answer:
	//
	//   - serving a cached unfiltered answer to a narrower request would return
	//     providers the caller explicitly did not ask for, and
	//   - serving a cached filtered answer to a wider request would return an
	//     incomplete list that looks complete — the worse of the two, because
	//     nothing in the response says anything is missing.
	//
	// Filtering is the uncommon path (a debugging or single-provider retry, not the
	// normal listing), so paying a fan-out for it costs nothing that matters.
	//
	// useCache depends on Filter ONLY, and that is the whole reason Order and Cap
	// exist as separate fields. Before the split this read
	// `len(req.Providers) == 0`; once Go started sending its own ordered pool on
	// every request, that would have made every request "filtered" and the cache
	// would never hit again. Order/Cap are preferences, not exclusions, so they
	// live in the key (see cacheKey) and leave the cache intact.
	useCache := len(req.Filter) == 0

	if cached, ok := c.cachedStreams(req, maxAge); ok {
		return cached, nil
	}

	streams, err := c.fanOutOnce(ctx, req, useCache, maxAge)
	if err != nil {
		return StreamsResult{}, err
	}
	return cloneStreamsResult(streams), nil
}

// fanOutOnce runs the fan-out with concurrent misses for one title collapsed onto
// a single upstream request, and caches the answer when it may.
//
// Without the collapsing, N viewers opening the same title on a cold cache each
// start their own fan-out: one popular film becomes a dozen third-party requests
// per viewer, at the providers' expense and against their rate limits, to produce
// one identical answer. The catalogue client has collapsed its misses since the
// refactor (internal/catalog/cache.go, fetcher.get); this is the same rule for the
// far more expensive call.
//
// The flight is detached from the caller's context and given its own bound, for
// the same reason the catalogue's is: one tab navigating away must not abort the
// fan-out the other waiters are still waiting for. Individual waiters still bail
// out immediately through their own ctx.
//
// A filtered request does not take part at all — it neither reads the cache nor
// joins a flight for a key whose entry it must not be served from.
func (c *Client) fanOutOnce(ctx context.Context, req StreamRequest, useCache bool, maxAge time.Duration) (StreamsResult, error) {
	if !useCache {
		// Nothing to collapse onto: a filtered answer is not the cached one, and
		// sharing it would hand another caller providers it did not ask for.
		return c.Streams(ctx, req)
	}

	gen := c.CacheGeneration()
	key := strconv.FormatUint(gen, 10) + "|" + cacheKey(req)
	// There is no forceRefresh flag here, and the plan asked for one. It is not
	// needed, and the reason is worth writing down because it looks like it is.
	//
	// The concern was a Resolve joining a flight that a Sources caller started, and
	// being handed back the very stale answer it declined. That cannot happen:
	// singleflight only runs the FIRST caller's closure, but a Sources caller only
	// reaches this point after ITS OWN lookup, with the wider sourcesTTL window,
	// missed. So a flight already in progress for this key was started by a caller
	// who saw no usable entry at all. Its re-check can only hit on an entry a
	// PREVIOUS flight landed in the intervening moments — seconds old, therefore
	// inside resolveMaxAge too. Otherwise it fans out and the joiner gets fresh
	// data either way.
	//
	// So the caller's own maxAge, applied to its own lookup and to the re-check,
	// already carries the whole decision. A per-key flag beside it would be state
	// that can never change an outcome — it survived a mutation that deleted it
	// precisely because nothing observable depends on it. What it WOULD add is a
	// map keyed by title, written by callers that may never see a flight run
	// (a joiner's closure never runs, so nothing consumes what it raised), which
	// is a small leak for no behaviour.
	//
	// The key is NOT split on the two callers, so two concurrent Resolves still
	// share one refresh — splitting it would give each of them a flight and undo
	// the singleflight.
	ch := c.flight.DoChan(key, func() (any, error) {
		// Re-check inside the flight: a previous flight for this key may have
		// landed between the miss above and this goroutine being scheduled.
		//
		// The re-check uses the caller's OWN maxAge. With no age — which is what
		// this line used to do — a 16-minute entry looked live to a Resolve that
		// had just declined it, and the flight handed back the stale URL.
		if entry, ok := c.lookup(req, maxAge); ok {
			return entry.streams, nil
		}

		// Detached from the caller, with NO deadline of its own: Streams applies
		// c.requestDeadline itself, and adding a second one here of the same length
		// made the two race. When the caller's copy won, Streams saw an already-dead
		// caller context and classified a merely slow fan-out as an abandoned
		// request — a 500 for the handler — instead of the partial answer a timeout
		// is by contract. The detach is still what keeps one departing tab from
		// aborting the fan-out the other waiters are waiting for.
		fctx := context.WithoutCancel(ctx)

		streams, err := c.Streams(fctx, req)
		if err != nil {
			return StreamsResult{}, err
		}
		// Stored only if ClearCache has not advanced cacheGen since this flight
		// started; storeIfGen picks the TTL from the result. A cut-off answer is
		// kept for truncatedTTL rather than refused — see that constant and store.
		c.storeIfGen(gen, req, streams)
		return streams, nil
	})

	return waitForStreams(ctx, ch)
}

func waitForStreams(ctx context.Context, ch <-chan singleflight.Result) (StreamsResult, error) {
	select {
	case res := <-ch:
		if res.Err != nil {
			return StreamsResult{}, res.Err
		}
		// Every waiter shares this one value, so each gets the copy the caller
		// builds from it — see the cloneStreamsResult note in streamsCached.
		streams, ok := res.Val.(StreamsResult)
		if !ok {
			// Unreachable without a programming error. An error rather than a panic
			// keeps one bad answer from taking the process down; at worst that key
			// misses the cache and re-fetches on the next call.
			return StreamsResult{}, fmt.Errorf("provider cache: flight returned %T, want StreamsResult", res.Val)
		}
		return streams, nil
	case <-ctx.Done():
		return StreamsResult{}, ctx.Err()
	}
}

// cloneStreamsResult copies the slices and header maps a caller could write to.
func cloneStreamsResult(in StreamsResult) StreamsResult {
	out := in
	out.Candidates = cloneSlice(in.Candidates)
	for i := range out.Candidates {
		out.Candidates[i].Headers = cloneHeaders(out.Candidates[i].Headers)
	}
	out.Failed = cloneSlice(in.Failed)
	return out
}

// lookup returns a cache entry no older than maxAge.
//
// Two misses, treated differently on purpose:
//
//   - past `expiresAt` (the entry's own TTL, set when it was stored) it is dead:
//     removed, so an idle title costs no memory and no sweep goroutine.
//   - fresh enough to keep, but older than the caller's maxAge: a MISS that is not
//     a deletion. A 40-minute-old entry is expired for Resolve and perfectly good
//     for Sources, and deleting it would make the next listing pay for a fan-out
//     it did not need — invisibly, because the cache would simply look colder
//     than it is.
//
// maxAge is a required window, not an optional one: both callers pass a named
// constant (sourcesTTL, resolveMaxAge). An earlier version treated a zero as "as
// fresh as the entry's own TTL allows", which no caller ever passed — and a
// sentinel a caller must remember not to use is a rule that is written down in
// one place and enforced in none.
func (c *Client) lookup(req StreamRequest, maxAge time.Duration) (cacheEntry, bool) {
	key := cacheKey(req)
	now := c.now()

	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	entry, ok := c.cache[key]
	if !ok {
		return cacheEntry{}, false
	}
	if !now.Before(entry.expiresAt) {
		delete(c.cache, key)
		return cacheEntry{}, false
	}
	if now.Sub(entry.createdAt) >= maxAge {
		// Kept. See the doc comment: another caller's window is wider.
		return cacheEntry{}, false
	}
	return entry, true
}

// store writes one fan-out answer under its key, choosing the TTL from the answer.
//
// The truncated decision lives HERE, and only here. It used to live at the call
// site as a refusal (`if !streams.truncated { c.store(…) }`), which meant the next
// caller of store would inherit whichever rule it happened to be given. A short
// TTL is a better answer than a refusal anyway: see truncatedTTL.
func (c *Client) store(req StreamRequest, streams StreamsResult) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	c.storeLocked(req, streams)
}

func (c *Client) storeIfGen(gen uint64, req StreamRequest, streams StreamsResult) bool {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if c.cacheGen != gen {
		return false
	}
	c.storeLocked(req, streams)
	return true
}

func (c *Client) storeLocked(req StreamRequest, streams StreamsResult) {
	key := cacheKey(req)
	ttl := sourcesTTL
	if streams.truncated {
		ttl = truncatedTTL
	}
	now := c.now()
	entry := cacheEntry{streams: streams, createdAt: now, expiresAt: now.Add(ttl)}

	if _, exists := c.cache[key]; !exists && len(c.cache) >= cacheMaxEntries {
		c.evictLocked()
	}
	c.cache[key] = entry
}

// evictLocked drops every expired entry and, if that did not make room, the
// entry closest to expiring. Called with the lock held.
//
// Evicting the nearest-to-expiry entry rather than an arbitrary one keeps the
// freshest answers, which are the ones a viewer is most likely still looking at.
// Go map iteration order is randomised, so "drop the first one seen" would be a
// random eviction and would regularly discard the hottest title.
func (c *Client) evictLocked() {
	if len(c.cache) < cacheMaxEntries {
		return
	}
	now := c.now()
	var oldestKey string
	var oldestExpiry time.Time
	for key, entry := range c.cache {
		if !now.Before(entry.expiresAt) {
			delete(c.cache, key)
			continue
		}
		if oldestKey == "" || entry.expiresAt.Before(oldestExpiry) {
			oldestKey, oldestExpiry = key, entry.expiresAt
		}
	}
	if len(c.cache) >= cacheMaxEntries && oldestKey != "" {
		delete(c.cache, oldestKey)
	}
}

// cacheEntry is one cached fan-out answer plus its absolute expiry.
//
// The expiry is absolute rather than a duration stored beside a write time so a
// read never extends it: a heavily-read title would otherwise stay cached
// forever and keep serving provider URLs that have long since expired.
type cacheEntry struct {
	streams StreamsResult
	// createdAt is when this answer was produced. It is stored, not derived from
	// expiresAt: Sources and Resolve ask for different freshness out of the SAME
	// entry (sourcesTTL and resolveMaxAge), so a single absolute expiry cannot
	// answer both. Deriving age as expiresAt-minus-a-constant would silently pick
	// one of the two callers' constants and be wrong for the other.
	createdAt time.Time
	expiresAt time.Time
}

// cacheKey is the identity of a fan-out answer.
//
// Dynamic uncapped requests canonicalize the pool so discovery and replay
// survive changes in provider scores. Explicit orders retain sequence identity.
// The first four parts are the title. The last two are the server's ORDERING
// preference, and they are part of the key because two requests that will be
// answered by different scans must not share an entry.
//
// The provider allow-list (Filter) is deliberately NOT part of the key. Including
// it would let one title occupy a slot per subset of providers (2^11 for the movie
// pool) to store answers that differ only by a filter the client can apply for
// free. The safety of leaving it out comes from streamsCached: a filtered
// request neither reads nor writes the cache, so every entry under this key is an
// unfiltered answer and no filtered result can ever be mistaken for a complete
// one.
//
// Season and episode are in the key because they are the difference between two
// episodes of one show: dropping them would serve the wrong stream for every
// episode but the first.
//
// The ordering digest is `sha256("Cap:Order[:n]")`, truncated to 16 hex — the same
// length SourceID uses for its URL digest, and for the same reason: long enough
// that a collision is not something to think about, short enough to stay
// readable in a log line.
//
// Three collisions this shape exists to prevent, each of which looks like a
// one-line simplification:
//
//  1. `Order:["a","b"], Cap:0` versus `Order:["a","b"], Cap:10`. The sliced join is
//     identical, so a formula that hashes only the SLICE conflates "an ordering
//     with no cap" with "the first ten of that ordering".
//  2. `Order:[], Cap:10` versus `Order:[], Cap:40`. There is no slice to tell them
//     apart at all — with an empty Order the sliced join is "" whatever Cap is —
//     so Cap has to be inside the hashed string rather than only in the slice.
//  3. `Order:["a","b"], Cap:0` versus `Order:[], Cap:0`. `min(0, 2)` is 0, so a
//     formula that slices by Cap BEFORE checking `Cap > 0` hashes this as an empty
//     ordering — silently making "no preference" and "start with these two"
//     the same request.
//
// Rule 3 also fixes what the two MEAN, which is why the collision matters at all:
// an empty Order says the server has no preference, while a non-empty one is a
// deliberate ranking whose cached answer the unpreferred request must not
// inherit.
//
// A request with neither Order nor Cap therefore keeps today's behaviour — it
// gains a suffix rather than losing one — and cannot collide with a request that
// has either.
func cacheKey(req StreamRequest) string {
	// Season/episode 0 means "not an episode" for every film, so the numbers
	// alone keep films at one slot instead of one per spelling.
	base := strings.Join([]string{
		strconv.Itoa(req.TMDBID),
		req.MediaType,
		strconv.Itoa(req.Season),
		strconv.Itoa(req.Episode),
	}, "|")
	order := req.Order
	if req.DynamicOrder && req.Cap == 0 {
		// Combine active order and quarantined excludes so explore=true,
		// explore=false, and post-outcome quarantine transitions share one
		// cache slot for the same enabled provider pool.
		pool := make([]string, 0, len(order)+len(req.Exclude))
		pool = append(pool, order...)
		pool = append(pool, req.Exclude...)
		sort.Strings(pool)
		order = pool
		base += "|dynamic"
	}
	return base + "|" + orderDigest(order, req.Cap) + "|" + statsVersion
}

// statsVersion is folded into every cache key so that changing how the pool is
// ranked can invalidate the cache without a code-level flush.
//
// It is a constant today, which does not change key identity: P8 adds real
// per-provider stats without needing to migrate or flush anything, because the
// version can then vary and every old entry simply stops being found.
const statsVersion = "v1"

// orderDigest is the hashed ordering component of a cache key. See cacheKey.
func orderDigest(order []string, capacity int) string {
	// prefixLen: Cap bounds the slice only when it is positive. See collision 3.
	prefixLen := len(order)
	if capacity > 0 && capacity < prefixLen {
		prefixLen = capacity
	}
	// Cap is in the hashed string as well as in the slice, which is what
	// separates collisions 1 and 2.
	material := strconv.Itoa(capacity) + ":" + strings.Join(order[:prefixLen], ",")
	sum := sha256.Sum256([]byte(material))
	return hex.EncodeToString(sum[:])[:16]
}

// cloneHeaders copies a header map. A nil map stays nil so an empty header set
// keeps its JSON shape (Candidate.Headers is omitempty).
func cloneHeaders(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// cloneSlice copies a slice while preserving the nil/empty distinction, so an
// empty list stays [] rather than becoming null on the way out of the cache —
// the frontend reads .length, and null there is a TypeError rather than an empty
// shelf.
func cloneSlice[T any](src []T) []T {
	if src == nil {
		return nil
	}
	out := make([]T, len(src))
	copy(out, src)
	return out
}
