-- 产物读取守卫（docs/09 §11）：manifest / project_doc / stickers 三条产物 GET
-- 由浏览器 <img>/裸 fetch 消费，无法携带 X-Workspace-Id 头（wsMW 会 400）。
-- 改判「会话用户 ∈ 任务所属工作区成员」：SECURITY DEFINER 窄口径（绕 RLS 面
-- 仅此一条固定语句，与 1010 的 claim/sweep 同模式），隔离强度不变——
-- 非成员与不存在一律 false，调用方统一映射 404（不泄露任务存在性）。
CREATE OR REPLACE FUNCTION app.sticker_user_can_read_task(
  p_task_id text, p_user_id uuid)
RETURNS boolean
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog
AS $$
  SELECT EXISTS (
    SELECT 1 FROM public.generations g
    JOIN public.member m ON m.workspace_id = g.workspace_id
    WHERE g.id = p_task_id AND m.user_id = p_user_id
  );
$$;
