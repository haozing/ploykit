-- Down for 1012: drop the component variant/source tables (product-owned,
-- 1xxx). The variant table goes first (FK dependency); both may hold user
-- artifacts, so production rollbacks back them up first (plan §23.2 order:
-- 1013 down before 1012 down; 1012 up before 1013 up).
DROP INDEX IF EXISTS idx_video_component_variant_source;
DROP TABLE IF EXISTS video_component_variant;
DROP TABLE IF EXISTS video_component_source;
