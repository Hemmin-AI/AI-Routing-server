-- Per-model reasoning effort capabilities fetched from the provider's models API.

ALTER TABLE upstream_models
    ADD COLUMN IF NOT EXISTS supported_reasoning_efforts TEXT[] NOT NULL DEFAULT '{}'::text[],
    ADD COLUMN IF NOT EXISTS default_reasoning_effort TEXT NOT NULL DEFAULT '';
