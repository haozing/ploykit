-- Product migration 1014: variant asset/font bindings (delivery audit
-- 2026-12-04 P1-03). video_component_variant gains the tenant-binding lists
-- the compile/import lanes produce and Replace/SceneSpec lowering consume:
--
--   assets: [{assetId, key, sha256}, ...]  — artifact assetId → workspace
--           storage key + raw-bytes SHA-256 (the NodeAssetBinding contract);
--   fonts:  [{artifactFamily, key, family, weight, sha256}, ...] — artifact
--           font family → registered font object (NodeFontBinding).
--
-- jsonb NOT NULL DEFAULT '[]' (the same shape as 1012's events/degraded
-- columns): legacy rows read back as zero bindings, so every pre-1014
-- consumer path behaves exactly as before (no bindings → nothing to verify,
-- nothing to carry). Bindings are part of the variant's DATA, never its
-- identity: variantHash is derived from sourceHash + style + viewport + fps +
-- consumerProfile only, so adding bindings never forks variant identity.
ALTER TABLE video_component_variant
  ADD COLUMN assets jsonb NOT NULL DEFAULT '[]'::jsonb,
  ADD COLUMN fonts  jsonb NOT NULL DEFAULT '[]'::jsonb;
