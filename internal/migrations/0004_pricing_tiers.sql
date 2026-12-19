-- Pricing tiers for context-length-dependent model pricing (e.g. OpenRouter pricing.overrides)

ALTER TABLE upstream_models
    ADD COLUMN IF NOT EXISTS pricing_tiers JSONB NOT NULL DEFAULT '[]'::jsonb;

-- Backfill legacy single long-context tier into pricing_tiers so the UI and billing
-- treat both representations consistently.
UPDATE upstream_models
SET pricing_tiers = jsonb_build_array(
    jsonb_build_object(
        'min_prompt_tokens', long_context_threshold_tokens + 1,
        'input_nano_usd_per_mtok', long_context_input_nano_usd_per_mtok,
        'output_nano_usd_per_mtok', long_context_output_nano_usd_per_mtok
    )
)
WHERE long_context_threshold_tokens > 0
  AND pricing_tiers = '[]'::jsonb;
