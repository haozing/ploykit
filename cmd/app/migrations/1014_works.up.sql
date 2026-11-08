-- 用户作品域三表（docs/12-site-pages-and-api-answer.md §5.2 表结构草案 + §5.3）。
-- 编号说明：文档落地轮草案提及的 1011 已被 sticker 域占用，1013 已被
-- dynamic_items（docs/10 v2）占用，产品迁移按目录最大号顺延，故为 1014。
-- 与文档草案的差异（实施补充，均为最小必要）：
--   * id 用 uuid（uuidv7，与 generations/tenant 的 uuid 全链口径一致）；
--   * 外键补 ON DELETE 行为：工作区删除级联清理；derived_from 原作删除
--     SET NULL——谱系降级「原作已隐藏」由展示层处理（docs/12 §5.4）；
--   * 补 idx_works_public(visibility, published_at DESC)（gallery 列表主查询）
--     与 idx_works_derived 部分索引（remix 谱系反查），文档 §5.3 未给索引名；
--   * work_likes 以复合 PK (work_id, workspace_id) 幂等——like 以工作区（租户）
--     为单位（与 X-Workspace-Id 租户口径一致），like_count 由域层同事务增减。
-- 隔离模型（与 1008 的 RLS+GUC 不同，实施裁定）：works 域全部请求作用域内
-- 处理，无后台 worker、无跨租户清扫，因此不启用 RLS（gallery 匿名公开查询与
-- workspace GUC 策略天然互斥）；私有路径查询显式携带 workspace_id 谓词，
-- 裸 fetch/<img> 读取通道（带不了 workspace 头）经 app.work_workspace_for_user
-- SECURITY DEFINER 窄口径函数判定成员资格（与 1012 同款），非成员统一 404。
CREATE TABLE IF NOT EXISTS works (
  id             uuid PRIMARY KEY,           -- uuidv7（域层 ids.NewV7 生成）
  workspace_id   uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
  template_id    text,                       -- 来源模板（remix 继承；可空）
  title          text NOT NULL,
  author_display text NOT NULL,              -- 默认「小屋玩家#后4位」，不绑真实身份（§5.2）
  visibility     text NOT NULL DEFAULT 'private',
                 -- private|in_review|public|rejected|removed（状态机集中在
                 -- internal/works/visibility.go 纯函数；public 必经 in_review）
  project_doc    jsonb,                      -- ProjectDoc raw（编辑器契约唯一真源）
  manifest       jsonb,                      -- 导出 manifest raw（展示素材唯一真源）
  cover_key      text,                       -- storagex works/{id}/cover.webp（V2 接生成链，本期可空）
  product_key    text,                       -- storagex works/{id}/product.png（同上）
  tags           jsonb NOT NULL DEFAULT '[]'::jsonb,
  asset_ids      jsonb NOT NULL DEFAULT '[]'::jsonb, -- 派生自 manifest.stickers[]
  derived_from   uuid REFERENCES works(id) ON DELETE SET NULL, -- remix 直接父级
  remix_count    int NOT NULL DEFAULT 0,
  like_count     int NOT NULL DEFAULT 0,
  published_at   timestamptz,                -- 审核通过转 public 时落（审核端点 V2）
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_works_public
  ON works (visibility, published_at DESC);
CREATE INDEX IF NOT EXISTS idx_works_derived
  ON works (derived_from) WHERE derived_from IS NOT NULL;

-- 幂等收藏（docs/12 §5.2：work_likes 幂等）。
CREATE TABLE IF NOT EXISTS work_likes (
  work_id      uuid NOT NULL REFERENCES works(id) ON DELETE CASCADE,
  workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
  created_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (work_id, workspace_id)
);

-- 举报（公开可报，无 workspace 头允许；限频 1/min/IP 在域层内存窗口）。
CREATE TABLE IF NOT EXISTS work_reports (
  id          bigserial PRIMARY KEY,
  work_id     uuid NOT NULL REFERENCES works(id) ON DELETE CASCADE,
  reason      text NOT NULL,                -- inappropriate|copyright|spam|other
  detail      text,
  reporter_ip text,
  created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_work_reports_work ON work_reports (work_id, id);

-- 产物读取通道（与 1012 同款窄口径 SECURITY DEFINER）：用户 ∈ 作品所属工作区
-- 成员 → 返回 workspace；非成员/不存在 → NULL，调用方统一 404（不泄露存在性）。
CREATE OR REPLACE FUNCTION app.work_workspace_for_user(
  p_work_id uuid, p_user_id uuid)
RETURNS uuid
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = pg_catalog
AS $$
  SELECT w.workspace_id
  FROM public.works w
  JOIN public.member m ON m.workspace_id = w.workspace_id
  WHERE w.id = p_work_id AND m.user_id = p_user_id
  LIMIT 1;
$$;
