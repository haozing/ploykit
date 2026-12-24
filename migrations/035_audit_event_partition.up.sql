-- 035_audit_event_partition.up.sql

LOCK TABLE audit_event IN ACCESS EXCLUSIVE MODE;

-- Pre-flight compatibility guard (C-048): this migration rebuilds the table
-- and drops the old one, so an object that cannot be carried over losslessly
-- must abort here while the transaction still holds the original table
-- intact. Product x_* columns (with their defaults, identity/generated
-- definitions and data) ARE carried over by CREATE TABLE ... LIKE below;
-- plain product indexes are captured and recreated after the swap.
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(tgname, ', ') INTO bad
    FROM pg_trigger
   WHERE tgrelid = 'audit_event'::regclass AND NOT tgisinternal;
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 035: audit_event has trigger(s) (%) that the partition rebuild cannot migrate losslessly; drop them before upgrading and recreate them afterwards', bad;
  END IF;

  SELECT string_agg(conname, ', ') INTO bad
    FROM pg_constraint
   WHERE contype = 'f'
     AND (conrelid = 'audit_event'::regclass OR confrelid = 'audit_event'::regclass);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 035: audit_event has foreign key constraint(s) (%) that the partition rebuild cannot migrate losslessly', bad;
  END IF;

  SELECT string_agg(conname, ', ') INTO bad
    FROM pg_constraint
   WHERE conrelid = 'audit_event'::regclass
     AND contype IN ('p', 'u', 'x')
     AND NOT (contype = 'p' AND conname = 'audit_event_pkey');
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 035: audit_event has constraint(s) (%) that the partitioned table cannot preserve losslessly (unique constraints on a partitioned table must include created_at); drop them before upgrading and recreate them afterwards', bad;
  END IF;

  SELECT string_agg(rulename, ', ') INTO bad
    FROM pg_rewrite
   WHERE ev_class = 'audit_event'::regclass AND rulename <> '_RETURN';
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 035: audit_event has rewrite rule(s) (%) that the partition rebuild cannot migrate losslessly', bad;
  END IF;

  IF (SELECT relrowsecurity OR relforcerowsecurity FROM pg_class WHERE oid = 'audit_event'::regclass)
     OR EXISTS (SELECT 1 FROM pg_policy WHERE polrelid = 'audit_event'::regclass) THEN
    RAISE EXCEPTION 'migration 035: audit_event has row level security enabled or policies that the partition rebuild cannot migrate losslessly';
  END IF;

  -- SERIAL-style owned sequences are dropped together with the old table.
  -- Identity columns are handled: LIKE INCLUDING IDENTITY creates fresh
  -- sequences and every identity column is re-seeded below.
  SELECT string_agg(c.relname, ', ') INTO bad
    FROM pg_depend d
    JOIN pg_class c ON c.oid = d.objid
   WHERE d.classid = 'pg_class'::regclass
     AND d.refclassid = 'pg_class'::regclass
     AND d.refobjid = 'audit_event'::regclass
     AND d.refobjsubid > 0
     AND d.deptype = 'a'
     AND c.relkind = 'S';
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 035: sequence(s) (%) owned by audit_event columns would be dropped with the old table; detach or convert them before upgrading', bad;
  END IF;
END $$;

-- Capture product-created plain indexes (constraint-backed indexes are
-- excluded; those are guarded above or recreated by this migration) so they
-- can be recreated against the new partitioned table.
CREATE TEMP TABLE _ploykit_mig035_idx ON COMMIT DROP AS
SELECT i.relname AS idxname, regexp_replace(pg_get_indexdef(ix.indexrelid), ' ON ONLY ', ' ON ') AS def
  FROM pg_index ix
  JOIN pg_class i ON i.oid = ix.indexrelid
 WHERE ix.indrelid = 'audit_event'::regclass
   AND i.relname NOT IN ('audit_event_pkey', 'idx_audit_ws_time', 'idx_audit_action', 'idx_audit_created', 'idx_audit_actor_time')
   AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = ix.indexrelid);

