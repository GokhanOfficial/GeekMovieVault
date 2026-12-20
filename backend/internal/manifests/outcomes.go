package manifests

import (
	"context"
	"fmt"
)

// EWMAAlpha gives each new scan 20% of the moving average.
const EWMAAlpha = 0.2

// OutcomeKind describes a settled scan. Skips and budget cuts have no outcome.
type OutcomeKind string

const (
	OutcomeSource  OutcomeKind = "source"
	OutcomeEmpty   OutcomeKind = "empty"
	OutcomeTimeout OutcomeKind = "timeout"
	OutcomeError   OutcomeKind = "error"
)

// ProviderOutcome measures time from provider start to first source or settlement.
type ProviderOutcome struct {
	Kind          OutcomeKind
	LatencyMS     int64
	FirstSourceMS int64
}

// RecordProviderOutcomes counts each provider once per progressive scan. JSON
// listings can stop early and playback retries are biased toward known hits.
func (s *Store) RecordProviderOutcomes(ctx context.Context, mediaType string, outcomes map[string]ProviderOutcome) error {
	if s == nil || s.DB == nil || mediaType == "" || len(outcomes) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin provider outcomes: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// p50_ms is reserved for a real percentile. A moving mean is not a median.
	stmt, err := tx.PreparexContext(ctx, `
 INSERT INTO provider_stats (provider_key,media_type,attempts,successes,empties,timeouts,failures,
    last_success_at,last_used_at,last_attempt_at,ewma_hit,ewma_latency_ms)
 VALUES (?1,?2,1,?3,?4,?5,?6,CASE WHEN ?3 THEN ?7 END,?7,?7,?3,?8)
 ON CONFLICT(provider_key,media_type) DO UPDATE SET
    attempts=attempts+1, successes=successes+excluded.successes,
    empties=empties+excluded.empties, timeouts=timeouts+excluded.timeouts,
    failures=failures+excluded.failures,
    last_success_at=COALESCE(excluded.last_success_at,last_success_at),
    last_used_at=excluded.last_used_at, last_attempt_at=excluded.last_attempt_at,
    ewma_hit=CASE WHEN attempts=0 THEN excluded.ewma_hit
                  ELSE ewma_hit+?9*(excluded.ewma_hit-ewma_hit) END,
    ewma_latency_ms=CASE WHEN excluded.ewma_latency_ms<=0 THEN ewma_latency_ms
                         WHEN ewma_latency_ms<=0 THEN excluded.ewma_latency_ms
                         ELSE ewma_latency_ms+?9*(excluded.ewma_latency_ms-ewma_latency_ms) END`)
	if err != nil {
		return fmt.Errorf("prepare provider outcomes: %w", err)
	}
	defer stmt.Close()
	now := s.clock()
	for key, o := range outcomes {
		if key == "" {
			continue
		}
		switch o.Kind {
		case OutcomeSource:
			if o.FirstSourceMS > 0 {
				o.LatencyMS = o.FirstSourceMS
			}
		case OutcomeEmpty, OutcomeTimeout, OutcomeError:
		default:
			continue
		}
		if _, err := stmt.ExecContext(ctx, key, mediaType,
			o.Kind == OutcomeSource, o.Kind == OutcomeEmpty, o.Kind == OutcomeTimeout,
			o.Kind == OutcomeError || o.Kind == OutcomeTimeout, now, max(0, o.LatencyMS), EWMAAlpha); err != nil {
			return fmt.Errorf("record provider outcome: %w", err)
		}
	}
	return tx.Commit()
}
