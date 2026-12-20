-- Allow pinning individual addon catalogues to explicit homepage shelf slots
-- across manifests (0 = default manifest/declaration order; >0 sorts first).
ALTER TABLE manifest_catalogs ADD COLUMN home_order INTEGER NOT NULL DEFAULT 0;
