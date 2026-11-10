-- 统一模板域 themes 表（2026-11-10 架构重构，ADR：docs/adr-themes-db-2026-11-10.md；
-- DDL 逐字照 internal/theme/model.go 尾部契约誊写）。
--
-- 真源切分：结构化内容（清单/规划/编辑器文档/状态）真源 = 本表；二进制资产
-- （PNG/og）真源 = 盘上 assets/templates/<id>/（id 键控，build 期 sync 导出静态
-- 缓存）。URL 全域 id 寻址（?template=<id> / ?task=<taskId>），?project= 退役。
-- 「公共 vs 私有」不再是两套存储：统一为 workspace_id 是否 NULL + status；
-- 「晋升」= UPDATE workspace_id=NULL, status='published'，不再是搬文件。
--
-- user_themes（迁移 1016）退役：开发期弃兼容，本迁移直接 DROP（down 不恢复，
-- 见 down.sql 头注释）。旧 ThemeSpec 结构不变（internal/theme/spec.go 是活文件），
-- 用户行的 spec 语义原样迁入新表，无生产数据、无搬运脚本。
--
-- app.workspace_id() 行为核验（决定 RLS 策略形状——能否单条合并）：
--   函数体（1008 定义，本迁移不重建）：
--     SELECT nullif(current_setting('app.workspace_id', true), '')::uuid
--   current_setting(..., true) = missing_ok 语义：GUC 未设返回 NULL 不报错
--   （dev 库实测确认，2026-11-10）；GUC 设过又清空时返回 ''，nullif 归 NULL。
--   故匿名上下文（无 GUC）里 workspace_id = app.workspace_id() 恒为 NULL
--   （三值逻辑下非 true），公开匿名读可以与租户隔离合并为**单条** USING 策略，
--   无需拆两条。
--
-- 代码层纪律照 1010 双保险：应用侧工作区读写一律走 pg.TenantExec/TenantScan/
-- WithTenant（设 app.workspace_id GUC）且 SQL 显式带 workspace_id 谓词，不单点
-- 押注 RLS（dev 库角色 pk 是 superuser+BYPASSRLS，FORCE RLS 静默失效）；
-- 匿名公开读（ListPublished/GetPublic）走无 GUC 普通连接，RLS 严格部署下由
-- USING 第一支放行公开行。
CREATE TABLE IF NOT EXISTS themes (
  id           text PRIMARY KEY,
  workspace_id uuid REFERENCES workspace(id) ON DELETE CASCADE,
  source       text NOT NULL CHECK (source IN ('builtin','user')),
  status       text NOT NULL DEFAULT 'published' CHECK (status IN ('draft','review','published')),
  name         text NOT NULL,
  source_text  text NOT NULL DEFAULT '',
  manifest     jsonb NOT NULL DEFAULT '{}'::jsonb,
  spec         jsonb,
  project_doc  jsonb,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now()
);

-- 工作区列表主查询（新主题在前，DESC；部分索引只覆盖租户行）。
CREATE INDEX IF NOT EXISTS idx_themes_ws_created
  ON themes(workspace_id, created_at DESC) WHERE workspace_id IS NOT NULL;
-- 全局公开列表/详情（workspace_id IS NULL AND status='published'）。
CREATE INDEX IF NOT EXISTS idx_themes_published
  ON themes(status) WHERE workspace_id IS NULL;

-- 可见性唯一规则（契约）：行可见 ⇔ (workspace_id IS NULL AND status='published')
-- OR workspace_id = 当期工作区。单条策略同时承担匿名公开读（无 GUC，第二支恒
-- NULL）与租户读写（GUC 命中第二支）。SELECT 端 builtin 种子插入（NULL +
-- published）在 WITH CHECK 第一支恒通过，无 GUC 的服务通道也能种入。
ALTER TABLE themes ENABLE ROW LEVEL SECURITY;
ALTER TABLE themes FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS p_themes_visibility ON themes;
CREATE POLICY p_themes_visibility ON themes
  USING      ((workspace_id IS NULL AND status = 'published')
              OR workspace_id = (select app.workspace_id()))
  WITH CHECK ((workspace_id IS NULL AND status = 'published')
              OR workspace_id = (select app.workspace_id()));

-- 开发期弃兼容：user_themes（1016）退役，直接 DROP（down 不恢复，见 down.sql）。
DROP TABLE IF EXISTS user_themes;
