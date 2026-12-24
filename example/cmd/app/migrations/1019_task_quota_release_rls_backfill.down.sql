-- Product migration 1019 down: data-only correction (RLS-safe backfill and
-- quota counter compensation). There is no schema to reverse; the backfilled
-- markers and compensation must not be undone (reverting would re-expose the
-- historical tasks to a second quota release).
SELECT 1;
