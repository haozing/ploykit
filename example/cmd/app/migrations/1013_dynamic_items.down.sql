ALTER TABLE generations DROP COLUMN IF EXISTS style_source;
ALTER TABLE generations DROP COLUMN IF EXISTS style_brief;
ALTER TABLE generation_sheets DROP COLUMN IF EXISTS planned_items;
ALTER TABLE generation_stickers DROP COLUMN IF EXISTS planned_desc;
ALTER TABLE generation_stickers DROP COLUMN IF EXISTS label;
ALTER TABLE generation_stickers DROP COLUMN IF EXISTS label_source;
