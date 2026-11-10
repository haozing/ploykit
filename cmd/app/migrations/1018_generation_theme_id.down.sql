-- down：只回滚列。app.sticker_claim_generation 不回滚到 1010 形状（开发期
-- 无回滚义务，照 1017 down 的弃兼容口径；函数多返回一列对旧调用方只多不坏，
-- 且 down 后函数体仍引用 theme_id 会直接报错，回滚函数无意义）。
ALTER TABLE generations DROP COLUMN IF EXISTS theme_id;
