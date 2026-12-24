-- Same safety net as 054 for the second monthly-partitioned table:
-- analytics_event (036) has the identical two-month cliff when the retention
-- worker is not running. See 054 for the rationale.
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_inherits i
    JOIN pg_class c ON c.oid = i.inhrelid
    WHERE i.inhparent = 'analytics_event'::regclass
      AND c.relname = 'analytics_event_default')
  THEN
    EXECUTE 'CREATE TABLE analytics_event_default PARTITION OF analytics_event DEFAULT';
  END IF;
END $$;
