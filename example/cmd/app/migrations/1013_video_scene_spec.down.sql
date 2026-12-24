-- Down 1013: drop the authoring columns. Plan §23.2: back up first and make
-- sure every SourceSynced project can render from its IR alone (they always
-- could — the IR is never deleted when a spec exists).
ALTER TABLE video_project
  DROP COLUMN IF EXISTS scene_spec,
  DROP COLUMN IF EXISTS source_hash,
  DROP COLUMN IF EXISTS source_status;
