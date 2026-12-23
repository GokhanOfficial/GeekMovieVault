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
	sources map[readyKey]readySource
	starts  map[playStart]time.Time // when the last request of a counted play came
}

func (r *readySources) put(title titleKey, sourceID string, c provider.Candidate, until time.Time) {
	c.Headers = maps.Clone(c.Headers)
	r.mu.Lock()
	defer r.mu.Unlock()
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
	r.sources[readyKey{title, sourceID}] = readySource{c, until}
}

func (r *readySources) get(title titleKey, sourceID string, now time.Time) (provider.Candidate, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	source, ok := r.sources[readyKey{title, sourceID}]
	if !ok || !now.Before(source.until) {
		return provider.Candidate{}, false
	}
	source.candidate.Headers = maps.Clone(source.candidate.Headers)
	return source.candidate, true
}

// forget drops a candidate whose upstream failed, so that the next /play resolves it anew.
func (r *readySources) forget(title titleKey, sourceID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sources, readyKey{title, sourceID})
}

// clear drops every candidate: a provider the operator just disabled must not play on.
func (r *readySources) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.sources)
}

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
