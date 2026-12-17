-- 059_quota_credit.up.sql
-- Persistent credit wallet (framework migration, 001-999; ADR 0020 §4).
--
-- A credit pack is a durable balance that spans monthly periods. The design
-- splits two concerns:
--
--   quota_credit_lot    materialized remaining balance per grant lot. remaining
--                       is a cache guarded by CHECK (0 <= remaining <= amount)
--                       and may only change under FOR UPDATE in the same
--                       transaction as its ledger entry.
--   quota_credit_entry  append-only ledger and source of truth. amount is the
--                       signed delta applied to the lot's remaining balance:
--                       grant +, spend -, release +, refund -, expire -,
--                       adjust signed (negative = consumed-credit clawback debt).
--
-- Entry idempotency is UNIQUE (workspace_id, idempotency_key). Multi-lot
-- operations (FEFO spend, release, refund) write one entry per lot with a
-- derived key; quota_credit_op stores the exact operation result so a replay
-- returns the original result without touching lots (and is written in the
-- same transaction as the entries, so it rolls back with them).
--
-- lot (workspace_id, quota_key, reason, ref_id) is unique for grant
-- idempotency: replaying a grant for the same order/external reference
-- returns the existing lot.
CREATE TABLE quota_credit_lot (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
  quota_key    text NOT NULL,
  amount       bigint NOT NULL CHECK (amount > 0),
  remaining    bigint NOT NULL CHECK (remaining >= 0 AND remaining <= amount),
  reason       text NOT NULL,
  ref_id       text NOT NULL,
  expires_at   timestamptz NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (workspace_id, quota_key, reason, ref_id)
);

-- FEFO spend order: earliest expiry first, permanent lots (NULL expiry) last,
-- ties by created order and id. Also serves balance queries.
CREATE INDEX idx_quota_credit_lot_fefo
  ON quota_credit_lot (workspace_id, quota_key, expires_at ASC NULLS LAST, created_at ASC, id ASC);

CREATE TABLE quota_credit_entry (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id    uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
  quota_key       text NOT NULL,
  lot_id          uuid NOT NULL REFERENCES quota_credit_lot(id) ON DELETE CASCADE,
  kind            text NOT NULL CHECK (kind IN ('grant','spend','release','refund','expire','adjust')),
  amount          bigint NOT NULL,
  idempotency_key text NOT NULL,
  ref_order_id    uuid NULL,
  ref_key         text NOT NULL DEFAULT '',
  created_at      timestamptz NOT NULL DEFAULT now(),
  UNIQUE (workspace_id, idempotency_key)
);

CREATE INDEX idx_quota_credit_entry_lot
  ON quota_credit_entry (lot_id, created_at ASC, id ASC);
CREATE INDEX idx_quota_credit_entry_ref
  ON quota_credit_entry (workspace_id, quota_key, kind, ref_key);
CREATE INDEX idx_quota_credit_entry_order
  ON quota_credit_entry (workspace_id, ref_order_id)
  WHERE ref_order_id IS NOT NULL;

-- Idempotency result cache for wallet operations. Written in the same
-- transaction as the ledger entries; the entry unique constraint remains the
-- per-entry safety net. request_hash binds the cached result to the normalized
-- request parameters so replaying an idempotency key with different inputs is
-- rejected as a conflict instead of returning an unrelated stored result.
CREATE TABLE quota_credit_op (
  workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
  idem_key     text NOT NULL,
  kind         text NOT NULL,
  quota_key    text NOT NULL DEFAULT '',
  request_hash text NOT NULL DEFAULT '',
  result       jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (workspace_id, idem_key)
);
