package handler

import (
	"maps"
	"sync"
	"time"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/provider"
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
	until     time.Time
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
	sources map[readyKey]readySource
	starts  map[playStart]time.Time // when the last request of a counted play came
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
	if epoch != r.epoch {
		return
	}
	if r.sources == nil {
		r.sources = make(map[readyKey]readySource)
	}
	if len(r.sources) >= maxReadySources {
		now := time.Now()
		for key, source := range r.sources {
			if !now.Before(source.until) {
				delete(r.sources, key)
			}
		}
		for key := range r.sources {
			if len(r.sources) < maxReadySources {
				break
			}
			delete(r.sources, key)
		}
	}
	r.sources[readyKey{title, sourceID}] = readySource{candidate: c, until: until}
}

// get returns a playable candidate. failed reports that the last one was refused.
func (r *readySources) get(title titleKey, sourceID string, now time.Time) (c provider.Candidate, ok, failed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	source, found := r.sources[readyKey{title, sourceID}]
	if !found || !now.Before(source.until) {
		return provider.Candidate{}, false, false
	}
	if source.failed {
		return provider.Candidate{}, false, true
	}
	source.candidate.Headers = maps.Clone(source.candidate.Headers)
	return source.candidate, true, false
}

// fail marks a candidate whose upstream refused it, so that the next /play gets a new link.
func (r *readySources) fail(title titleKey, sourceID string, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := readyKey{title, sourceID}
	if _, ok := r.sources[key]; ok {
		r.sources[key] = readySource{failed: true, until: now.Add(listedSourceTTL)}
	}
}

// clear drops every candidate, and those still being fetched.
func (r *readySources) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.epoch++
	clear(r.sources)
}

// ForgetReadySources makes every play ask the current providers. It runs at a panel edit,
// and again once the sidecar has the edit: until then it still answers for a provider the
// operator has disabled.
func (h *Handler) ForgetReadySources() { h.ready.clear() }

// started reports whether a request begins a play that has not been counted yet.
func (r *readySources) started(play playStart, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	last, seen := r.starts[play]
	if r.starts == nil {
		r.starts = make(map[playStart]time.Time)
	}
	if !seen && len(r.starts) >= maxPlayStarts {
		for key, at := range r.starts {
			if now.Sub(at) >= playStartWindow {
				delete(r.starts, key)
			}
		}
		if len(r.starts) >= maxPlayStarts {
			clear(r.starts)
		}
	}
	r.starts[play] = now
	return !seen || now.Sub(last) >= playStartWindow
}

// recordPlayStart counts a play once per viewer and source. The count feeds the provider
// ranking, so a viewer who seeks a lot must not lift a provider.
func (h *Handler) recordPlayStart(userID int, target playTarget, download bool) {
	play := playStart{userID, readyKey{target.title, target.sourceID}, download}
	if h.ready.started(play, time.Now()) {
		h.RecordProviderStart(target.candidate.Provider, target.candidate.Display, download)
	}
}
