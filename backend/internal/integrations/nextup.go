package integrations

import (
	"cmp"
	"slices"
	"time"

	"geekmovievault/internal/catalog"
)

type EpisodeKey struct {
	Season  int `json:"season" db:"season"`
	Episode int `json:"episode" db:"episode"`
}

func (k EpisodeKey) Compare(other EpisodeKey) int {
	return cmp.Or(cmp.Compare(k.Season, other.Season), cmp.Compare(k.Episode, other.Episode))
}

type NextUp struct {
	EpisodeKey
	Reason  string `json:"reason"`
	AirDate string `json:"air_date,omitempty"`
}

// SplitEpisodes uses UTC calendar days. Undated episodes are never actionable.
func SplitEpisodes(seasons []catalog.Season, now time.Time) ([]EpisodeKey, []NextUp) {
	var aired []EpisodeKey
	var future []NextUp
	for _, s := range seasons {
		if s.Number <= 0 {
			continue
		}
		for _, ep := range s.Episodes {
			date, err := time.Parse(time.DateOnly, ep.AirDate)
			if err != nil || ep.Number <= 0 {
				continue
			}
			k := EpisodeKey{s.Number, ep.Number}
			if date.After(now) {
				future = append(future, NextUp{k, "upcoming", ep.AirDate})
			} else {
				aired = append(aired, k)
			}
		}
	}
	slices.SortFunc(aired, EpisodeKey.Compare)
	slices.SortFunc(future, func(a, b NextUp) int { return a.Compare(b.EpisodeKey) })
	return slices.Compact(aired), future
}

// AiredSpecials lists the specials that can be marked. They are never part of the
// run that SplitEpisodes describes.
func AiredSpecials(seasons []catalog.Season, now time.Time) []EpisodeKey {
	var aired []EpisodeKey
	for _, s := range seasons {
		if s.Number != 0 {
			continue
		}
		for _, ep := range s.Episodes {
			date, err := time.Parse(time.DateOnly, ep.AirDate)
			if err == nil && ep.Number > 0 && !date.After(now) {
				aired = append(aired, EpisodeKey{0, ep.Number})
			}
		}
	}
	return aired
}

// ResolveNextUp accepts active watched rows and local progress for one title.
func ResolveNextUp(seasons []catalog.Season, watched []WatchedItem, progress []ProgressItem, ended bool, now time.Time) NextUp {
	aired, future := SplitEpisodes(seasons, now)
	available := make(map[EpisodeKey]bool, len(aired))
	for _, k := range aired {
		available[k] = true
	}
	var last, resume EpisodeKey
	var latest, resumed time.Time
	consider := func(k EpisodeKey, at time.Time) {
		if at.After(latest) || at.Equal(latest) && k.Compare(last) > 0 {
			last, latest = k, at
		}
	}
	for _, w := range watched {
		k := w.EpisodeKey
		if _, ok := available[k]; !ok {
			continue
		}
		available[k] = false
		at, _ := time.Parse(time.RFC3339, w.WatchedAt)
		if w.Sources&WatchTrakt == 0 && at.Equal(time.Unix(1, 0)) {
			at = time.Time{}
		}
		consider(k, at)
	}
	for _, p := range progress {
		k := EpisodeKey{p.Season, p.Episode}
		unwatched, ok := available[k]
		if !ok {
			continue
		}
		// The union keeps first-watch dates. Completed local playback also records a rewatch.
		if p.Completed && !unwatched {
			consider(k, p.UpdatedAt)
		}
		if unwatched && !p.Completed && p.PositionSeconds > 5 && (resume.Season == 0 || p.UpdatedAt.After(resumed) || p.UpdatedAt.Equal(resumed) && k.Compare(resume) > 0) {
			resume, resumed = k, p.UpdatedAt
		}
	}
	if resume.Season != 0 {
		return NextUp{EpisodeKey: resume, Reason: "resume"}
	}
	for _, k := range aired {
		if available[k] && k.Compare(last) > 0 {
			reason := "next"
			if last.Season == 0 {
				reason = "start"
			}
			return NextUp{EpisodeKey: k, Reason: reason}
		}
	}
	if ended {
		return NextUp{Reason: "completed"}
	}
	for _, ep := range future {
		if ep.Compare(last) > 0 {
			return ep
		}
	}
	return NextUp{Reason: "upcoming"}
}
