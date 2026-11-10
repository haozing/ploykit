-- Phase 2 管线回写链（2026-11-10，契约 internal/theme/model.go「迁移 1018」段）：
-- generations 增 theme_id——生成任务绑定用户主题（source=user 的 themes 行），
-- worker 认领后凭它把 BuildProjectDoc 产物经 ThemeDocSink 直写回 themes 行
-- （source=user, status=review，闭环到「可晋升」）。
--
-- 认领函数照 1010 原函数体逐字扩展：RETURNS TABLE 增 theme_id text、
-- RETURNING 增 g.theme_id（旧行/未绑定主题的任务为 NULL，Go 侧 COALESCE 归
-- 空串）。其余（租约条件、SECURITY DEFINER、search_path）一字未动。
--
-- 注意 CREATE OR REPLACE 不能改既有函数的返回形状（42P13 cannot change return
-- type of existing function，dev 库实测）——先 DROP 再 CREATE。两者在同一迁移
-- 事务内原子生效；DROP 同时撤销权限，故 GRANT 照 1010 口径重授。
ALTER TABLE generations ADD COLUMN IF NOT EXISTS theme_id text;

DROP FUNCTION IF EXISTS app.sticker_claim_generation(text, text, interval);

CREATE FUNCTION app.sticker_claim_generation(
  p_task_id text, p_worker text, p_lease interval)
RETURNS TABLE (workspace_id uuid, template_id text, style_id text, reservation_id text, theme_id text)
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
  RETURNING g.workspace_id, g.template_id, g.style_id, COALESCE(g.reservation_id, ''), g.theme_id;
$$;

GRANT EXECUTE ON FUNCTION app.sticker_claim_generation(text, text, interval) TO PUBLIC;
