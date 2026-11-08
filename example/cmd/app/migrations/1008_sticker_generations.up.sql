-- 贴纸生成任务三表（docs/09-tool-site-dev-plan.md §5.2，sheets 化版本）。
-- 编号说明：文档示例的 1001~1003 在本仓库已被 example 演示域占用
-- （1001_task / 1002_pro_price / 1003_task_softdelete / 1004_blog_post /
-- 1007_rls_demo），产品迁移以目录最大号为准顺延，故从 1008 起编号。
-- 与文档 SQL 的差异（实施补充，均为最小必要）：
--   * workspace_id 用 uuid（框架 workspace.id 是 uuid，文档示意 BIGINT）；
--   * 子表外键补 ON DELETE CASCADE（工作区/任务删除时级联清理）；
--   * generations 增加 reservation_id（quota.Reserve 预留 ID，Settle/Release 结算必需）。
CREATE TABLE IF NOT EXISTS generations (
  id             text PRIMARY KEY,           -- uuidv7 文本（可排序，文档示意 ULID）
  workspace_id   uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
  template_id    text NOT NULL,
  style_id       text NOT NULL,
  status         text NOT NULL DEFAULT 'pending',
                 -- pending|generating|cutting|done|partial|failed|canceled
  manifest       jsonb,                      -- 终态后写入（完成标志，先图后 manifest）
  project_doc    jsonb,                      -- 组装好的 ProjectDoc（编辑器 applyProject 直用）
  reservation_id text,                       -- quota.Reserve(workspaceID,'generations_monthly',1,id,{TTL:1h})
  created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_generations_ws_created
  ON generations (workspace_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_generations_active
  ON generations (status) WHERE status IN ('pending', 'generating', 'cutting');

CREATE TABLE IF NOT EXISTS generation_sheets (
  task_id     text NOT NULL REFERENCES generations(id) ON DELETE CASCADE,
  face        text NOT NULL,                -- left|right|floor
  sheet       int  NOT NULL,                -- 1..4（1=2×3 六宫格，2..4=2×2 四宫格）
  expected    int  NOT NULL,                -- 期望件数 6 或 4
  state       text NOT NULL DEFAULT 'pending', -- pending|generating|cutting|done|failed
  attempt     int  NOT NULL DEFAULT 0,
  gen_task_id text,                         -- hiapi taskId（断点续跑键，由 provider 层维护）
  PRIMARY KEY (task_id, face, sheet)
);

CREATE TABLE IF NOT EXISTS generation_stickers (
  task_id        text NOT NULL REFERENCES generations(id) ON DELETE CASCADE,
  face           text NOT NULL,             -- left|right|floor
  idx            int  NOT NULL,             -- 1..slots（2 位序号见 §5.8 命名 face-idx.png）
  status         text NOT NULL DEFAULT 'missing', -- ok|missing
  file           text,                      -- gen/{taskId}/stickers/{face}-{idx}.png
  thumb          text,                      -- gen/{taskId}/thumbs/{face}-{idx}.png
  wpx            int,
  missing_reason text,                      -- gen_failed|count_mismatch
  PRIMARY KEY (task_id, face, idx)
);

-- 租户隔离：与 1001_task 同款 GUC 策略。子表（generation_sheets /
-- generation_stickers）无 workspace_id 列，只能经 generations 间接访问，
-- 不单开 RLS；跨租户后台清扫（worker sweep）走超级用户/owner 账号语义。
CREATE SCHEMA IF NOT EXISTS app;

CREATE OR REPLACE FUNCTION app.workspace_id() RETURNS uuid
LANGUAGE sql STABLE
AS $$ SELECT nullif(current_setting('app.workspace_id', true), '')::uuid $$;

ALTER TABLE generations ENABLE ROW LEVEL SECURITY;
ALTER TABLE generations FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS p_generations_tenant_isolation ON generations;
CREATE POLICY p_generations_tenant_isolation ON generations
  USING      (workspace_id = (select app.workspace_id()))
  WITH CHECK (workspace_id = (select app.workspace_id()));
