-- Allow OAuth-based provider authentication (Codex / ChatGPT subscription).
ALTER TABLE provider_instances
    DROP CONSTRAINT IF EXISTS provider_instances_auth_type_check;
ALTER TABLE provider_instances
    ADD CONSTRAINT provider_instances_auth_type_check
    CHECK (auth_type IN ('api_key', 'none', 'custom_header', 'codex_oauth'));
