-- 贴纸生成域租户隔离补强 + 认领租约（2026-11-07 审计 P0-1 / P1-4 / P1-5）。
--
-- 背景：dev 库角色 pk 是 superuser+BYPASSRLS，1008 的 FORCE RLS 对其静默失效；
-- 严格部署（非 BYPASSRLS 应用角色）下 worker 服务通道的跨租户查询
-- （claimTask / sweep）会被 RLS 过滤成 0 行、任务永远无法执行。本迁移给出两个
-- 合法服务面 + 租约列：
--
--   1. 认领/清扫是唯一的跨租户合法操作（worker 事先不知道任务属于哪个工作区，
--      无法先设 app.workspace_id GUC），收敛为两个 SECURITY DEFINER 函数。
--      函数体是窄口径的原子 UPDATE / 白名单 SELECT，绕 RLS 的面只有这两条
--      固定形状的语句；其余全部服务查询走租户 GUC 通道（pg.TenantExec 等），
--      用户通道一律显式 workspace_id 谓词（代码层，双保险）。
--      注意：函数属主 = 执行迁移的角色。严格部署中迁移应由特权角色执行，
--      应用角色（NOBYPASSRLS）仅经 EXECUTE 调用（默认授权 PUBLIC EXECUTE）。
--
--   2. claimed_by / claimed_at 认领租约：generating/cutting 只有租约过期
--      （或属同一 worker）才可被重新认领，杜绝双实例双跑双计费（P1-4）；
--      周期清扫把「租约过期的 generating/cutting」纳入重投（P1-5）。

ALTER TABLE generations ADD COLUMN IF NOT EXISTS claimed_by text;
ALTER TABLE generations ADD COLUMN IF NOT EXISTS claimed_at timestamptz;

-- 认领（P1-4）：pending 恒可认领；generating/cutting 仅租约过期/无主/本人可认领。
-- 单条原子 UPDATE，天然防两实例同时认领（行锁串行化）。
CREATE OR REPLACE FUNCTION app.sticker_claim_generation(
  p_task_id text, p_worker text, p_lease interval)
RETURNS TABLE (workspace_id uuid, template_id text, style_id text, reservation_id text)
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog
AS $$
  UPDATE public.generations g
     SET status = 'generating', claimed_by = p_worker, claimed_at = now()
   WHERE g.id = p_task_id
     AND ( g.status = 'pending'
        OR (g.status IN ('generating', 'cutting')
            AND (g.claimed_by = p_worker OR g.claimed_by IS NULL
                 OR g.claimed_at IS NULL OR g.claimed_at < now() - p_lease)) )
  RETURNING g.workspace_id, g.template_id, g.style_id, COALESCE(g.reservation_id, '');
$$;

-- 清扫候选（P1-5）：pending 恒在列；generating/cutting 仅租约过期/无主/本人
-- （本人 = 进程重启后凭持久化 worker id 立即续跑自己的崩溃任务）。
CREATE OR REPLACE FUNCTION app.sticker_sweep_candidates(
  p_worker text, p_lease interval, p_limit int)
RETURNS TABLE (id text)
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog
AS $$
  SELECT g.id FROM public.generations g
   WHERE g.status = 'pending'
      OR (g.status IN ('generating', 'cutting')
          AND (g.claimed_by = p_worker OR g.claimed_by IS NULL
               OR g.claimed_at IS NULL OR g.claimed_at < now() - p_lease))
   ORDER BY g.created_at
   LIMIT LEAST(p_limit, 500);
$$;

GRANT EXECUTE ON FUNCTION app.sticker_claim_generation(text, text, interval) TO PUBLIC;
GRANT EXECUTE ON FUNCTION app.sticker_sweep_candidates(text, interval, int) TO PUBLIC;
