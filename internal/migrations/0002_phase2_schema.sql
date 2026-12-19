-- AI-Routing-server Phase 2 Schema Additions

-- 1. Phase 2 system_settings defaults
INSERT INTO system_settings (key, value_json) VALUES
    ('log_force_enabled', 'false'::jsonb),
    ('log_user_opt_in_allowed', 'true'::jsonb),
    ('log_self_view_allowed', 'true'::jsonb),
    ('log_self_delete_allowed', 'true'::jsonb),
    ('log_self_usage_allowed', 'true'::jsonb),
    ('log_retention_days', '0'::jsonb),
    ('masking_enabled', 'false'::jsonb),
    ('masking_presets', '{"llm_api_keys":true,"cloud_keys":true,"bearer_jwt":true,"password_assignment":true,"email":false,"phone":false}'::jsonb),
    ('masking_custom_rules', '[]'::jsonb),
    ('legal_enabled', 'false'::jsonb),
    ('responses_state_ttl_hours', '24'::jsonb)
ON CONFLICT (key) DO NOTHING;

-- 2. Policy group per-group conversation logging policy overrides (NULL = inherit system default)
ALTER TABLE policy_groups
    ADD COLUMN IF NOT EXISTS log_force_override BOOLEAN DEFAULT NULL,
    ADD COLUMN IF NOT EXISTS log_user_choice_override BOOLEAN DEFAULT NULL,
    ADD COLUMN IF NOT EXISTS log_self_view_override BOOLEAN DEFAULT NULL,
    ADD COLUMN IF NOT EXISTS log_self_delete_override BOOLEAN DEFAULT NULL,
    ADD COLUMN IF NOT EXISTS log_self_usage_override BOOLEAN DEFAULT NULL;

-- 3. User onboarding, single data sharing / logging toggle, and legal logging policy signature
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS data_sharing_enabled BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS onboarding_completed BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS consented_logging_signature TEXT NOT NULL DEFAULT '';

-- 4. API key forced default model override
ALTER TABLE api_keys
    ADD COLUMN IF NOT EXISTS forced_model TEXT NOT NULL DEFAULT '';

-- 5. Request log body recording metadata and user soft delete timestamp
ALTER TABLE request_logs
    ADD COLUMN IF NOT EXISTS body_logged BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS body_log_reason TEXT NOT NULL DEFAULT 'disabled',
    ADD COLUMN IF NOT EXISTS body_object_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS body_masked BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS body_expires_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS body_expired_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS user_deleted_at TIMESTAMPTZ;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'request_logs_body_log_reason_check'
    ) THEN
        ALTER TABLE request_logs
            ADD CONSTRAINT request_logs_body_log_reason_check
            CHECK (body_log_reason IN ('forced', 'user_opt_in', 'disabled', 'opt_out'));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_request_logs_body_active
    ON request_logs (created_at)
    WHERE body_logged = true AND body_expired_at IS NULL;

-- 6. Default PostgreSQL encrypted conversation body store (implements storage.BodyStore)
CREATE TABLE IF NOT EXISTS conversation_bodies (
    object_key TEXT PRIMARY KEY,
    encrypted_payload BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 7. Responses API previous_response_id encrypted state store (strictly scoped by user_id)
CREATE TABLE IF NOT EXISTS response_states (
    response_id TEXT PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    encrypted_state TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_response_states_expires ON response_states (expires_at);
CREATE INDEX IF NOT EXISTS idx_response_states_user ON response_states (user_id);

-- 8. Legal documents and versioned user consent records
CREATE TABLE IF NOT EXISTS legal_documents (
    id UUID PRIMARY KEY,
    slug TEXT UNIQUE NOT NULL,
    doc_type TEXT NOT NULL DEFAULT 'custom' CHECK (doc_type IN ('terms', 'privacy', 'logging_notice', 'custom')),
    version INT NOT NULL DEFAULT 1 CHECK (version >= 1),
    is_required BOOLEAN NOT NULL DEFAULT true,
    enabled BOOLEAN NOT NULL DEFAULT true,
    display_order INT NOT NULL DEFAULT 100,
    translations JSONB NOT NULL DEFAULT '{}'::jsonb,
    published_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS user_legal_consents (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    document_id UUID NOT NULL REFERENCES legal_documents(id) ON DELETE CASCADE,
    document_slug TEXT NOT NULL,
    document_version INT NOT NULL,
    locale TEXT NOT NULL DEFAULT 'ko',
    logging_policy_snapshot TEXT NOT NULL DEFAULT '',
    consented_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_user_legal_consents_user_doc
    ON user_legal_consents (user_id, document_id, document_version);
