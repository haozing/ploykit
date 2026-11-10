-- 用户自定义主题域（docs/template-themes-art-prompt-2026-11-09.md §5.6 用户自定义
-- 主题流 + 裁决 5 存储边界：公共模板 = assets 文件，用户私有主题 = 数据库）。
-- 用户一句话主题 → 分析器产出 ThemeSpec（internal/theme/spec.go）→ 落库本表
-- （每工作区隔离）→ REST 增删查。表风格照 1008 sticker_generations：text 主键
-- （uuidv7 文本，域层 ids.NewV7 生成）+ workspace 外键级联；编号按目录最大号
-- 顺延（1015 → 1016）。
-- spec 用 jsonb：分析产物 ThemeSpec（v1）唯一真源，结构层字段（5 张图纸布局 /
-- class / orientation）由域层固定布局写死，越界在写入前已被分析器校验拒绝。
CREATE TABLE IF NOT EXISTS user_themes (
  id           text PRIMARY KEY,           -- uuidv7 文本（域层 ids.NewV7 生成）
  workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
  name         text NOT NULL,              -- 主题展示名（spec.name 落库冗余，列表免拆 spec）
  source_text  text NOT NULL,              -- 用户原始输入（≤500，域层截断纪律）
  spec         jsonb NOT NULL,             -- ThemeSpec JSON（internal/theme/spec.go，v1）
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now()
);

-- 列表主查询：当前 workspace 的主题，created_at DESC（新主题在前）。
CREATE INDEX IF NOT EXISTS idx_user_themes_ws_created
  ON user_themes (workspace_id, created_at DESC);

-- 租户隔离：与 1008 同款 GUC 策略（app.workspace_id() 函数由 1008 创建，此处
-- 不重建）。代码层一律另带显式 workspace_id 谓词（1010 头注释的双保险纪律
-- ——dev 库 superuser+BYPASSRLS 会令 FORCE RLS 静默失效，不单点押注 RLS）。
ALTER TABLE user_themes ENABLE ROW LEVEL SECURITY;
ALTER TABLE user_themes FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS p_user_themes_tenant_isolation ON user_themes;
CREATE POLICY p_user_themes_tenant_isolation ON user_themes
  USING      (workspace_id = (select app.workspace_id()))
  WITH CHECK (workspace_id = (select app.workspace_id()));
