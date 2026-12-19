-- Preserve the legacy strict long-context boundary: old LongContextThresholdTokens
-- applied only when inputTokens > threshold, while pricing_tiers use >= min_prompt_tokens.
-- Shift legacy-backfilled single tiers (which contain only the original 3 keys) by +1.
UPDATE upstream_models
SET pricing_tiers = jsonb_build_array(
    jsonb_build_object(
        'min_prompt_tokens', long_context_threshold_tokens + 1,
        'input_nano_usd_per_mtok', long_context_input_nano_usd_per_mtok,
        'output_nano_usd_per_mtok', long_context_output_nano_usd_per_mtok
    )
)
WHERE long_context_threshold_tokens > 0
  AND jsonb_typeof(pricing_tiers) = 'array'
  AND CASE WHEN jsonb_typeof(pricing_tiers) = 'array' THEN jsonb_array_length(pricing_tiers) ELSE 0 END = 1
  AND (pricing_tiers->0->>'min_prompt_tokens')::bigint = long_context_threshold_tokens
  AND (pricing_tiers->0->>'input_nano_usd_per_mtok')::bigint = long_context_input_nano_usd_per_mtok
  AND (pricing_tiers->0->>'output_nano_usd_per_mtok')::bigint = long_context_output_nano_usd_per_mtok
  AND NOT (pricing_tiers->0 ? 'cache_read_nano_usd_per_mtok');
