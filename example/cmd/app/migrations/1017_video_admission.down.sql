-- Product migration 1017 down: remove the video admission tables and the
-- combined-admission key column. Existing render rows remain readable (the
-- column is additive-only in the up migration and legacy rows carry '').
DROP INDEX IF EXISTS idx_video_budget_usage_window;
DROP TABLE IF EXISTS video_budget_usage;
DROP INDEX IF EXISTS idx_video_render_lease_active;
DROP TABLE IF EXISTS video_render_lease;
ALTER TABLE video_render DROP COLUMN IF EXISTS admission_key;
