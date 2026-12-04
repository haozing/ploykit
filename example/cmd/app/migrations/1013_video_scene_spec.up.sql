-- Product migration 1013: scene-spec authoring columns (remediation plan
-- Task 10). video_project gains the AUTHOR-LAYER truth next to the rendered
-- IR: scene_spec is the versioned semantic source (SceneSpec JSON),
-- source_hash identifies the spec generation the current IR was compiled
-- from, and source_status is the three-state machine the audit demanded:
--
--   legacy  (default): pre-remediation projects — IR-only truth; AdoptIR
--           may promote once, raw edits stay legal and keep the state.
--   synced: the stored IR was lowered from the stored scene_spec; raw IR
--           edits flip the row to custom (the spec no longer describes it).
--   custom: raw IR edits diverged from the spec — RecomposeScene refuses
--           until AdoptIR re-captures the author truth (never lose drafts).
--
-- Existing rows are untouched: the defaults ARE the legacy state, so the
-- old read/write paths behave exactly as before.
ALTER TABLE video_project
  ADD COLUMN scene_spec   jsonb,
  ADD COLUMN source_hash  text NOT NULL DEFAULT '',
  ADD COLUMN source_status text NOT NULL DEFAULT 'legacy';
