-- 036_analytics_event_partition.up.sql

LOCK TABLE analytics_event IN ACCESS EXCLUSIVE MODE;

-- Pre-flight compatibility guard (C-048): the rebuild drops the old table;
-- objects that cannot be carried over losslessly abort the migration while
-- the transaction still holds the original table intact. Product x_* columns
-- and their data ARE carried over by CREATE TABLE ... LIKE below; plain
-- product indexes are captured and recreated after the swap.
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(tgname, ', ') INTO bad
    FROM pg_trigger
   WHERE tgrelid = 'analytics_event'::regclass AND NOT tgisinternal;
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 036: analytics_event has trigger(s) (%) that the partition rebuild cannot migrate losslessly; drop them before upgrading and recreate them afterwards', bad;
  END IF;

  SELECT string_agg(conname, ', ') INTO bad
    FROM pg_constraint
   WHERE contype = 'f'
     AND (conrelid = 'analytics_event'::regclass OR confrelid = 'analytics_event'::regclass);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 036: analytics_event has foreign key constraint(s) (%) that the partition rebuild cannot migrate losslessly', bad;
  END IF;

  SELECT string_agg(conname, ', ') INTO bad
    FROM pg_constraint
   WHERE conrelid = 'analytics_event'::regclass
     AND contype IN ('p', 'u', 'x')
     AND NOT (contype = 'p' AND conname = 'analytics_event_pkey');
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 036: analytics_event has constraint(s) (%) that the partitioned table cannot preserve losslessly (unique constraints on a partitioned table must include created_at); drop them before upgrading and recreate them afterwards', bad;
  END IF;

  SELECT string_agg(rulename, ', ') INTO bad
    FROM pg_rewrite
   WHERE ev_class = 'analytics_event'::regclass AND rulename <> '_RETURN';
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 036: analytics_event has rewrite rule(s) (%) that the partition rebuild cannot migrate losslessly', bad;
  END IF;

  IF (SELECT relrowsecurity OR relforcerowsecurity FROM pg_class WHERE oid = 'analytics_event'::regclass)
     OR EXISTS (SELECT 1 FROM pg_policy WHERE polrelid = 'analytics_event'::regclass) THEN
    RAISE EXCEPTION 'migration 036: analytics_event has row level security enabled or policies that the partition rebuild cannot migrate losslessly';
  END IF;

  SELECT string_agg(c.relname, ', ') INTO bad
    FROM pg_depend d
    JOIN pg_class c ON c.oid = d.objid
   WHERE d.classid = 'pg_class'::regclass
     AND d.refclassid = 'pg_class'::regclass
     AND d.refobjid = 'analytics_event'::regclass
     AND d.refobjsubid > 0
     AND d.deptype = 'a'
     AND c.relkind = 'S';
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 036: sequence(s) (%) owned by analytics_event columns would be dropped with the old table; detach or convert them before upgrading', bad;
  END IF;
END $$;

CREATE TEMP TABLE _ploykit_mig036_idx ON COMMIT DROP AS
SELECT i.relname AS idxname, regexp_replace(pg_get_indexdef(ix.indexrelid), ' ON ONLY ', ' ON ') AS def
  FROM pg_index ix
  JOIN pg_class i ON i.oid = ix.indexrelid
 WHERE ix.indrelid = 'analytics_event'::regclass
   AND i.relname NOT IN ('analytics_event_pkey', 'idx_analytics_type_time', 'idx_analytics_ws')
   AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = ix.indexrelid);

CREATE TABLE analytics_event_part (
  LIKE analytics_event INCLUDING DEFAULTS INCLUDING CONSTRAINTS INCLUDING GENERATED INCLUDING IDENTITY INCLUDING COMMENTS
) PARTITION BY RANGE (created_at);

DO $$
DECLARE
  lo_m date;
  hi_m date;
  m date;
BEGIN
  SELECT COALESCE(date_trunc('month', MIN(created_at) AT TIME ZONE 'utc'),
                  date_trunc('month', now() AT TIME ZONE 'utc'))::date
    INTO lo_m FROM analytics_event;
  SELECT GREATEST(
           date_trunc('month', now() AT TIME ZONE 'utc') + interval '2 months',
           COALESCE(date_trunc('month', MAX(created_at) AT TIME ZONE 'utc'),
                    date_trunc('month', now() AT TIME ZONE 'utc')))::date
    INTO hi_m FROM analytics_event;
  m := lo_m;
  WHILE m <= hi_m LOOP
    EXECUTE format(
      'CREATE TABLE analytics_event_%s PARTITION OF analytics_event_part FOR VALUES FROM (''%sT00:00:00+00'') TO (''%sT00:00:00+00'')',
      to_char(m, 'YYYY_MM'), to_char(m, 'YYYY-MM-DD'), to_char(m + interval '1 month', 'YYYY-MM-DD'));
    m := (m + interval '1 month')::date;
  END LOOP;
END $$;

-- Dynamic column copy: includes product x_* columns, skips stored generated
-- columns, and OVERRIDES GENERATED ALWAYS identity ids (analytics_event.id).
DO $$
DECLARE
  cols text;
  override text := '';
  has_always boolean;
BEGIN
  SELECT string_agg(quote_ident(attname), ', ' ORDER BY attnum),
         COALESCE(bool_or(attidentity = 'a'), false)
    INTO cols, has_always
    FROM pg_attribute
   WHERE attrelid = 'analytics_event'::regclass
     AND attnum > 0
     AND NOT attisdropped
     AND attgenerated = '';
  IF has_always THEN
    override := ' OVERRIDING SYSTEM VALUE';
  END IF;
  EXECUTE 'INSERT INTO analytics_event_part (' || cols || ')' || override ||
          ' SELECT ' || cols || ' FROM analytics_event';
END $$;

ALTER TABLE analytics_event RENAME TO analytics_event_old036;
ALTER TABLE analytics_event_part RENAME TO analytics_event;
DROP TABLE analytics_event_old036;

ALTER TABLE analytics_event ADD CONSTRAINT analytics_event_pkey PRIMARY KEY (id, created_at);
CREATE INDEX idx_analytics_type_time ON analytics_event (event_type, created_at DESC);
CREATE INDEX idx_analytics_ws ON analytics_event (workspace_id, created_at DESC);

DO $$
DECLARE
  r record;
BEGIN
  FOR r IN SELECT def FROM _ploykit_mig036_idx ORDER BY idxname LOOP
    EXECUTE r.def;
  END LOOP;
END $$;

-- Re-seed every identity column sequence (id or product x_* identity) to
-- max+1; is_called=false makes the next nextval exactly max(id)+1 and keeps
-- the empty-table fallback at 1.
DO $$
DECLARE
  r record;
  seq text;
BEGIN
  FOR r IN
    SELECT attname FROM pg_attribute
     WHERE attrelid = 'analytics_event'::regclass
       AND attnum > 0
       AND NOT attisdropped
       AND attidentity <> ''
  LOOP
    seq := pg_get_serial_sequence('analytics_event', r.attname);
    IF seq IS NOT NULL THEN
      EXECUTE format(
        'SELECT setval(%L, COALESCE((SELECT MAX(%I) FROM analytics_event), 0) + 1, false)',
        seq, r.attname);
    END IF;
  END LOOP;
END $$;
