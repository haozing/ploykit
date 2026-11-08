-- 产物读取通道第二段（衔接 1011 的布尔守卫）：成员 → 返回任务所属 workspace。
-- stickerPNG 需要该 workspace 设租户 GUC 后查 generation_stickers（generations
-- 表 FORCE RLS，无 GUC 的 join 会先被 RLS 滤空）；ProtectUploads 用它替换
-- 头依赖的 workspace 来源。非成员/不存在 → NULL，调用方统一 404。
CREATE OR REPLACE FUNCTION app.sticker_task_workspace_for_user(
  p_task_id text, p_user_id uuid)
RETURNS uuid
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog
AS $$
  SELECT g.workspace_id
  FROM public.generations g
  JOIN public.member m ON m.workspace_id = g.workspace_id
  WHERE g.id = p_task_id AND m.user_id = p_user_id
  LIMIT 1;
$$;
