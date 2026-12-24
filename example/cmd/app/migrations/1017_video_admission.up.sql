-- Product migration 1017: video render admission — DB concurrency leases,
-- rolling 24h render budget, and the combined-admission idempotency key.
--
-- This is example-first (ADR 0021 §4): the 24h sliding budget is not monthly
-- quota.Period and the concurrency limit is not an in-process semaphore.
-- Both primitives live in product tables until a second product reuses them.
--
-- Video admission is transactional: in ONE transaction the service performs
-- combined plan+wallet admission (quota), takes a lease row (concurrency),
-- deducts a budget usage row (rolling 24h), inserts video_render, and enqueues
-- the river job. Any rollback removes every row together.
--
-- video_render.admission_key: the original combined-admission idempotency
-- key (client submission key, or the render id when the caller opted out of
-- a submission key). Terminal failure/cancel compensation reverses the
-- combined admission with this key (plan share back to its original monthly
-- counter, wallet share back to its original lots). Empty = legacy row that
-- predates combined admission and still uses the period-fixed quota release.

ALTER TABLE video_render
  ADD COLUMN IF NOT EXISTS admission_key text NOT NULL DEFAULT '';

-- DB concurrency leases: one active row per admitted render. Uniqueness on
-- (workspace_id, kind, lease_key) makes a duplicate lease impossible; the
-- admission transaction serializes (workspace) count+insert with an advisory
-- lock and lazily deletes expired rows before counting, so multiple service
-- instances share one limit. expires_at is the crash-recovery horizon:
-- crashed workers are reclaimed lazily on acquire (and periodically by the
-- reconciler cleanup).
CREATE TABLE IF NOT EXISTS video_render_lease (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id uuid NOT NULL REFERENCES workspace (id) ON DELETE CASCADE,
  kind         text NOT NULL CHECK (kind <> ''),
  lease_key    text NOT NULL CHECK (lease_key <> ''),
  expires_at   timestamptz NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (workspace_id, kind, lease_key)
);
CREATE INDEX IF NOT EXISTS idx_video_render_lease_active
  ON video_render_lease (workspace_id, kind, expires_at);

-- Rolling 24h budget usage: one row per admitted render (ref_key = render id).
-- The window is an explicit half-open UTC interval (occurred_at > now-24h);
-- released_at marks failed/cancelled work refunded so it no longer counts.
-- The partial index serves the window sum and release lookup.
CREATE TABLE IF NOT EXISTS video_budget_usage (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id uuid NOT NULL REFERENCES workspace (id) ON DELETE CASCADE,
  kind         text NOT NULL CHECK (kind <> ''),
  ref_key      text NOT NULL CHECK (ref_key <> ''),
  units        integer NOT NULL CHECK (units > 0),
  occurred_at  timestamptz NOT NULL DEFAULT now(),
  released_at  timestamptz NULL,
  UNIQUE (workspace_id, kind, ref_key)
);
CREATE INDEX IF NOT EXISTS idx_video_budget_usage_window
  ON video_budget_usage (workspace_id, kind, occurred_at DESC)
  WHERE released_at IS NULL;
