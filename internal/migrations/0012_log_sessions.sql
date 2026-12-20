-- Conversation session correlation for request logs.
-- Clients do not share a standard conversation/session identifier, so the gateway
-- records a best-effort session_id together with the signal that produced it:
--   header / metadata / prompt_cache_key / previous_response / derived / generated

ALTER TABLE request_logs
    ADD COLUMN IF NOT EXISTS session_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS session_source TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_request_logs_user_session
    ON request_logs (user_id, session_id, created_at DESC)
    WHERE session_id <> '';

CREATE INDEX IF NOT EXISTS idx_request_logs_session_created
    ON request_logs (session_id, created_at DESC)
    WHERE session_id <> '';
