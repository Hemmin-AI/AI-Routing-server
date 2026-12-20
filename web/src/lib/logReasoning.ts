import type { StoredConversationPayload, UserLogEntry } from '@/lib/api';

export interface ReasoningInfo {
  /** Whether reasoning/thinking was effectively enabled for this call. */
  enabled: boolean;
  /** Whether the request explicitly configured reasoning (enabled or disabled). */
  explicit: boolean;
  /** Normalized reasoning effort (e.g. low, medium, high), when specified. */
  effort: string;
  /** Explicit token budget (Anthropic thinking budget, Gemini thinkingBudget), when specified. */
  budgetTokens: number | null;
  /** Gemini dynamic thinking budget (-1). */
  dynamic: boolean;
}

function parseJSONObject(raw?: string | null): Record<string, unknown> | null {
  if (!raw) return null;
  try {
    const parsed: unknown = JSON.parse(raw);
    return asRecord(parsed);
  } catch {
    return null;
  }
}

function asRecord(value: unknown): Record<string, unknown> | null {
  if (value && typeof value === 'object' && !Array.isArray(value)) {
    return value as Record<string, unknown>;
  }
  return null;
}

function stringValue(value: unknown): string {
  return typeof value === 'string' ? value.trim() : '';
}

function numberValue(value: unknown): number | null {
  if (typeof value === 'number' && Number.isFinite(value)) return value;
  if (typeof value === 'string' && value.trim() !== '') {
    const n = Number(value);
    if (Number.isFinite(n)) return n;
  }
  return null;
}

// Mirrors internal/gateway/canonical.go reasoningBudgetToEffort thresholds.
export function budgetToReasoningLevel(budget: number): string {
  if (budget <= 4096) return 'low';
  if (budget <= 12288) return 'medium';
  return 'high';
}

/**
 * Extracts reasoning configuration from a stored conversation request body,
 * falling back to the canonical trace and observed reasoning token usage.
 * Clients across protocols encode reasoning options differently:
 * - OpenAI Chat: reasoning_effort
 * - OpenAI Responses: reasoning.effort
 * - Anthropic Messages: thinking.type=enabled + thinking.budget_tokens
 * - Gemini Native: generationConfig.thinkingConfig.thinkingBudget / thinkingLevel
 */
export function extractReasoningInfo(
  body: StoredConversationPayload | null | undefined,
  log?: Pick<UserLogEntry, 'ingress_protocol' | 'reasoning_tokens'> | null,
): ReasoningInfo {
  const raw = parseJSONObject(body?.request_body);
  const canonical = parseJSONObject(body?.canonical_json);
  const protocol = body?.ingress_protocol || log?.ingress_protocol || '';

  let effort = '';
  let budget: number | null = null;
  let explicitEnabled: boolean | null = null;
  let dynamic = false;

  const setEffort = (value: unknown) => {
    const next = stringValue(value).toLowerCase();
    if (next && !effort) effort = next;
  };
  const setReasoningObject = (value: unknown) => {
    const obj = asRecord(value);
    if (!obj) return;
    setEffort(obj.effort);
    if (typeof obj.enabled === 'boolean' && explicitEnabled === null) {
      explicitEnabled = obj.enabled;
    }
    const b = numberValue(obj.budget_tokens ?? obj.budgetTokens);
    if (b !== null && b > 0 && budget === null) budget = b;
  };

  if (raw) {
    switch (protocol) {
      case 'openai_chat':
        setEffort(raw.reasoning_effort);
        setReasoningObject(raw.reasoning);
        break;
      case 'openai_responses':
        setReasoningObject(raw.reasoning);
        setEffort(raw.reasoning_effort);
        break;
      case 'anthropic_messages': {
        const thinking = asRecord(raw.thinking);
        if (thinking) {
          const type = stringValue(thinking.type).toLowerCase();
          if (type === 'enabled') explicitEnabled = true;
          else if (type === 'disabled') explicitEnabled = false;
          const b = numberValue(thinking.budget_tokens);
          if (b !== null && b > 0) budget = b;
        }
        const outputConfig = asRecord(raw.output_config);
        if (outputConfig) setEffort(outputConfig.effort);
        setEffort(raw.reasoning_effort);
        break;
      }
      case 'gemini_native':
      case 'gemini_embeddings': {
        const generationConfig = asRecord(raw.generationConfig);
        const thinkingConfig = generationConfig ? asRecord(generationConfig.thinkingConfig) : null;
        if (thinkingConfig) {
          if (thinkingConfig.thinkingBudget !== undefined && thinkingConfig.thinkingBudget !== null) {
            const b = numberValue(thinkingConfig.thinkingBudget);
            if (b !== null) {
              if (b === 0) {
                explicitEnabled = false;
              } else if (b < 0) {
                explicitEnabled = true;
                dynamic = true;
              } else {
                explicitEnabled = true;
                budget = b;
              }
            }
          }
          setEffort(thinkingConfig.thinkingLevel);
          if (
            typeof thinkingConfig.includeThoughts === 'boolean' &&
            thinkingConfig.includeThoughts &&
            explicitEnabled === null
          ) {
            explicitEnabled = true;
          }
        }
        setEffort(raw.reasoning_effort);
        setReasoningObject(raw.reasoning);
        break;
      }
      default:
        setEffort(raw.reasoning_effort);
        setReasoningObject(raw.reasoning);
        break;
    }
  }

  // Canonical trace fallback for cross-protocol requests.
  if (canonical) {
    const request = asRecord(canonical.request);
    const reasoning = request ? asRecord(request.reasoning) : null;
    if (reasoning) {
      setEffort(reasoning.effort);
      const b = numberValue(reasoning.budget_tokens);
      if (b !== null && b > 0 && budget === null && explicitEnabled === null) {
        budget = b;
        explicitEnabled = true;
      }
    }
  }

  if (effort === 'none' && explicitEnabled === null) {
    explicitEnabled = false;
  } else if (effort && explicitEnabled === null) {
    explicitEnabled = true;
  }
  if (budget !== null && budget > 0 && explicitEnabled === null) {
    explicitEnabled = true;
  }
  if (dynamic && explicitEnabled === null) {
    explicitEnabled = true;
  }

  const reasoningTokens = Math.max(0, Number(log?.reasoning_tokens || 0));
  const enabled = explicitEnabled === true || reasoningTokens > 0;

  return {
    enabled,
    explicit: explicitEnabled !== null,
    effort: effort === 'none' ? '' : effort,
    budgetTokens: budget,
    dynamic,
  };
}
