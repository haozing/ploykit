-- Product migration 1019: RLS-safe backfill of task.quota_released_at for
-- pre-1018 soft-deleted tasks, plus compensation for the monthly counter
-- over-release caused by the broken 1018 backfill.
--
-- Why 1018 did not work: 1007 enables FORCE ROW LEVEL SECURITY on task, with
-- the policy keyed on app.workspace_id(). 1018's bare
--   UPDATE task SET quota_released_at = removed_at WHERE removed_at IS NOT NULL ...
-- ran without setting the tenant GUC, so on any non-superuser / NOBYPASSRLS
-- role the policy filtered every row out: the UPDATE matched 0 rows and
-- pgmigrate still recorded 1018 as applied. The pending-release sweep then
-- treated every historical soft-deleted task as an unreleased combined
-- admission, fell back to a current-period decrement and lowered
-- quota_counter.used a second time for charges the legacy delete path had
-- already released.
--
-- 1) Backfill, per workspace with a transaction-local tenant GUC, only rows
--    that existed before 1018 ran (removed_at <= 1018's applied_at boundary)
--    and predate combined admission (no quota_credit_op 'task_create:<id>'
--    combined row). Those rows were already refunded by the legacy release
--    path and must not be released again; post-1018 failed releases keep
--    quota_released_at NULL for the retry sweep.
-- 2) Compensation for workspaces where the buggy sweep already marked such a
--    row and wrote the fallback release op: give back the extra decrement on
--    the counter period the fallback hit (derived from the release op's UTC
--    month), guarded by a per-(workspace, period) marker row so re-running
--    the migration cannot double-compensate. A counter already clamped to 0
--    is left at 0 (the original pre-decrement usage is unrecoverable; adding
--    the full amount back would over-charge a workspace that had no usage).
DO $$
DECLARE
    ws record;
    cutoff timestamptz;
    polluted record;
BEGIN
    SELECT applied_at INTO cutoff
    FROM schema_migrations
    WHERE version = '1018_task_video_release_idem'
       OR version = '1018'
       OR version LIKE '1018\_%'
    ORDER BY applied_at
    LIMIT 1;

    -- 1) Backfill per tenant: FORCE RLS needs app.workspace_id set.
    FOR ws IN SELECT id::text AS ws_id FROM workspace LOOP
        PERFORM set_config('app.workspace_id', ws.ws_id, true);
        UPDATE task t
        SET quota_released_at = t.removed_at
        WHERE t.removed_at IS NOT NULL
          AND t.quota_released_at IS NULL
          AND (cutoff IS NULL OR t.removed_at <= cutoff)
          AND NOT EXISTS (
              SELECT 1 FROM quota_credit_op o
              WHERE o.workspace_id = t.workspace_id
                AND o.idem_key = 'task_create:' || t.id::text
                AND o.kind = 'combined'
          );
    END LOOP;

    -- 2) Compensate already-over-released counters.
    FOR ws IN SELECT id::text AS ws_id FROM workspace LOOP
        PERFORM set_config('app.workspace_id', ws.ws_id, true);
        FOR polluted IN
            SELECT t.workspace_id AS workspace_id,
                   to_char(timezone('UTC', o.created_at), 'YYYY-MM') AS period,
                   count(*)::bigint AS n
            FROM task t
            JOIN quota_credit_op o
              ON o.workspace_id = t.workspace_id
             AND o.idem_key = 'task_create:' || t.id::text || ':release'
             AND o.kind = 'combined_release'
            WHERE t.removed_at IS NOT NULL
              AND t.quota_released_at IS NOT NULL
              AND (cutoff IS NULL OR t.removed_at <= cutoff)
              AND o.result->>'plan_released' = '1'
              AND NOT EXISTS (
                  SELECT 1 FROM quota_credit_op c
                  WHERE c.workspace_id = t.workspace_id
                    AND c.idem_key = 'task_create:' || t.id::text
                    AND c.kind = 'combined'
              )
            GROUP BY t.workspace_id, 2
        LOOP
            IF NOT EXISTS (
                SELECT 1 FROM quota_credit_op m
                WHERE m.workspace_id = polluted.workspace_id
                  AND m.idem_key = 'migration:1019:task_release_compensation:' || polluted.period
            ) THEN
                UPDATE quota_counter
                SET used = used + polluted.n, updated_at = now()
                WHERE workspace_id = polluted.workspace_id
                  AND period = polluted.period
                  AND counter_key = 'tasks_monthly'
                  AND used > 0;
                INSERT INTO quota_credit_op (workspace_id, idem_key, kind, quota_key, result)
                VALUES (
                    polluted.workspace_id,
                    'migration:1019:task_release_compensation:' || polluted.period,
                    'migration_compensation',
                    'tasks_monthly',
                    jsonb_build_object('period', polluted.period, 'units', polluted.n)
                )
                ON CONFLICT (workspace_id, idem_key) DO NOTHING;
            END IF;
        END LOOP;
    END LOOP;

    PERFORM set_config('app.workspace_id', '', true);
END $$;
