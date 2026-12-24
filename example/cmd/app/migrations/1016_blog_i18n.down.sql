-- 1016_blog_i18n.down.sql
-- NOTE: restoring slug PRIMARY KEY fails if multilingual duplicate slugs exist.
-- Down is for rollback drills on single-language data only.

DROP TABLE IF EXISTS blog_redirect;

DROP INDEX IF EXISTS blog_post_translation_uidx;
DROP INDEX IF EXISTS blog_post_external_uidx;
DROP INDEX IF EXISTS blog_post_tags_idx;
DROP INDEX IF EXISTS blog_post_public_idx;

ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_translation_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_external_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_redirect_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_tags_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_body_format_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_slug_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_lang_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_status_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_lang_slug_key;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_pkey;
ALTER TABLE blog_post ADD CONSTRAINT blog_post_pkey PRIMARY KEY (slug);

ALTER TABLE blog_post
  DROP COLUMN IF EXISTS published_at,
  DROP COLUMN IF EXISTS updated_at,
  DROP COLUMN IF EXISTS redirect_from,
  DROP COLUMN IF EXISTS content_hash,
  DROP COLUMN IF EXISTS external_id,
  DROP COLUMN IF EXISTS source,
  DROP COLUMN IF EXISTS translation_key,
  DROP COLUMN IF EXISTS lang,
  DROP COLUMN IF EXISTS body_format,
  DROP COLUMN IF EXISTS tags,
  DROP COLUMN IF EXISTS cover_url,
  DROP COLUMN IF EXISTS description,
  DROP COLUMN IF EXISTS keywords,
  DROP COLUMN IF EXISTS seo_title,
  DROP COLUMN IF EXISTS status,
  DROP COLUMN IF EXISTS id;
