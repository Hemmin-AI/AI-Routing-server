-- Security hardening: challenge attempt counters, TOTP replay protection,
-- uniqueness of external IdP identities.

ALTER TABLE auth_challenges
    ADD COLUMN IF NOT EXISTS attempts INT NOT NULL DEFAULT 0;

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS totp_last_used_step BIGINT NOT NULL DEFAULT 0;

-- Deduplicate existing external identities (keep the oldest user) before
-- enforcing uniqueness, then add a partial unique index.
WITH ranked AS (
    SELECT id,
           row_number() OVER (PARTITION BY external_idp, external_subject ORDER BY created_at, id) AS rn
    FROM users
    WHERE external_idp <> '' AND external_subject <> ''
)
UPDATE users u
SET external_idp = '', external_subject = ''
FROM ranked r
WHERE u.id = r.id AND r.rn > 1;

CREATE UNIQUE INDEX IF NOT EXISTS uq_users_external_identity
    ON users (external_idp, external_subject)
    WHERE external_idp <> '' AND external_subject <> '';

DROP INDEX IF EXISTS idx_users_external_idp_sub;
