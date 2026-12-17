-- 058_user_attribution.up.sql
-- First-touch attribution persistence (framework migration, 001-999).
--
-- One row per user: the user_id primary key enforces the unique constraint
-- that makes RecordFirstTouch idempotent (INSERT ... ON CONFLICT (user_id)
-- DO NOTHING; first write wins, later visits never overwrite the first touch).
-- The row is user-scoped rather than workspace-scoped: a user's first
-- marketing touch precedes account/workspace creation, and the funnel joins
-- across user_id. No identity-domain coupling exists at the Go layer; the FK
-- lives only in SQL and cascades with the account purge lifecycle.
--
-- Fields mirror platform/attribution.FirstTouch (length bounds match the Go
-- parser whitelist). Raw query strings, client IP addresses and user agents
-- are never stored. landing_path is path-only (no query/fragment);
-- referrer_host is a normalized hostname (no scheme/path/query).
CREATE TABLE user_attribution (
    user_id       uuid PRIMARY KEY REFERENCES "user"(id) ON DELETE CASCADE,
    source        text NOT NULL DEFAULT '',
    medium        text NOT NULL DEFAULT '',
    campaign      text NOT NULL DEFAULT '',
    term          text NOT NULL DEFAULT '',
    content       text NOT NULL DEFAULT '',
    gclid         text NOT NULL DEFAULT '',
    landing_path  text NOT NULL DEFAULT '',
    referrer_host text NOT NULL DEFAULT '',
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT user_attribution_source_len CHECK (char_length(source) <= 128),
    CONSTRAINT user_attribution_medium_len CHECK (char_length(medium) <= 128),
    CONSTRAINT user_attribution_campaign_len CHECK (char_length(campaign) <= 128),
    CONSTRAINT user_attribution_term_len CHECK (char_length(term) <= 128),
    CONSTRAINT user_attribution_content_len CHECK (char_length(content) <= 128),
    CONSTRAINT user_attribution_gclid_len CHECK (char_length(gclid) <= 256),
    CONSTRAINT user_attribution_landing_path_len CHECK (char_length(landing_path) <= 512),
    CONSTRAINT user_attribution_referrer_host_len CHECK (char_length(referrer_host) <= 255)
);

-- Funnel aggregation by source/medium over a first-seen time window.
CREATE INDEX idx_user_attribution_source ON user_attribution (source, medium, first_seen_at DESC);
CREATE INDEX idx_user_attribution_first_seen ON user_attribution (first_seen_at DESC);
