-- Zero denotes no latency sample. Attempts distinguish a cold hit rate from misses.
ALTER TABLE provider_stats ADD COLUMN ewma_hit REAL NOT NULL DEFAULT 0.0;
ALTER TABLE provider_stats ADD COLUMN ewma_latency_ms REAL NOT NULL DEFAULT 0.0;
ALTER TABLE provider_stats ADD COLUMN empties INTEGER NOT NULL DEFAULT 0;
ALTER TABLE provider_stats ADD COLUMN timeouts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE provider_stats ADD COLUMN last_attempt_at DATETIME;

UPDATE provider_stats SET
    ewma_hit = CASE WHEN attempts > 0 THEN CAST(successes AS REAL) / attempts ELSE 0.0 END,
    last_attempt_at = last_used_at;
