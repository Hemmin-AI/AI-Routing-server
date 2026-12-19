-- AI-Routing-server Phase 1 Initial Schema

CREATE TABLE IF NOT EXISTS system_settings (
    key TEXT PRIMARY KEY,
    value_json JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO system_settings (key, value_json) VALUES
    ('self_signup_enabled', 'true'::jsonb),
    ('display_currency', '"USD"'::jsonb),
    ('exchange_rate_mode', '"fixed"'::jsonb),
    ('fixed_exchange_rate', '"1.0"'::jsonb),
    ('auto_exchange_rate', '"1.0"'::jsonb),
    ('auto_exchange_rate_updated_at', '""'::jsonb),
    ('auto_exchange_rate_error', '""'::jsonb),
    ('timezone', '"system"'::jsonb),
    ('anthropic_1m_beta_header', '"context-1m-2025-08-07"'::jsonb)
ON CONFLICT (key) DO NOTHING;

CREATE TABLE IF NOT EXISTS policy_groups (
    id UUID PRIMARY KEY,
    slug TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    is_system BOOLEAN NOT NULL DEFAULT false,
    is_admin_group BOOLEAN NOT NULL DEFAULT false,
    is_default_group BOOLEAN NOT NULL DEFAULT false,
    allow_all_models BOOLEAN NOT NULL DEFAULT false,
    quota_mode TEXT NOT NULL CHECK (quota_mode IN ('unlimited', 'tokens', 'usd')),
    quota_limit BIGINT NOT NULL DEFAULT 0 CHECK (quota_limit >= 0),
    reset_cycle TEXT NOT NULL CHECK (reset_cycle IN ('daily', 'monthly_day', 'signup_interval', 'never')),
    reset_day INT NOT NULL DEFAULT 1 CHECK (reset_day BETWEEN 1 AND 31),
    reset_interval_days INT NOT NULL DEFAULT 30 CHECK (reset_interval_days >= 1),
    rpm_limit INT NOT NULL DEFAULT 0 CHECK (rpm_limit >= 0),
    tpm_limit INT NOT NULL DEFAULT 0 CHECK (tpm_limit >= 0),
    permissions JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO policy_groups (
    id, slug, name, description, is_system, is_admin_group, is_default_group,
    allow_all_models, quota_mode, quota_limit, reset_cycle, reset_day, reset_interval_days,
    rpm_limit, tpm_limit, permissions
) VALUES
    (
        '00000000-0000-0000-0000-000000000001',
        'admin',
        '관리자',
        '전체 시스템 설정, 프로바이더·라우팅·사용자·사용량 및 기록 메타데이터 관리 권한',
        true,
        true,
        false,
        true,
        'unlimited',
        0,
        'never',
        1,
        30,
        0,
        0,
        '["*"]'::jsonb
    ),
    (
        '00000000-0000-0000-0000-000000000002',
        'user',
        '사용자',
        '신규 가입자 기본 권한 그룹 (초기 사용 한도 0으로 채팅 제한)',
        true,
        false,
        true,
        true,
        'tokens',
        0,
        'monthly_day',
        1,
        30,
        0,
        0,
        '["self.keys","self.usage"]'::jsonb
    )
ON CONFLICT (slug) DO NOTHING;

CREATE TABLE IF NOT EXISTS users (
    id UUID PRIMARY KEY,
    email TEXT UNIQUE NOT NULL,
    display_name TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    policy_group_id UUID NOT NULL REFERENCES policy_groups(id),
    is_active BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS sessions (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT UNIQUE NOT NULL,
    csrf_token TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions (user_id);

CREATE TABLE IF NOT EXISTS api_keys (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    key_prefix TEXT NOT NULL,
    key_hash TEXT UNIQUE NOT NULL,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
    sub_limit_mode TEXT NOT NULL DEFAULT 'none' CHECK (sub_limit_mode IN ('none', 'tokens', 'usd')),
    sub_limit_value BIGINT NOT NULL DEFAULT 0 CHECK (sub_limit_value >= 0),
    used_tokens BIGINT NOT NULL DEFAULT 0,
    used_nano_usd BIGINT NOT NULL DEFAULT 0,
    last_used_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_api_keys_user_id ON api_keys (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS provider_instances (
    id UUID PRIMARY KEY,
    name TEXT UNIQUE NOT NULL,
    adapter_type TEXT NOT NULL CHECK (adapter_type IN (
        'openai_chat',
        'openai_responses',
        'anthropic_messages',
        'gemini_native',
        'openai_embeddings',
        'gemini_embeddings'
    )),
    base_url TEXT NOT NULL,
    auth_type TEXT NOT NULL CHECK (auth_type IN ('api_key', 'none', 'custom_header')),
    encrypted_credentials TEXT NOT NULL DEFAULT '',
    extra_headers JSONB NOT NULL DEFAULT '{}'::jsonb,
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS upstream_models (
    id UUID PRIMARY KEY,
    provider_instance_id UUID NOT NULL REFERENCES provider_instances(id) ON DELETE CASCADE,
    upstream_model_id TEXT NOT NULL,
    display_name TEXT NOT NULL,
    pricing_version INT NOT NULL DEFAULT 1,
    input_nano_usd_per_mtok BIGINT NOT NULL DEFAULT 0 CHECK (input_nano_usd_per_mtok >= 0),
    output_nano_usd_per_mtok BIGINT NOT NULL DEFAULT 0 CHECK (output_nano_usd_per_mtok >= 0),
    cache_read_nano_usd_per_mtok BIGINT NOT NULL DEFAULT 0 CHECK (cache_read_nano_usd_per_mtok >= 0),
    cache_write_nano_usd_per_mtok BIGINT NOT NULL DEFAULT 0 CHECK (cache_write_nano_usd_per_mtok >= 0),
    reasoning_nano_usd_per_mtok BIGINT NOT NULL DEFAULT 0 CHECK (reasoning_nano_usd_per_mtok >= 0),
    embedding_nano_usd_per_mtok BIGINT NOT NULL DEFAULT 0 CHECK (embedding_nano_usd_per_mtok >= 0),
    long_context_threshold_tokens BIGINT NOT NULL DEFAULT 0 CHECK (long_context_threshold_tokens >= 0),
    long_context_input_nano_usd_per_mtok BIGINT NOT NULL DEFAULT 0 CHECK (long_context_input_nano_usd_per_mtok >= 0),
    long_context_output_nano_usd_per_mtok BIGINT NOT NULL DEFAULT 0 CHECK (long_context_output_nano_usd_per_mtok >= 0),
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (provider_instance_id, upstream_model_id)
);

CREATE TABLE IF NOT EXISTS virtual_models (
    id UUID PRIMARY KEY,
    name TEXT UNIQUE NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    aliases TEXT[] NOT NULL DEFAULT '{}'::text[],
    unsupported_feature_policy TEXT NOT NULL DEFAULT 'error' CHECK (unsupported_feature_policy IN ('error', 'strip')),
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS virtual_model_targets (
    id UUID PRIMARY KEY,
    virtual_model_id UUID NOT NULL REFERENCES virtual_models(id) ON DELETE CASCADE,
    upstream_model_id UUID NOT NULL REFERENCES upstream_models(id) ON DELETE CASCADE,
    priority INT NOT NULL DEFAULT 100,
    weight INT NOT NULL DEFAULT 100,
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (virtual_model_id, upstream_model_id)
);

CREATE TABLE IF NOT EXISTS policy_group_models (
    policy_group_id UUID NOT NULL REFERENCES policy_groups(id) ON DELETE CASCADE,
    virtual_model_id UUID NOT NULL REFERENCES virtual_models(id) ON DELETE CASCADE,
    PRIMARY KEY (policy_group_id, virtual_model_id)
);

CREATE TABLE IF NOT EXISTS user_balances (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    topup_tokens BIGINT NOT NULL DEFAULT 0,
    topup_nano_usd BIGINT NOT NULL DEFAULT 0,
    reserved_topup_tokens BIGINT NOT NULL DEFAULT 0,
    reserved_topup_nano_usd BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS quota_usage_periods (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    period_start TIMESTAMPTZ NOT NULL,
    period_end TIMESTAMPTZ,
    used_tokens BIGINT NOT NULL DEFAULT 0,
    used_nano_usd BIGINT NOT NULL DEFAULT 0,
    reserved_tokens BIGINT NOT NULL DEFAULT 0,
    reserved_nano_usd BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, period_start)
);

CREATE TABLE IF NOT EXISTS balance_ledger (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    actor_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    delta_tokens BIGINT NOT NULL DEFAULT 0,
    delta_nano_usd BIGINT NOT NULL DEFAULT 0,
    memo TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_balance_ledger_user_id ON balance_ledger (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS request_logs (
    id UUID PRIMARY KEY,
    request_id TEXT NOT NULL,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    api_key_id UUID REFERENCES api_keys(id) ON DELETE SET NULL,
    ingress_protocol TEXT NOT NULL,
    egress_protocol TEXT NOT NULL,
    requested_model TEXT NOT NULL,
    virtual_model_name TEXT NOT NULL DEFAULT '',
    provider_instance_id UUID REFERENCES provider_instances(id) ON DELETE SET NULL,
    provider_name TEXT NOT NULL DEFAULT '',
    upstream_model_id TEXT NOT NULL DEFAULT '',
    context_1m BOOLEAN NOT NULL DEFAULT false,
    is_streaming BOOLEAN NOT NULL DEFAULT false,
    status TEXT NOT NULL CHECK (status IN ('success', 'error', 'aborted')),
    http_status INT NOT NULL DEFAULT 0,
    error_code TEXT NOT NULL DEFAULT '',
    usage_status TEXT NOT NULL DEFAULT 'settled' CHECK (usage_status IN ('settled', 'unknown')),
    input_tokens BIGINT NOT NULL DEFAULT 0,
    output_tokens BIGINT NOT NULL DEFAULT 0,
    cache_read_tokens BIGINT NOT NULL DEFAULT 0,
    cache_write_tokens BIGINT NOT NULL DEFAULT 0,
    reasoning_tokens BIGINT NOT NULL DEFAULT 0,
    total_tokens BIGINT NOT NULL DEFAULT 0,
    cost_nano_usd BIGINT NOT NULL DEFAULT 0,
    pricing_version INT NOT NULL DEFAULT 1,
    latency_ms INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_request_logs_user_created ON request_logs (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_request_logs_key_created ON request_logs (api_key_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_request_logs_created ON request_logs (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_request_logs_provider_created ON request_logs (provider_instance_id, created_at DESC);

CREATE TABLE IF NOT EXISTS audit_logs (
    id UUID PRIMARY KEY,
    actor_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    action TEXT NOT NULL,
    target_type TEXT NOT NULL,
    target_id TEXT NOT NULL,
    details JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs (created_at DESC);
