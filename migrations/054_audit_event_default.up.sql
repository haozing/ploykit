-- veilgateai issue 4: safety-net DEFAULT partition for audit_event.
-- 035 created monthly partitions only up to migration-month+2 and nothing
-- else: a product that used audit.NewRecorder but never started the
-- retention worker hit "no partition of relation found for row" on every
-- audit INSERT about two months after first migration. The default
-- partition catches such rows instead of failing the write; pgpart's
-- ensureForward detaches, backfills the missing months, and re-absorbs the
-- rows when maintenance runs again.
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_inherits i
    JOIN pg_class c ON c.oid = i.inhrelid
    WHERE i.inhparent = 'audit_event'::regclass
      AND c.relname = 'audit_event_default')
  THEN
    EXECUTE 'CREATE TABLE audit_event_default PARTITION OF audit_event DEFAULT';
  END IF;
END $$;
