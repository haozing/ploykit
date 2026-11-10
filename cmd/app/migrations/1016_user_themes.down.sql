-- 完整回滚：策略与 RLS 开关依附于表，DROP TABLE 一并移除
-- （与 1008_sticker_generations.down.sql 同款口径）。
DROP TABLE IF EXISTS user_themes;
