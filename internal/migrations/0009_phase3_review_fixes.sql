-- Phase 3 main review fixes: per-key reservations, persistent reservation lifecycle,
-- idempotent top-up ledger entries, and currency-tagged auto exchange rates.

-- 1. Per-API-key in-flight reservation counters (sub-limit enforcement with concurrency).
ALTER TABLE api_keys
    ADD COLUMN IF NOT EXISTS reserved_tokens BIGINT NOT NULL DEFAULT 0 CHECK (reserved_tokens >= 0),
    ADD COLUMN IF NOT EXISTS reserved_nano_usd BIGINT NOT NULL DEFAULT 0 CHECK (reserved_nano_usd >= 0);

-- 2. Persistent billing reservations for crash-safe settlement/release recovery.
CREATE TABLE IF NOT EXISTS billing_reservations (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    api_key_id UUID REFERENCES api_keys(id) ON DELETE SET NULL,
    period_start TIMESTAMPTZ NOT NULL,
    quota_mode TEXT NOT NULL,
    quota_limit BIGINT NOT NULL DEFAULT 0,
    reserved_group_tokens BIGINT NOT NULL DEFAULT 0,
    reserved_group_nano_usd BIGINT NOT NULL DEFAULT 0,
    reserved_topup_tokens BIGINT NOT NULL DEFAULT 0,
    reserved_topup_nano_usd BIGINT NOT NULL DEFAULT 0,
    reserved_key_tokens BIGINT NOT NULL DEFAULT 0,
    reserved_key_nano_usd BIGINT NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'settling', 'settled', 'released')),
    actual_tokens BIGINT NOT NULL DEFAULT 0,
    actual_nano_usd BIGINT NOT NULL DEFAULT 0,
    usage_known BOOLEAN NOT NULL DEFAULT false,
    attempts INT NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    settled_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_billing_reservations_status ON billing_reservations (status, created_at);
CREATE INDEX IF NOT EXISTS idx_billing_reservations_user ON billing_reservations (user_id, created_at DESC);

-- 3. Idempotency key for administrator balance adjustments.
ALTER TABLE balance_ledger
    ADD COLUMN IF NOT EXISTS idempotency_key TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_balance_ledger_idempotency
    ON balance_ledger (user_id, idempotency_key)
    WHERE idempotency_key <> '';

-- 4. Track which display currency an auto exchange rate belongs to.
INSERT INTO system_settings (key, value_json) VALUES
    ('auto_exchange_rate_currency', '""'::jsonb)
ON CONFLICT (key) DO NOTHING;
