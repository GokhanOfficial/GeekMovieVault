package manifests

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Scoring parameters. The prior contributes three virtual scans, while the
// confidence in observed scans halves every two weeks of inactivity.
const (
	ScoreHalfLife       = 14 * 24 * time.Hour
	PriorHit            = 0.35
	PriorStrength       = 3.0
	UsageWeight         = 0.12
	MaxUsageBonus       = 1.5
	LatencyScaleMS      = 10000.0
	DeadMinAttempts     = 5
	DeadHitThreshold    = 0.05
	DeadRetryInterval   = 6 * time.Hour
	ExploreMinAttempts  = 3
	DefaultExploreSlots = 2
	FirstWaveSize       = 10
)

// ProviderScoreOut is the same snapshot used for ranking and admin telemetry.
type ProviderScoreOut struct {
	ProviderKey   string     `db:"provider_key" json:"provider_key"`
	ProviderName  string     `db:"provider_name" json:"provider_name"`
	MediaType     string     `db:"media_type" json:"media_type"`
	Score         float64    `json:"score"`
	EWMAHit       float64    `db:"ewma_hit" json:"ewma_hit"`
	EWMALatencyMS float64    `db:"ewma_latency_ms" json:"ewma_latency_ms"`
	Attempts      int64      `db:"attempts" json:"attempts"`
	Successes     int64      `db:"successes" json:"successes"`
	Empties       int64      `db:"empties" json:"empties"`
	Timeouts      int64      `db:"timeouts" json:"timeouts"`
	Failures      int64      `db:"failures" json:"failures"`
	Status        string     `json:"status"`
	LastAttemptAt *time.Time `db:"last_attempt_at" json:"last_attempt_at"`
	PriorRank     int        `db:"prior_rank" json:"-"`
	Uses          int64      `db:"uses" json:"-"`
}

func (p *ProviderScoreOut) calculate(now time.Time) {
	effective := 0.0
	recent := false
	if p.LastAttemptAt != nil {
		age := max(0, now.Sub(*p.LastAttemptAt))
		effective = float64(p.Attempts) * math.Exp2(-float64(age)/float64(ScoreHalfLife))
		recent = age < DeadRetryInterval
	}
	hit := (p.EWMAHit*effective + PriorHit*PriorStrength) / (effective + PriorStrength)
	bonus := min(MaxUsageBonus, 1+math.Log1p(float64(max(0, p.Uses)))*UsageWeight)
	p.Score = hit * bonus / (1 + max(0, p.EWMALatencyMS)/LatencyScaleMS)
	switch {
	case p.Attempts < ExploreMinAttempts:
		p.Status = "explore"
	case recent && p.Attempts >= DeadMinAttempts && p.EWMAHit < DeadHitThreshold:
		p.Status = "dead"
	default:
		p.Status = "active"
	}
}

// Match Registry.pool's per-manifest anime fallback. Keep stats-only keys for
// the lock registry, but don't let disabled bundles consume exploration slots.
const scoreQuery = `
WITH bundles AS (
 SELECT m.id AS mid, m.id || '-' || p.provider_id AS provider_key, p.name,
        p.categories, m.enabled AND p.enabled AS enabled
 FROM manifests m JOIN manifest_providers p ON p.manifest_id=m.id
), addons AS (
 SELECT id || '-stream' AS provider_key, label AS name, enabled AND has_http_streams AS enabled
 FROM manifests
), categories AS (
 SELECT b.mid,b.provider_key,b.name,j.value AS category
 FROM bundles b, json_each(b.categories) j WHERE b.enabled
), pool AS (
 SELECT provider_key,name FROM categories WHERE category=?1
 UNION
 SELECT provider_key,name FROM categories c WHERE ?1='anime' AND category='series'
 AND NOT EXISTS (SELECT 1 FROM categories a WHERE a.mid=c.mid AND a.category='anime')
 UNION
 SELECT provider_key,name FROM addons a WHERE enabled
 AND NOT EXISTS (SELECT 1 FROM bundles b WHERE b.provider_key=a.provider_key)
 UNION
 SELECT provider_key,'' FROM provider_stats s WHERE media_type=?1
 AND NOT EXISTS (SELECT 1 FROM bundles b WHERE b.provider_key=s.provider_key)
 AND NOT EXISTS (SELECT 1 FROM addons a WHERE a.provider_key=s.provider_key)
)
SELECT p.provider_key, COALESCE(NULLIF(p.name,''),NULLIF(u.provider_name,''),p.provider_key) AS provider_name,
 ?1 AS media_type, COALESCE(s.prior_rank,1000) AS prior_rank,
 COALESCE(s.ewma_hit,0) AS ewma_hit, COALESCE(s.ewma_latency_ms,0) AS ewma_latency_ms,
 COALESCE(s.attempts,0) AS attempts, COALESCE(s.successes,0) AS successes,
 COALESCE(s.empties,0) AS empties, COALESCE(s.timeouts,0) AS timeouts,
 COALESCE(s.failures,0) AS failures, s.last_attempt_at,
 COALESCE(u.play_count+u.download_count,0) AS uses
FROM pool p LEFT JOIN provider_stats s ON s.provider_key=p.provider_key AND s.media_type=?1
LEFT JOIN provider_usage u ON u.provider_key=p.provider_key`

