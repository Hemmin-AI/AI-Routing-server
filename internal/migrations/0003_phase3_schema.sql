-- AI-Routing-server Phase 3 Schema Additions

-- 1. Phase 3 system_settings defaults (all web-managed without config file edits)
INSERT INTO system_settings (key, value_json) VALUES
    ('byok_enabled', 'false'::jsonb),
    ('totp_enabled', 'false'::jsonb),
    ('totp_admin_policy', '"optional"'::jsonb),
    ('totp_user_policy', '"optional"'::jsonb),
    ('domain_restriction_enabled', 'false'::jsonb),
    ('allowed_email_domains', '[]'::jsonb),
    ('email_verification_required', 'false'::jsonb),
    ('smtp_enabled', 'false'::jsonb),
    ('smtp_config', '{"host":"","port":587,"tls_mode":"starttls","username":"","from_address":"","from_name":"AI-Routing-server"}'::jsonb),
    ('smtp_password_enc', '""'::jsonb),
    ('oidc_enabled', 'false'::jsonb),
    ('oidc_config', '{"provider_name":"SSO","issuer_url":"","client_id":"","scopes":"openid email profile","redirect_url":"","auto_create_users":true,"authorization_endpoint":"","token_endpoint":"","userinfo_endpoint":"","jwks_uri":""}'::jsonb),
    ('oidc_client_secret_enc', '""'::jsonb),
    ('saml_enabled', 'false'::jsonb),
    ('saml_config', '{"provider_name":"SAML SSO","sp_entity_id":"","acs_url":"","idp_metadata_xml":"","idp_entity_id":"","idp_sso_url":"","idp_cert_pem":"","attr_email":"email","attr_name":"displayName","auto_create_users":true}'::jsonb),
    ('admin_network_mode', '"same_port"'::jsonb),
    ('admin_separate_addr', '""'::jsonb),
    ('admin_allowed_cidrs', '["127.0.0.0/8","::1/128","10.0.0.0/8","172.16.0.0/12","192.168.0.0/16"]'::jsonb)
ON CONFLICT (key) DO NOTHING;

-- 2. Grant self.byok to default 'user' policy group (still gated globally by system_settings.byok_enabled=false)
UPDATE policy_groups
SET permissions = permissions || '["self.byok"]'::jsonb
WHERE slug = 'user'
  AND NOT (permissions @> '["self.byok"]'::jsonb);

-- 3. Policy group scoped log viewing targets (separated from global admin.logs.* permissions)
CREATE TABLE IF NOT EXISTS policy_group_log_scopes (
    policy_group_id UUID NOT NULL REFERENCES policy_groups(id) ON DELETE CASCADE,
    target_group_id UUID NOT NULL REFERENCES policy_groups(id) ON DELETE CASCADE,
    PRIMARY KEY (policy_group_id, target_group_id)
);

-- 4. User TOTP 2FA and external SSO/SAML identity columns
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS totp_enabled BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS totp_secret_enc TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS totp_pending_secret_enc TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS totp_recovery_hashes JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS totp_verified_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS external_idp TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS external_subject TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_users_external_idp_sub
    ON users (external_idp, external_subject)
    WHERE external_idp <> '' AND external_subject <> '';

-- 5. Router API key per-key BYOK routing mode
ALTER TABLE api_keys
    ADD COLUMN IF NOT EXISTS byok_mode TEXT NOT NULL DEFAULT 'auto';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'api_keys_byok_mode_check'
    ) THEN
        ALTER TABLE api_keys
            ADD CONSTRAINT api_keys_byok_mode_check
            CHECK (byok_mode IN ('auto', 'shared_only', 'byok_only'));
    END IF;
END $$;

-- 6. Personal Provider Keys (BYOK) — strictly isolated per user and encrypted at rest
CREATE TABLE IF NOT EXISTS user_provider_keys (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    adapter_type TEXT NOT NULL CHECK (adapter_type IN (
        'openai_chat',
        'openai_responses',
        'anthropic_messages',
        'gemini_native',
        'openai_embeddings',
        'gemini_embeddings'
    )),
    base_url TEXT NOT NULL,
    auth_type TEXT NOT NULL DEFAULT 'api_key' CHECK (auth_type IN ('api_key', 'custom_header')),
    key_prefix TEXT NOT NULL DEFAULT '',
    encrypted_credentials TEXT NOT NULL,
    allowed_models TEXT[] NOT NULL DEFAULT '{}'::text[],
    prefer_byok BOOLEAN NOT NULL DEFAULT true,
    enabled BOOLEAN NOT NULL DEFAULT true,
    last_used_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_user_provider_keys_user ON user_provider_keys (user_id, created_at DESC);

-- 7. Request logs additions for BYOK attribution, provider fallback count, and admin hard-delete timestamp
ALTER TABLE request_logs
    ADD COLUMN IF NOT EXISTS is_byok BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS byok_key_id UUID REFERENCES user_provider_keys(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS fallback_attempts INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS body_hard_deleted_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_request_logs_byok ON request_logs (user_id, is_byok, created_at DESC);

-- 8. Invite links with optional pre-assigned policy group and initial top-up balance
CREATE TABLE IF NOT EXISTS invite_links (
    id UUID PRIMARY KEY,
    code TEXT UNIQUE NOT NULL,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    policy_group_id UUID NOT NULL REFERENCES policy_groups(id),
    initial_topup_tokens BIGINT NOT NULL DEFAULT 0 CHECK (initial_topup_tokens >= 0),
    initial_topup_nano_usd BIGINT NOT NULL DEFAULT 0 CHECK (initial_topup_nano_usd >= 0),
    invited_email TEXT NOT NULL DEFAULT '',
    memo TEXT NOT NULL DEFAULT '',
    max_uses INT NOT NULL DEFAULT 1 CHECK (max_uses >= 0),
    used_count INT NOT NULL DEFAULT 0 CHECK (used_count >= 0),
    expires_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_invite_links_created ON invite_links (created_at DESC);

-- 9. Short-lived auth challenges (MFA login, OIDC state/PKCE, SAML AuthnRequest, Email verification)
CREATE TABLE IF NOT EXISTS auth_challenges (
    id TEXT PRIMARY KEY,
    challenge_type TEXT NOT NULL CHECK (challenge_type IN ('mfa_login', 'oidc_state', 'saml_request', 'email_verify')),
    user_id UUID REFERENCES users(id) ON DELETE CASCADE,
    target_email TEXT NOT NULL DEFAULT '',
    payload_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_auth_challenges_expires ON auth_challenges (expires_at);