-- LIKE carries every product-added x_* column with its type, default,
-- identity/generated definition, NOT NULL and CHECK constraints. Indexes,
-- triggers, foreign keys and RLS are not copied (guarded/captured above).
CREATE TABLE audit_event_part (
  LIKE audit_event INCLUDING DEFAULTS INCLUDING CONSTRAINTS INCLUDING GENERATED INCLUDING IDENTITY INCLUDING COMMENTS
) PARTITION BY RANGE (created_at);

DO $$
DECLARE
  lo_m date;
  hi_m date;
  m date;
BEGIN
  SELECT COALESCE(date_trunc('month', MIN(created_at) AT TIME ZONE 'utc'),
                  date_trunc('month', now() AT TIME ZONE 'utc'))::date
    INTO lo_m FROM audit_event;
  -- Upper bound: max(current month+2, latest existing month) so future-dated
  -- rows (clock drift) still have a partition to land in.
  SELECT GREATEST(
           date_trunc('month', now() AT TIME ZONE 'utc') + interval '2 months',
           COALESCE(date_trunc('month', MAX(created_at) AT TIME ZONE 'utc'),
                    date_trunc('month', now() AT TIME ZONE 'utc')))::date
    INTO hi_m FROM audit_event;
  m := lo_m;
  WHILE m <= hi_m LOOP
    EXECUTE format(
      'CREATE TABLE audit_event_%s PARTITION OF audit_event_part FOR VALUES FROM (''%sT00:00:00+00'') TO (''%sT00:00:00+00'')',
      to_char(m, 'YYYY_MM'), to_char(m, 'YYYY-MM-DD'), to_char(m + interval '1 month', 'YYYY-MM-DD'));
    m := (m + interval '1 month')::date;
  END LOOP;
END $$;

-- Copy every insertable column (dynamic: includes product x_* columns and
-- skips stored generated columns, which PostgreSQL recomputes) and override
-- GENERATED ALWAYS identity values so preserved ids survive the rebuild.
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
   WHERE attrelid = 'audit_event'::regclass
     AND attnum > 0
     AND NOT attisdropped
     AND attgenerated = '';
  IF has_always THEN
    override := ' OVERRIDING SYSTEM VALUE';
  END IF;
  EXECUTE 'INSERT INTO audit_event_part (' || cols || ')' || override ||
          ' SELECT ' || cols || ' FROM audit_event';
END $$;

ALTER TABLE audit_event RENAME TO audit_event_old035;
ALTER TABLE audit_event_part RENAME TO audit_event;
DROP TABLE audit_event_old035;

ALTER TABLE audit_event ADD CONSTRAINT audit_event_pkey PRIMARY KEY (id, created_at);
CREATE INDEX idx_audit_ws_time ON audit_event (workspace_id, created_at DESC);
CREATE INDEX idx_audit_action ON audit_event (action, created_at DESC);
CREATE INDEX idx_audit_created ON audit_event (created_at DESC);
CREATE INDEX idx_audit_actor_time ON audit_event (actor_id, created_at DESC);

-- Recreate captured product indexes against the new table. A unique index
-- that omits the partition key fails here and rolls the whole migration back.
DO $$
DECLARE
  r record;
BEGIN
  FOR r IN SELECT def FROM _ploykit_mig035_idx ORDER BY idxname LOOP
    EXECUTE r.def;
  END LOOP;
END $$;

-- Re-seed every identity column sequence (id or product x_* identity) to
-- max+1 so new rows never collide with preserved values.
DO $$
DECLARE
  r record;
  seq text;
BEGIN
  FOR r IN
    SELECT attname FROM pg_attribute
     WHERE attrelid = 'audit_event'::regclass
       AND attnum > 0
       AND NOT attisdropped
       AND attidentity <> ''
  LOOP
    seq := pg_get_serial_sequence('audit_event', r.attname);
    IF seq IS NOT NULL THEN
      EXECUTE format(
        'SELECT setval(%L, COALESCE((SELECT MAX(%I) FROM audit_event), 0) + 1, false)',
        seq, r.attname);
    END IF;
  END LOOP;
END $$;
