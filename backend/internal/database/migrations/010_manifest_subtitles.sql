-- 010_manifest_subtitles.sql — record whether a manifest declares the Stremio
-- `subtitles` resource.
--
-- Subtitles addons (e.g. Stremio subtitle providers) carry `resources: ["subtitles"]`
-- and have no scrapers[] or catalogs[] rows. Tracking this capability independently
-- lets the subtitle client query only enabled manifests that actually declare it.

ALTER TABLE manifests ADD COLUMN has_subtitles INTEGER NOT NULL DEFAULT 0;
