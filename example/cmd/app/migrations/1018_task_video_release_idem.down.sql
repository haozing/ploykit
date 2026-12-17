-- Product migration 1018 down: drop the request fingerprints, retryable
-- release markers, lease TTL column and task pending-release marker.
DROP INDEX IF EXISTS idx_task_pending_quota_release;
ALTER TABLE task
  DROP COLUMN IF EXISTS quota_released_at,
  DROP COLUMN IF EXISTS idempotency_fingerprint;

DROP INDEX IF EXISTS idx_video_render_pending_release;
ALTER TABLE video_render
  DROP COLUMN IF EXISTS release_completed_at,
  DROP COLUMN IF EXISTS release_claim_expires_at,
  DROP COLUMN IF EXISTS release_claimed_at,
  DROP COLUMN IF EXISTS submission_fingerprint;

ALTER TABLE video_render_lease
  DROP COLUMN IF EXISTS ttl_seconds;
