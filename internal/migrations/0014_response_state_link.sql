-- Link Responses API state records to their request log so hard deletion of a
-- conversation body also removes the continuable response_states transcript.

ALTER TABLE request_logs
    ADD COLUMN IF NOT EXISTS response_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_request_logs_response_id
    ON request_logs (response_id)
    WHERE response_id <> '';
