-- 回滚只删 themes（RLS 开关与策略依附于表，DROP TABLE 一并移除）。
-- 不重建 user_themes：1016 已随统一模板域重构退役（迁移 1017 up 头注释），
-- 开发期无生产数据、无回滚义务；1016 的 down 本身也只 DROP（建表语句在 up），
-- 如需真正回到 1016 形态，重放 1016_user_themes.up.sql 即可。
DROP TABLE IF EXISTS themes;
