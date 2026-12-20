-- 009_provider_stats_prior.sql — add prior_rank column to provider_stats.
--
-- WHY THE RANK IS ITS OWN COLUMN
--
-- The obvious host for the rank is p50_ms, and it is wrong: ordering by p50_ms
-- ascending puts a seeded row (p50_ms 0) ahead of every real measurement forever.
--
-- WHY THE DEFAULT IS 1000 AND NOT 0
--
-- `ORDER BY prior_rank, provider_key` is ascending. With 0 as the default, every
-- unmeasured provider sorts FIRST — ahead of all measured ones. 1000 is above
-- every measured prior rank, so "lower first" is true everywhere and an
-- unmeasured provider lands after all of them.
--
-- Manifests are added manually by the operator rather than hard-coded in SQL,
-- so prior rows are inserted dynamically with INSERT OR IGNORE when a manifest's
-- providers are stored (matching on provider_id, never on a hard-coded URL).

ALTER TABLE provider_stats ADD COLUMN prior_rank INTEGER NOT NULL DEFAULT 1000;
