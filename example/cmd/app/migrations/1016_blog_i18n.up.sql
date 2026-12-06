-- 1016_blog_i18n.up.sql
-- AI-first blog: i18n + tags + 301-ready identity.
-- Product migration (>=1001); framework migrations 001-999 untouched.
--
-- Order matters. New columns are added first (id identity backfills existing
-- rows); legacy rows are then marked published because before this migration
-- blog_post had no drafts. Only after that does the status default fall back
-- to 'draft', so a future insert that forgets status can never go live.

-- 1) Columns.
ALTER TABLE blog_post ADD COLUMN id bigint GENERATED ALWAYS AS IDENTITY;
ALTER TABLE blog_post ADD COLUMN status          text        NOT NULL DEFAULT 'draft';
ALTER TABLE blog_post ADD COLUMN seo_title       text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN keywords        text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN description     text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN cover_url       text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN tags            text[]      NOT NULL DEFAULT '{}';
ALTER TABLE blog_post ADD COLUMN body_format     text        NOT NULL DEFAULT 'markdown';
ALTER TABLE blog_post ADD COLUMN lang            text        NOT NULL DEFAULT 'zh-CN';
ALTER TABLE blog_post ADD COLUMN translation_key text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN source          text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN external_id     text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN content_hash    text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN redirect_from   text[]      NOT NULL DEFAULT '{}';
ALTER TABLE blog_post ADD COLUMN updated_at      timestamptz NOT NULL DEFAULT now();
ALTER TABLE blog_post ADD COLUMN published_at    timestamptz;

-- 2) Legacy rows: every row written before this migration was public.
UPDATE blog_post SET status = 'published';
ALTER TABLE blog_post ALTER COLUMN status SET DEFAULT 'draft';

-- lang is always passed explicitly by the application from here on; dropping
-- the DB default keeps the schema from drifting from BLOG_DEFAULT_LANG.
UPDATE blog_post SET lang = 'zh-CN' WHERE lang = '';
ALTER TABLE blog_post ALTER COLUMN lang DROP DEFAULT;

UPDATE blog_post SET published_at = created_at WHERE published_at IS NULL;
UPDATE blog_post SET description = excerpt WHERE description = '' AND excerpt <> '';

-- The two demo rows predate the source column; marking them 'seed' lets the
-- seed's backfill (WHERE source='seed' AND tags='{}') reach them exactly once.
UPDATE blog_post SET source = 'seed'
WHERE source = '' AND slug IN ('hello-renderx', 'quickjs-inside');

-- 3) Identity: slug PK -> id PK + UNIQUE(lang, slug), so translations may
--    share a slug across languages.
ALTER TABLE blog_post DROP CONSTRAINT blog_post_pkey;
ALTER TABLE blog_post ADD CONSTRAINT blog_post_pkey PRIMARY KEY (id);
ALTER TABLE blog_post ADD CONSTRAINT blog_post_lang_slug_key UNIQUE (lang, slug);

ALTER TABLE blog_post
  ADD CONSTRAINT blog_post_status_check CHECK (status IN ('draft', 'published')),
  ADD CONSTRAINT blog_post_lang_check CHECK (lang ~ '^[a-z]{2,8}(-[A-Z]{2,8})?$'),
  ADD CONSTRAINT blog_post_slug_check CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(slug) <= 120),
  ADD CONSTRAINT blog_post_body_format_check CHECK (body_format IN ('markdown', 'html')),
  ADD CONSTRAINT blog_post_tags_check CHECK (cardinality(tags) <= 8),
  ADD CONSTRAINT blog_post_redirect_check CHECK (cardinality(redirect_from) <= 16),
  ADD CONSTRAINT blog_post_external_check CHECK (char_length(external_id) <= 128),
  ADD CONSTRAINT blog_post_translation_check CHECK (char_length(translation_key) <= 128);

CREATE INDEX blog_post_public_idx ON blog_post (lang, status, published_at DESC);
CREATE INDEX blog_post_tags_idx   ON blog_post USING GIN (tags);

-- Idempotency is per principal: source is pat:<PATID> or admin:<userID>.
-- Without it two agents sharing one external_id would overwrite each other.
CREATE UNIQUE INDEX blog_post_external_uidx
  ON blog_post (source, external_id, lang) WHERE external_id <> '';

CREATE UNIQUE INDEX blog_post_translation_uidx
  ON blog_post (translation_key, lang) WHERE translation_key <> '';

-- 4) Slug 301 map: old slug -> current slug, per language.
CREATE TABLE blog_redirect (
  lang       text        NOT NULL,
  from_slug  text        NOT NULL,
  to_slug    text        NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (lang, from_slug),
  CONSTRAINT blog_redirect_lang_check CHECK (lang ~ '^[a-z]{2,8}(-[A-Z]{2,8})?$'),
  CONSTRAINT blog_redirect_from_check CHECK (from_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(from_slug) <= 120),
  CONSTRAINT blog_redirect_to_check CHECK (to_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(to_slug) <= 120)
);
CREATE INDEX blog_redirect_to_idx ON blog_redirect (lang, to_slug);
