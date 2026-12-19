-- Allow single-use SAML assertion/response replay tracking challenges.
ALTER TABLE auth_challenges
    DROP CONSTRAINT IF EXISTS auth_challenges_challenge_type_check;
ALTER TABLE auth_challenges
    ADD CONSTRAINT auth_challenges_challenge_type_check
    CHECK (challenge_type IN ('mfa_login', 'oidc_state', 'saml_request', 'email_verify', 'saml_replay'));
