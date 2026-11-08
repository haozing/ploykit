-- 云端项目保存域（2026-11-08 产品目标：用户编辑器项目云端保存——登录墙在
-- 域端点，前端稍后接线）。表风格照 1014 works：uuid 主键（uuidv7，域层
-- ids.NewV7 生成）+ workspace 外键级联；编号按目录最大号顺延（1014 → 1015）。
-- doc 用 jsonb：Postgres jsonb 单值上限 ~255MB，数 MB 级编辑器 ProjectDoc
-- 无虞（域层另有 doc ≤5MB 字段级校验 + /api/v1/projects 6MB body 分档）。
-- 归属语义照 works 的成员模型（workspace 定租户），但收得更紧：owner 定
-- 「本人」——列表/读写一律 owner = 当前用户，同工作区他人与跨工作区访问
-- 统一 404（不泄露存在性，云存档是个人资产而非协作物）。与 1014 实施裁定
-- 一致不启用 RLS：全部请求作用域内处理，私有路径显式携带 workspace_id +
-- owner 双谓词。
CREATE TABLE IF NOT EXISTS projects (
  id           uuid PRIMARY KEY,            -- uuidv7（域层 ids.NewV7 生成）
  workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
  owner        uuid NOT NULL REFERENCES "user"(id), -- 归属：member 模型中的本人
  title        text NOT NULL,
  doc          jsonb NOT NULL,              -- 编辑器 ProjectDoc raw（唯一真源）
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now()
);

-- 列表主查询：当前 workspace 中本人的项目，updated_at DESC（近改在前）。
CREATE INDEX IF NOT EXISTS idx_projects_owner_list
  ON projects (workspace_id, owner, updated_at DESC);
