-- Migration 057: persist the commercial purpose of an order (ADR 0020).
--
-- Purpose is the fulfillment/refund dispatch key; interval is the payment
-- cadence only (metered overage orders are interval='one_time' too, so the
-- two must not be conflated).
--
-- Legacy backfill rules (source-based, no silent default):
--   1. orders created by InsertOverageOrder carry metadata->>'overage_period'
--      -> metered_overage
--   2. remaining interval='one_time' orders -> credit_pack
--   3. interval='monthly' or interval='yearly' -> subscription
--   4. any row that matches none of the rules remains NULL and aborts this
--      migration with an auditable sample of offending rows (never silently
--      classified as subscription).
ALTER TABLE "order" ADD COLUMN IF NOT EXISTS purpose text;

UPDATE "order"
SET purpose = CASE
    WHEN metadata->>'overage_period' IS NOT NULL THEN 'metered_overage'
    WHEN interval = 'one_time' THEN 'credit_pack'
    WHEN interval IN ('monthly', 'yearly') THEN 'subscription'
    ELSE NULL
END
WHERE purpose IS NULL OR purpose = '';

DO $$
DECLARE
    bad_count bigint;
    bad_sample text;
BEGIN
    SELECT count(*) INTO bad_count
      FROM "order"
     WHERE purpose IS NULL
        OR purpose NOT IN ('subscription', 'credit_pack', 'metered_overage');

    IF bad_count > 0 THEN
        SELECT string_agg(
                   format('%s (interval=%s, overage_period=%s)',
                          id,
                          COALESCE(interval, '<null>'),
                          COALESCE(metadata->>'overage_period', '<null>')),
                   ', ' ORDER BY created_at, id)
          INTO bad_sample
          FROM (
              SELECT id, interval, metadata, created_at
                FROM "order"
               WHERE purpose IS NULL
                  OR purpose NOT IN ('subscription', 'credit_pack', 'metered_overage')
               ORDER BY created_at, id
               LIMIT 50
          ) unresolved;
        RAISE EXCEPTION
            'migration 057_order_purpose: % "order" row(s) could not be classified into a purpose; offending rows (up to 50): %',
            bad_count, bad_sample;
    END IF;
END $$;

ALTER TABLE "order" ALTER COLUMN purpose SET NOT NULL;
ALTER TABLE "order" DROP CONSTRAINT IF EXISTS order_purpose_check;
ALTER TABLE "order" ADD CONSTRAINT order_purpose_check
    CHECK (purpose IN ('subscription', 'credit_pack', 'metered_overage'));
