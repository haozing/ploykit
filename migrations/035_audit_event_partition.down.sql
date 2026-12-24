-- 035_audit_event_partition.down.sql

LOCK TABLE audit_event IN ACCESS EXCLUSIVE MODE;

-- Pre-flight compatibility guard (C-048): rolling back also rebuilds the
-- table and drops the partitioned one. Product x_* columns and their data
-- are carried over by CREATE TABLE ... LIKE below; plain product indexes
-- are captured and recreated after the swap; objects that cannot be carried
-- over losslessly abort while the transaction still holds the original.
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(tgname, ', ') INTO bad
    FROM pg_trigger
   WHERE tgrelid = 'audit_event'::regclass AND NOT tgisinternal;
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 035 down: audit_event has trigger(s) (%) that the rebuild cannot migrate losslessly; drop them before rolling back and recreate them afterwards', bad;
  END IF;

  SELECT string_agg(conname, ', ') INTO bad
    FROM pg_constraint
   WHERE contype = 'f'
     AND (conrelid = 'audit_event'::regclass OR confrelid = 'audit_event'::regclass);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 035 down: audit_event has foreign key constraint(s) (%) that the rebuild cannot migrate losslessly', bad;
  END IF;

  SELECT string_agg(conname, ', ') INTO bad
    FROM pg_constraint
   WHERE conrelid = 'audit_event'::regclass
     AND contype IN ('p', 'u', 'x')
     AND NOT (contype = 'p' AND conname = 'audit_event_pkey');
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 035 down: audit_event has constraint(s) (%) that the rebuild cannot migrate losslessly; drop them before rolling back and recreate them afterwards', bad;
  END IF;

  SELECT string_agg(rulename, ', ') INTO bad
    FROM pg_rewrite
   WHERE ev_class = 'audit_event'::regclass AND rulename <> '_RETURN';
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'migration 035 down: audit_event has rewrite rule(s) (%) that the rebuild cannot migrate losslessly', bad;
  END IF;

  IF (SELECT relrowsecurity OR relforcerowsecurity FROM pg_class WHERE oid = 'audit_event'::regclass)
     OR EXISTS (SELECT 1 FROM pg_policy WHERE polrelid = 'audit_event'::regclass) THEN
    RAISE EXCEPTION 'migration 035 down: audit_event has row level security enabled or policies that the rebuild cannot migrate losslessly';
  END IF;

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
    RAISE EXCEPTION 'migration 035 down: sequence(s) (%) owned by audit_event columns would be dropped with the old table; detach or convert them before rolling back', bad;
  END IF;
END $$;

CREATE TEMP TABLE _ploykit_mig035_down_idx ON COMMIT DROP AS
SELECT i.relname AS idxname, regexp_replace(pg_get_indexdef(ix.indexrelid), ' ON ONLY ', ' ON ') AS def
  FROM pg_index ix
  JOIN pg_class i ON i.oid = ix.indexrelid
 WHERE ix.indrelid = 'audit_event'::regclass
   AND i.relname NOT IN ('audit_event_pkey', 'idx_audit_ws_time', 'idx_audit_action', 'idx_audit_created', 'idx_audit_actor_time')
   AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = ix.indexrelid);

CREATE TABLE audit_event_plain (
  LIKE audit_event INCLUDING DEFAULTS INCLUDING CONSTRAINTS INCLUDING GENERATED INCLUDING IDENTITY INCLUDING COMMENTS
);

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
  EXECUTE 'INSERT INTO audit_event_plain (' || cols || ')' || override ||
          ' SELECT ' || cols || ' FROM audit_event';
END $$;

ALTER TABLE audit_event RENAME TO audit_event_old035;
ALTER TABLE audit_event_plain RENAME TO audit_event;
DROP TABLE audit_event_old035;

ALTER TABLE audit_event ADD CONSTRAINT audit_event_pkey PRIMARY KEY (id);
CREATE INDEX idx_audit_ws_time ON audit_event (workspace_id, created_at DESC);
CREATE INDEX idx_audit_action ON audit_event (action, created_at DESC);
CREATE INDEX idx_audit_created ON audit_event (created_at DESC);
CREATE INDEX idx_audit_actor_time ON audit_event (actor_id, created_at DESC);

DO $$
DECLARE
  r record;
BEGIN
  FOR r IN SELECT def FROM _ploykit_mig035_down_idx ORDER BY idxname LOOP
    EXECUTE r.def;
  END LOOP;
END $$;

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
