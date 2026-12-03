-- Product migration 1012: component sources and variants (remediation plan
-- Task 4). Two tables that keep the audit's three object kinds separate:
-- video_component_source stores authored instance recipes (content-identified
-- by source_hash — same hash ⇒ same source, upsert is idempotent), and
-- video_component_variant stores source × style × viewport × fps compiled
-- artifacts (identity variant_hash; artifacts are immutable — any change
-- produces a new hash and a new row, never an in-place overwrite).
--
-- Tenant isolation: both tables carry workspace_id with a CASCADE FK and
-- every unique constraint is workspace-scoped — the same source/variant hash
-- can exist in two workspaces without colliding, and all repository queries
-- carry the workspace predicate (a foreign hash reads back as not-found).
--
-- artifact_kind lanes: 'node-bundle' (Node/FreeScene, NodePackage v9 pair at
-- the nodes key) and 'go-ir' (native templates, canonical IR snapshot at the
-- variants key). Both keep bundle_hash/bundle_bytes_sha256 integrity fields;
-- a go-ir snapshot is never uploaded as a Node bundle.
CREATE TABLE video_component_source (
  id uuid PRIMARY KEY,
  workspace_id uuid NOT NULL REFERENCES workspace (id) ON DELETE CASCADE,
  definition_ref text NOT NULL,
  kind text NOT NULL CHECK (kind IN ('native', 'node', 'free-scene')),
  inputs jsonb NOT NULL DEFAULT '{}'::jsonb,
  context jsonb NOT NULL DEFAULT '{}'::jsonb,
  source_hash text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (workspace_id, source_hash)
);

CREATE TABLE video_component_variant (
  id uuid PRIMARY KEY,
  source_id uuid NOT NULL REFERENCES video_component_source (id) ON DELETE CASCADE,
  source_hash text NOT NULL,
  workspace_id uuid NOT NULL REFERENCES workspace (id) ON DELETE CASCADE,
  style jsonb NOT NULL DEFAULT '{}'::jsonb,
  viewport jsonb NOT NULL,
  fps integer NOT NULL,
  consumer_profile text NOT NULL DEFAULT '',
  artifact_kind text NOT NULL CHECK (artifact_kind IN ('node-bundle', 'go-ir')),
  ir_snapshot jsonb,                 -- canonical IR snapshot (go-ir lane; NULL until compiled)
  variant_hash text NOT NULL,
  manifest_key text NOT NULL DEFAULT '',   -- storage key (field value only in T4; write path = T5)
  bundle_key text NOT NULL DEFAULT '',     -- go-ir: .ir.json key; node-bundle: nodes key
  bundle_hash text NOT NULL DEFAULT '',
  bundle_bytes_sha256 text NOT NULL DEFAULT '',
  events jsonb NOT NULL DEFAULT '{}'::jsonb,   -- public event → [start,end) host window
  degraded jsonb NOT NULL DEFAULT '[]'::jsonb, -- list of degradation reasons from compile
  status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published', 'rejected')),
  review jsonb,                      -- ReviewReport lineage (Task 15); NULL until reviewed
  review_override_reason text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (workspace_id, variant_hash)
);

CREATE INDEX idx_video_component_variant_source ON video_component_variant (source_id);