// ProviderScores returns hybrid scores even during legacy rollback for comparison.
func (s *Store) ProviderScores(ctx context.Context, mediaType string) ([]ProviderScoreOut, error) {
	if s == nil || s.DB == nil {
		return []ProviderScoreOut{}, nil
	}
	rows := []ProviderScoreOut{}
	if err := s.DB.SelectContext(ctx, &rows, scoreQuery, mediaType); err != nil {
		return nil, fmt.Errorf("read provider scores: %w", err)
	}
	now := s.clock()
	for i := range rows {
		rows[i].calculate(now)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if (a.Status == "dead") != (b.Status == "dead") {
			return b.Status == "dead"
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return priorLess(a, b)
	})
	return rows, nil
}

func priorLess(a, b ProviderScoreOut) bool {
	if a.PriorRank != b.PriorRank {
		return a.PriorRank < b.PriorRank
	}
	return a.ProviderKey < b.ProviderKey
}

// ProviderOrder prioritizes speed for JSON listings and playback.
func (s *Store) ProviderOrder(ctx context.Context, mediaType string) ([]string, error) {
	order, _, err := s.ProviderPlan(ctx, mediaType, false)
	return order, err
}

func (s *Store) ProviderOrderForStream(ctx context.Context, mediaType string) ([]string, error) {
	order, _, err := s.ProviderPlan(ctx, mediaType, true)
	return order, err
}

// ProviderPlan sends exclusions separately. The sidecar appends every
// unranked provider, including newly installed providers without stats.
func (s *Store) ProviderPlan(ctx context.Context, mediaType string, explore bool) (order, excluded []string, err error) {
	if mediaType == "" {
		return nil, nil, fmt.Errorf("manifests: provider order: media type is empty")
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("PROVIDER_SCORING")), "legacy") {
		order, err = s.legacyProviderOrder(ctx, mediaType)
		return order, nil, err
	}
	rows, err := s.ProviderScores(ctx, mediaType)
	if err != nil {
		return nil, nil, err
	}
	threshold, _ := strconv.ParseInt(strings.TrimSpace(os.Getenv("PROVIDER_QUARANTINE_ATTEMPTS")), 10, 64)
	if threshold <= 0 {
		threshold = DeadMinAttempts
	}
	slots := 0
	if explore {
		n, e := strconv.Atoi(strings.TrimSpace(os.Getenv("PROVIDER_EXPLORE_SLOTS")))
		if e != nil || n < 0 {
			n = DefaultExploreSlots
		}
		slots = min(n, FirstWaveSize)
	}
	var quarantine []ProviderScoreOut
	live := rows[:0]
	for _, p := range rows {
		if p.Attempts >= threshold && p.Successes == 0 {
			quarantine = append(quarantine, p)
		} else {
			live = append(live, p)
		}
	}
	order, excluded = rankProviders(live, quarantine, slots)
	return order, excluded, nil
}

func rankProviders(rows, quarantine []ProviderScoreOut, slots int) (order, excluded []string) {
	keys := make([]string, len(rows))
	candidates := slices.Clone(quarantine)
	alreadyInWave := 0
	for i, p := range rows {
		keys[i] = p.ProviderKey
		if slots > 0 && p.Status == "explore" {
			if i < FirstWaveSize {
				alreadyInWave++
			} else {
				candidates = append(candidates, p)
			}
		}
	}
	needed := slots - alreadyInWave
	if len(candidates) == 0 {
		return keys, nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.LastAttemptAt == nil && b.LastAttemptAt != nil {
			return true
		}
		if a.LastAttemptAt != nil && b.LastAttemptAt == nil {
			return false
		}
		if a.LastAttemptAt != nil && !a.LastAttemptAt.Equal(*b.LastAttemptAt) {
			return a.LastAttemptAt.Before(*b.LastAttemptAt)
		}
		return priorLess(a, b)
	})
	// Remove all selected keys before inserting them so an early candidate
	// cannot displace another from its reserved position.
	chosen := candidates[:max(0, min(needed, len(candidates)))]
	selected := make(map[string]bool, len(chosen))
	for _, p := range chosen {
		selected[p.ProviderKey] = true
	}
	for _, p := range quarantine {
		if !selected[p.ProviderKey] {
			excluded = append(excluded, p.ProviderKey)
		}
	}
	if len(chosen) == 0 {
		return keys, excluded
	}
	keys = keys[:0]
	live := 0
	for _, p := range rows {
		if !selected[p.ProviderKey] {
			keys = append(keys, p.ProviderKey)
			if p.Status != "dead" {
				live++
			}
		}
	}
	for i, p := range chosen {
		pos := (2*i + 1) * FirstWaveSize / (2 * slots)
		if slots == 2 {
			pos = 2 + 4*i
		}
		keys = slices.Insert(keys, min(pos, live+i), p.ProviderKey)
	}
	return keys, excluded
}
