-- 056_content.up.sql
-- Framework content domain (optional): collection-scoped entries with drafts,
-- translations, tags, 301 slugs, templates and page data.
--
-- Framework migration (001-999): products extend through migrations >=1001 and
-- must not drop/alter framework columns; product-added columns on content_entry
-- must be prefixed x_ (AGENTS.md adapter/extension-column contract).
--
-- translation_key semantics (audit #5): NULL means "no translation group"; an
-- empty string is treated as "none" too and normalized to NULL by the write
-- layer. The partial unique index excludes both NULL and '', so a second entry
-- without a translation group never collides with the first.

CREATE TABLE content_entry (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    collection      text NOT NULL,
    slug            text NOT NULL,
    lang            text NOT NULL,
    translation_key text,
    status          text NOT NULL DEFAULT 'draft',
    title           text NOT NULL,
    excerpt         text NOT NULL DEFAULT '',
    content         text NOT NULL DEFAULT '',
    body_format     text NOT NULL DEFAULT 'markdown',
    seo_title       text NOT NULL DEFAULT '',
    keywords        text NOT NULL DEFAULT '',
    description     text NOT NULL DEFAULT '',
    cover_url       text NOT NULL DEFAULT '',
    tags            text[] NOT NULL DEFAULT '{}',
    template        text NOT NULL DEFAULT 'article',
    data            jsonb NOT NULL DEFAULT '{}'::jsonb,
    source          text NOT NULL DEFAULT '',
    external_id     text NOT NULL DEFAULT '',
    content_hash    text NOT NULL DEFAULT '',
    redirect_from   text[] NOT NULL DEFAULT '{}',
    published_at    timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (collection, lang, slug),
    CONSTRAINT content_entry_collection_check CHECK (collection ~ '^[a-z0-9][a-z0-9_-]*$' AND char_length(collection) <= 64),
    CONSTRAINT content_entry_status_check CHECK (status IN ('draft', 'published')),
    CONSTRAINT content_entry_lang_check CHECK (lang ~ '^[a-z]{2,8}(-[A-Z]{2,8})?$'),
    CONSTRAINT content_entry_slug_check CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(slug) <= 120),
    CONSTRAINT content_entry_body_format_check CHECK (body_format IN ('markdown', 'html')),
    CONSTRAINT content_entry_tags_check CHECK (cardinality(tags) <= 8),
    CONSTRAINT content_entry_redirect_check CHECK (cardinality(redirect_from) <= 16),
    CONSTRAINT content_entry_external_check CHECK (char_length(external_id) <= 128),
    CONSTRAINT content_entry_translation_check CHECK (char_length(translation_key) <= 128),
    CONSTRAINT content_entry_template_check CHECK (template <> '' AND char_length(template) <= 64)
);

-- Idempotent ingest is keyed per (collection, source, external_id, lang):
-- two principals that happen to pick the same external_id never overwrite
-- each other's drafts, and the same external_id is independent per collection.
CREATE UNIQUE INDEX uq_content_entry_source
    ON content_entry (collection, source, external_id, lang)
    WHERE external_id <> '';

CREATE UNIQUE INDEX uq_content_entry_translation
    ON content_entry (collection, translation_key, lang)
    WHERE translation_key IS NOT NULL AND translation_key <> '';

CREATE INDEX idx_content_entry_pub
    ON content_entry (collection, lang, status, published_at DESC);
CREATE INDEX idx_content_entry_tags ON content_entry USING gin (tags);

-- Slug 301 map: old slug -> current slug, per collection and language.
CREATE TABLE content_redirect (
    collection text        NOT NULL,
    lang       text        NOT NULL,
    from_slug  text        NOT NULL,
    to_slug    text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (collection, lang, from_slug),
    CONSTRAINT content_redirect_collection_check CHECK (collection ~ '^[a-z0-9][a-z0-9_-]*$' AND char_length(collection) <= 64),
    CONSTRAINT content_redirect_lang_check CHECK (lang ~ '^[a-z]{2,8}(-[A-Z]{2,8})?$'),
    CONSTRAINT content_redirect_from_check CHECK (from_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(from_slug) <= 120),
    CONSTRAINT content_redirect_to_check CHECK (to_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(to_slug) <= 120)
);
CREATE INDEX idx_content_redirect_to ON content_redirect (collection, lang, to_slug);
