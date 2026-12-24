-- Down 1014: drop the variant binding columns (P1-03). Plan §23.2 order:
-- 1014 down before 1013 down. The columns hold tenant-binding lists only —
-- variant identity (variant_hash), artifact keys and hashes are untouched,
-- so a rollback loses no artifact and every re-embed keeps working (the
-- NodeRef assets/fonts lists live in the project IR, not here).
ALTER TABLE video_component_variant
  DROP COLUMN IF EXISTS assets,
  DROP COLUMN IF EXISTS fonts;
