-- Product migration 1018: request-bound idempotency keys, retryable
-- compensation markers and fixed lease TTL.
--
-- video_render.submission_fingerprint: binds a client submission key to the
-- project + render params request. A replay with the same key but a different
-- request is a 409 E_CONFLICT instead of returning the old render.
--
-- video_render.release_claimed_at / release_claim_expires_at /
-- release_completed_at: split the old one-shot released_at marker into a
-- claim lease (blocks concurrent releasers only temporarily) and a completion
-- timestamp written after the quota/lease/budget compensation succeeded. A
-- failed release clears the claim and remains eligible for retry (the
-- reconciler scans terminal rows with release_completed_at IS NULL). The
-- legacy released_at column is kept as a compatibility alias and is backfilled
-- from the old marker; from this migration forward it is only stamped by the
-- completion step, never before the release actually ran.
ALTER TABLE video_render
  ADD COLUMN IF NOT EXISTS submission_fingerprint text NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS release_claimed_at timestamptz NULL,
  ADD COLUMN IF NOT EXISTS release_claim_expires_at timestamptz NULL,
  ADD COLUMN IF NOT EXISTS release_completed_at timestamptz NULL;

UPDATE video_render
SET release_completed_at = COALESCE(release_completed_at, released_at),
    release_claimed_at = COALESCE(release_claimed_at, released_at),
    release_claim_expires_at = COALESCE(release_claim_expires_at, released_at)
WHERE released_at IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_video_render_pending_release
  ON video_render (status, release_claim_expires_at)
  WHERE release_completed_at IS NULL AND released_at IS NULL;

-- video_render_lease.ttl_seconds: persist the original TTL at acquire time so
-- renewal is always now + TTL. The old renewal added (expires_at - created_at)
-- to now, which grew by one TTL on every renewal.
ALTER TABLE video_render_lease
  ADD COLUMN IF NOT EXISTS ttl_seconds double precision NULL;

UPDATE video_render_lease
SET ttl_seconds = GREATEST(0, EXTRACT(EPOCH FROM (expires_at - created_at)))
WHERE ttl_seconds IS NULL;

-- task.idempotency_fingerprint: binds a client Idempotency-Key to the create
-- request payload (workspace + user + title). Same key with a different
-- payload is 409 E_CONFLICT, not a replay.
--
-- task.quota_released_at: soft delete marks the task for quota compensation in
-- the business row; a failed release leaves removed_at set and
-- quota_released_at NULL so the retry sweep can reverse it (combined release
-- is idempotent). Pre-1018 deleted rows are backfilled as already released.
ALTER TABLE task
  ADD COLUMN IF NOT EXISTS idempotency_fingerprint text NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS quota_released_at timestamptz NULL;

UPDATE task
SET quota_released_at = removed_at
WHERE removed_at IS NOT NULL AND quota_released_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_task_pending_quota_release
  ON task (removed_at)
  WHERE removed_at IS NOT NULL AND quota_released_at IS NULL;
