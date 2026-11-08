-- 动态物品规划与识图命名（docs/10 v2 §6）：
-- generations 带"本次任务的风格来源"；图纸带计划快照；贴纸带规划描述与最终命名。
ALTER TABLE generations
  ADD COLUMN IF NOT EXISTS style_source text NOT NULL DEFAULT 'template', -- template|preset:<cardId>|custom
  ADD COLUMN IF NOT EXISTS style_brief text;                              -- 自定义风格原文（custom 时）

ALTER TABLE generation_sheets
  ADD COLUMN IF NOT EXISTS planned_items JSONB; -- S1 计划快照 [{desc_en,label_zh}]

ALTER TABLE generation_stickers
  ADD COLUMN IF NOT EXISTS planned_desc text,                  -- 该槽位规划描述
  ADD COLUMN IF NOT EXISTS label text,                         -- 最终展示名（识图回填；空=planned）
  ADD COLUMN IF NOT EXISTS label_source text NOT NULL DEFAULT 'planned'; -- recognized|planned
