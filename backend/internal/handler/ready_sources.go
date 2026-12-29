package handler

import (
	"maps"
	"sync"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/ttlcache"
)

const (
	// How long a candidate may be played without asking the provider again. Provider URLs
	// are signed and expire. A resolved one gets less time because the provider client may
	// have answered from its own 15-minute cache.
	listedSourceTTL   = 15 * time.Minute
	resolvedSourceTTL = 5 * time.Minute
	maxReadySources   = 8192

	// playStartWindow is how long one viewer's requests for one source count as one play.
	// A player sends a new /play for every seek in an MP4.
	playStartWindow = 6 * time.Hour
	maxPlayStarts   = 4096
)

// titleKey is one film or one episode, as the provider client names it.
type titleKey struct {
	tmdbID          int
	mediaType       string
	season, episode int
}

func titleKeyOf(req provider.StreamRequest) titleKey {
	return titleKey{req.TMDBID, req.MediaType, req.Season, req.Episode}
}

func playTitleKey(id catalog.ID, season, episode int) titleKey {
	return titleKey{id.TMDBID, providerMediaType(id.Type), season, episode}
}

type readyKey struct {
	title    titleKey
	sourceID string
}

type readySource struct {
	candidate provider.Candidate
	failed    bool // its upstream refused it: resolve again, and not from a cache
}

type playStart struct {
	userID   int
	source   readyKey
	download bool
}

// readySources remembers the candidates viewers were shown or are playing, so that /play
// can answer without planning a provider request: that takes several queries, and
// possibly a TMDB call, before the first byte.
//
// The zero value is ready to use.
type readySources struct {
	mu      sync.Mutex
	epoch   uint64 // raised by clear
	sources ttlcache.Cache[readyKey, readySource]
	starts  ttlcache.Cache[playStart, struct{}]
}

// begin returns the epoch to pass to put. Read it before asking the providers.
func (r *readySources) begin() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epoch
}

// put stores an answer, unless clear was called since the question was asked: it may come
// from a provider the operator has just disabled.
func (r *readySources) put(epoch uint64, title titleKey, sourceID string, c provider.Candidate, until time.Time) {
	c.Headers = maps.Clone(c.Headers)
	r.mu.Lock()
	defer r.mu.Unlock()
	if epoch == r.epoch {
		r.sources.Put(readyKey{title, sourceID}, readySource{candidate: c}, until, maxReadySources)
	}
}

// get returns a playable candidate. failed reports that the last one was refused.
func (r *readySources) get(title titleKey, sourceID string) (c provider.Candidate, ok, failed bool) {
	source, found := r.sources.Get(readyKey{title, sourceID})
	if !found || source.failed {
		return provider.Candidate{}, false, source.failed
	}
	source.candidate.Headers = maps.Clone(source.candidate.Headers)
	return source.candidate, true, false
}

// fail marks a candidate whose upstream refused it, so that the next /play gets a new link.
func (r *readySources) fail(title titleKey, sourceID string) {
	r.sources.Put(readyKey{title, sourceID}, readySource{failed: true}, time.Now().Add(listedSourceTTL), maxReadySources)
}

// ifEpoch runs fn under the ready lock only if clear() has not advanced the
// generation since epoch was captured.
func (r *readySources) ifEpoch(epoch uint64, fn func() bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if epoch != r.epoch {
		return false
	}
	return fn()
}

// clear drops every candidate, and those still being fetched.
func (r *readySources) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.epoch++
	r.sources.Clear()
}

// ForgetReadySources invalidates cached sources, replayable stream runs, live
// channel listings and addon shelves so manifest/provider edits take effect on
// the next request instead of waiting out cache TTLs.
func (h *Handler) ForgetReadySources() {
	h.ready.clear()
	h.clearStreamRuns()
	h.clearAddonShelves()
	h.live.Clear()
	if cache, ok := h.Providers.(interface{ ClearCache() }); ok {
		cache.ClearCache()
	}
}

// started reports whether a request begins a play that has not been counted yet.
func (r *readySources) started(play playStart) bool {
	r.mu.Lock() // two requests at once must not both be the first
	defer r.mu.Unlock()
	_, counted := r.starts.Get(play)
	r.starts.Put(play, struct{}{}, time.Now().Add(playStartWindow), maxPlayStarts)
	return !counted
}

// recordPlayStart counts a play once per viewer and source. The count feeds the provider
// ranking, so a viewer who seeks a lot must not lift a provider.
func (h *Handler) recordPlayStart(userID int, target playTarget, download bool) {
	play := playStart{userID, readyKey{target.title, target.sourceID}, download}
	if h.ready.started(play) {
		h.RecordProviderStart(target.candidate.Provider, target.candidate.Display, download)
	}
}
