import type { DisplaySettings } from './currency';

export interface MaskingPresets {
  llm_api_keys: boolean;
  cloud_keys: boolean;
  bearer_jwt: boolean;
  password_assignment: boolean;
  email: boolean;
  phone: boolean;
}

export interface MaskingRule {
  id: string;
  name: string;
  pattern: string;
  replacement: string;
  enabled: boolean;
}

export interface EffectiveLoggingPolicy {
  force_logging: boolean;
  user_choice_allowed: boolean;
  data_sharing_enabled: boolean;
  should_log: boolean;
  reason: 'forced' | 'user_opt_in' | 'disabled' | 'opt_out' | string;
  self_view_allowed: boolean;
  self_delete_allowed: boolean;
  self_usage_allowed: boolean;
  retention_days: number;
  masking_enabled: boolean;
}

export interface LegalTranslation {
  title: string;
  content_md: string;
}

export interface LegalDocument {
  id: string;
  slug: string;
  doc_type: 'terms' | 'privacy' | 'logging_notice' | 'custom';
  version: number;
  is_required: boolean;
  enabled: boolean;
  display_order: number;
  translations: Record<string, LegalTranslation>;
  published_at: string;
  created_at: string;
  updated_at: string;
}

export interface LegalConsentStatus {
  legal_enabled: boolean;
  requires_consent: boolean;
  reason: string;
  pending_documents: LegalDocument[];
}

export interface LoggingSummary {
  force_logging: boolean;
  user_choice_allowed: boolean;
  retention_days: number;
  masking_enabled: boolean;
  soft_delete_notice: boolean;
}

export interface RetentionPreview {
  active_bodies: number;
  expired_bodies: number;
  expired_states: number;
  effective_retention_days: number;
}

export interface AdminSummaryResponse {
  summary: { total_requests: number; total_tokens: number; total_nano_usd: number };
  user_count: number;
  provider_count: number;
  upstream_model_count: number;
  virtual_model_count: number;
  default_user_group_quota_mode: string;
  default_user_group_quota_limit: number;
  display: DisplaySettings;
}

export interface StoredConversationPayload {
  request_id: string;
  ingress_protocol: string;
  egress_protocol?: string;
  requested_model: string;
  stream: boolean;
  aborted: boolean;
  masked: boolean;
  request_body: string;
  response_body: string;
  canonical_json?: string;
  recorded_at: string;
}

export interface PolicyGroup {
  id: string;
  slug: string;
  name: string;
  description: string;
  is_system: boolean;
  is_admin_group: boolean;
  is_default_group: boolean;
  allow_all_models: boolean;
  allowed_model_ids: string[];
  quota_mode: 'unlimited' | 'tokens' | 'usd';
  quota_limit: number;
  reset_cycle: 'daily' | 'monthly_day' | 'signup_interval' | 'never';
  reset_day: number;
  reset_interval_days: number;
  rpm_limit: number;
  tpm_limit: number;
  permissions: string[];
  log_force_override: boolean | null;
  log_user_choice_override: boolean | null;
  log_self_view_override: boolean | null;
  log_self_delete_override: boolean | null;
  log_self_usage_override: boolean | null;
  created_at: string;
  updated_at: string;
}

export interface User {
  id: string;
  email: string;
  display_name: string;
  policy_group_id: string;
  policy_group?: PolicyGroup;
  is_active: boolean;
  data_sharing_enabled: boolean;
  onboarding_completed: boolean;
  created_at: string;
  updated_at: string;
  topup_tokens?: number;
  topup_nano_usd?: number;
}

export interface APIKey {
  id: string;
  user_id: string;
  name: string;
  key_prefix: string;
  status: 'active' | 'revoked';
  forced_model: string;
  sub_limit_mode: 'none' | 'tokens' | 'usd';
  sub_limit_value: number;
  used_tokens: number;
  used_nano_usd: number;
  last_used_at?: string;
  revoked_at?: string;
  created_at: string;
}

export interface UserLogEntry {
  id: string;
  request_id: string;
  api_key_id?: string;
  api_key_name?: string;
  api_key_prefix?: string;
  ingress_protocol: string;
  requested_model: string;
  context_1m: boolean;
  is_streaming: boolean;
  status: string;
  http_status: number;
  usage_status: string;
  input_tokens: number;
  output_tokens: number;
  reasoning_tokens: number;
  total_tokens: number;
  cost_nano_usd: number;
  latency_ms: number;
  body_logged: boolean;
  body_masked: boolean;
  body_expired: boolean;
  created_at: string;
}

export interface AdminLogEntry extends UserLogEntry {
  user_id: string;
  user_email?: string;
  egress_protocol: string;
  virtual_model_name: string;
  provider_instance_id?: string;
  provider_name: string;
  upstream_model_id: string;
  error_code: string;
  cache_read_tokens: number;
  cache_write_tokens: number;
  pricing_version: number;
  body_log_reason: string;
  body_expires_at?: string;
  body_expired_at?: string;
  user_deleted_at?: string;
}

export interface ProviderInstance {
  id: string;
  name: string;
  adapter_type: string;
  base_url: string;
  auth_type: string;
  has_credentials: boolean;
  extra_headers: Record<string, string>;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface UpstreamModel {
  id: string;
  provider_instance_id: string;
  provider_name?: string;
  adapter_type?: string;
  upstream_model_id: string;
  display_name: string;
  pricing_version: number;
  input_nano_usd_per_mtok: number;
  output_nano_usd_per_mtok: number;
  cache_read_nano_usd_per_mtok: number;
  cache_write_nano_usd_per_mtok: number;
  reasoning_nano_usd_per_mtok: number;
  embedding_nano_usd_per_mtok: number;
  long_context_threshold_tokens: number;
  long_context_input_nano_usd_per_mtok: number;
  long_context_output_nano_usd_per_mtok: number;
  enabled: boolean;
}

export interface VirtualModelTarget {
  id?: string;
  virtual_model_id?: string;
  upstream_model_id: string;
  priority: number;
  weight: number;
  enabled: boolean;
  upstream_model_code?: string;
  provider_name?: string;
  adapter_type?: string;
}

export interface VirtualModel {
  id: string;
  name: string;
  description: string;
  aliases: string[];
  unsupported_feature_policy: 'error' | 'strip';
  enabled: boolean;
  targets: VirtualModelTarget[];
}

export interface SystemSettings {
  self_signup_enabled: boolean;
  display_currency: string;
  exchange_rate_mode: 'fixed' | 'auto';
  fixed_exchange_rate: string;
  auto_exchange_rate: string;
  auto_exchange_rate_updated_at: string;
  auto_exchange_rate_error: string;
  timezone: string;
  anthropic_1m_beta_header: string;
  log_force_enabled: boolean;
  log_user_opt_in_allowed: boolean;
  log_self_view_allowed: boolean;
  log_self_delete_allowed: boolean;
  log_self_usage_allowed: boolean;
  log_retention_days: number;
  masking_enabled: boolean;
  masking_presets: MaskingPresets;
  masking_custom_rules: MaskingRule[];
  legal_enabled: boolean;
  responses_state_ttl_hours: number;
}

export interface BalanceLedgerEntry {
  id: string;
  user_id: string;
  actor_email?: string;
  delta_tokens: number;
  delta_nano_usd: number;
  memo: string;
  created_at: string;
}

export interface AuditLogEntry {
  id: string;
  actor_email?: string;
  action: string;
  target_type: string;
  target_id: string;
  details: Record<string, unknown>;
  created_at: string;
}

export interface AuthStatusResponse {
  initialized: boolean;
  self_signup_enabled: boolean;
  legal_enabled: boolean;
  required_documents?: LegalDocument[];
}

export interface ProfileResponse {
  user: User;
  csrf_token: string;
  display: DisplaySettings;
  effective_logging: EffectiveLoggingPolicy;
  legal_consent: LegalConsentStatus;
}

let csrfTokenMemory = '';

export function setCSRFToken(tok: string) {
  csrfTokenMemory = tok;
}

export class APIError extends Error {
  status: number;
  code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers || {});
  if (!headers.has('Accept')) {
    headers.set('Accept', 'application/json');
  }
  if (init.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  const method = (init.method || 'GET').toUpperCase();
  if (!['GET', 'HEAD', 'OPTIONS'].includes(method) && csrfTokenMemory) {
    headers.set('X-CSRF-Token', csrfTokenMemory);
  }
  const resp = await fetch(path, {
    ...init,
    headers,
    credentials: 'include',
  });
  const text = await resp.text();
  const data = text ? JSON.parse(text) : {};
  if (!resp.ok) {
    throw new APIError(
      resp.status,
      data?.error?.code || 'http_error',
      data?.error?.message || data?.error || `HTTP ${resp.status}`,
    );
  }
  return data as T;
}

export const api = {
  authStatus: () => request<AuthStatusResponse>('/api/auth/status'),
  activeLegal: () =>
    request<{ legal_enabled: boolean; documents: LegalDocument[]; logging_summary: LoggingSummary }>(
      '/api/legal/active',
    ),
  signup: (body: {
    email: string;
    display_name: string;
    password: string;
    accepted_document_ids?: string[];
    locale?: string;
  }) =>
    request<{ user: User; csrf_token: string }>('/api/auth/signup', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  login: (body: { email: string; password: string }) =>
    request<{ user: User; csrf_token: string }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  logout: () => request<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),

  profile: () => request<ProfileResponse>('/me/profile'),
  updateMyPreferences: (body: { data_sharing_enabled?: boolean; complete_onboarding?: boolean }) =>
    request<{ user: User; effective_logging: EffectiveLoggingPolicy }>('/me/preferences', {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  submitLegalConsent: (body: { accepted_document_ids: string[]; locale: string }) =>
    request<{ ok: boolean; legal_consent: LegalConsentStatus }>('/me/legal/consent', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  myKeys: () => request<{ keys: APIKey[] }>('/me/keys'),
  createMyKey: (body: { name: string; forced_model?: string; sub_limit_mode: string; sub_limit_value: number }) =>
    request<{ key: APIKey; raw_key: string }>('/me/keys', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateMyKey: (id: string, body: { forced_model: string; sub_limit_mode: string; sub_limit_value: number }) =>
    request<{ key: APIKey }>(`/me/keys/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),
  revokeMyKey: (id: string) => request<{ ok: boolean }>(`/me/keys/${id}`, { method: 'DELETE' }),
  myUsage: () =>
    request<{
      policy_group: PolicyGroup;
      period_start: string;
      period_end?: string;
      period_used_tokens: number;
      period_used_nano_usd: number;
      topup_tokens: number;
      topup_nano_usd: number;
      ledger: BalanceLedgerEntry[];
      allowed_models: string[];
      display: DisplaySettings;
    }>('/me/usage'),
  myLogs: (params: URLSearchParams) =>
    request<{ logs: UserLogEntry[]; total: number }>(`/me/logs?${params.toString()}`),
  myLogBody: (id: string) => request<{ body: StoredConversationPayload }>(`/me/logs/${id}/body`),
  softDeleteMyLog: (id: string) => request<{ ok: boolean }>(`/me/logs/${id}`, { method: 'DELETE' }),

  adminSummary: () => request<AdminSummaryResponse>('/admin/usage/summary'),
  adminSettings: () => request<SystemSettings>('/admin/settings'),
  updateAdminSettings: (body: Partial<SystemSettings>) =>
    request<SystemSettings>('/admin/settings', { method: 'PUT', body: JSON.stringify(body) }),
  refreshExchangeRate: () =>
    request<{ rate: string; settings: SystemSettings }>('/admin/settings/refresh-rate', { method: 'POST' }),

  adminProviders: () => request<{ providers: ProviderInstance[] }>('/admin/providers'),
  createProvider: (body: unknown) =>
    request<ProviderInstance>('/admin/providers', { method: 'POST', body: JSON.stringify(body) }),
  updateProvider: (id: string, body: unknown) =>
    request<ProviderInstance>(`/admin/providers/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteProvider: (id: string) =>
    request<{ ok: boolean }>(`/admin/providers/${id}`, { method: 'DELETE' }),

  adminUpstreamModels: () => request<{ upstream_models: UpstreamModel[] }>('/admin/upstream-models'),
  createUpstreamModel: (body: unknown) =>
    request<UpstreamModel>('/admin/upstream-models', { method: 'POST', body: JSON.stringify(body) }),
  updateUpstreamModel: (id: string, body: unknown) =>
    request<UpstreamModel>(`/admin/upstream-models/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteUpstreamModel: (id: string) =>
    request<{ ok: boolean }>(`/admin/upstream-models/${id}`, { method: 'DELETE' }),

  adminVirtualModels: () => request<{ virtual_models: VirtualModel[] }>('/admin/virtual-models'),
  createVirtualModel: (body: unknown) =>
    request<VirtualModel>('/admin/virtual-models', { method: 'POST', body: JSON.stringify(body) }),
  updateVirtualModel: (id: string, body: unknown) =>
    request<VirtualModel>(`/admin/virtual-models/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteVirtualModel: (id: string) =>
    request<{ ok: boolean }>(`/admin/virtual-models/${id}`, { method: 'DELETE' }),

  adminPolicyGroups: () => request<{ policy_groups: PolicyGroup[] }>('/admin/policy-groups'),
  createPolicyGroup: (body: unknown) =>
    request<PolicyGroup>('/admin/policy-groups', { method: 'POST', body: JSON.stringify(body) }),
  updatePolicyGroup: (id: string, body: unknown) =>
    request<PolicyGroup>(`/admin/policy-groups/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deletePolicyGroup: (id: string) =>
    request<{ ok: boolean }>(`/admin/policy-groups/${id}`, { method: 'DELETE' }),

  adminUsers: () => request<{ users: User[] }>('/admin/users'),
  updateAdminUser: (id: string, body: { policy_group_id: string; is_active: boolean }) =>
    request<User>(`/admin/users/${id}`, { method: 'PATCH', body: JSON.stringify(body) }),
  topUpUser: (id: string, body: { delta_tokens: number; delta_nano_usd: number; memo: string }) =>
    request<unknown>(`/admin/users/${id}/topup`, { method: 'POST', body: JSON.stringify(body) }),
  userLedger: (id: string) => request<{ ledger: BalanceLedgerEntry[] }>(`/admin/users/${id}/ledger`),
  adminUserKeys: (id: string) => request<{ keys: APIKey[] }>(`/admin/users/${id}/keys`),
  adminRevokeUserKey: (userId: string, keyId: string) =>
    request<{ ok: boolean }>(`/admin/users/${userId}/keys/${keyId}`, { method: 'DELETE' }),

  adminLogs: (params: URLSearchParams) =>
    request<{ logs: AdminLogEntry[]; total: number }>(`/admin/logs?${params.toString()}`),
  adminLogBody: (id: string) => request<{ log: AdminLogEntry; body: StoredConversationPayload }>(`/admin/logs/${id}/body`),
  adminAuditLogs: () => request<{ audit_logs: AuditLogEntry[] }>('/admin/audit-logs?limit=100'),
  testMasking: (body: { masking_presets: MaskingPresets; masking_custom_rules: MaskingRule[]; sample_text: string }) =>
    request<{ masked_text: string; match_count: number; matched_rules: string[] }>('/admin/masking/test', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  retentionPreview: (retentionDays?: number) => {
    const qs = retentionDays !== undefined ? `?retention_days=${encodeURIComponent(String(retentionDays))}` : '';
    return request<RetentionPreview>(`/admin/logs/retention-preview${qs}`);
  },
  runRetention: () =>
    request<{ expired_bodies: number; expired_states: number }>('/admin/logs/run-retention', { method: 'POST' }),
  adminLegalTemplates: () => request<{ templates: LegalDocument[] }>('/admin/legal-templates'),
  adminLegalDocuments: () =>
    request<{ legal_enabled: boolean; documents: LegalDocument[]; logging_summary: LoggingSummary }>(
      '/admin/legal-documents',
    ),
  createLegalDocument: (body: unknown) =>
    request<LegalDocument>('/admin/legal-documents', { method: 'POST', body: JSON.stringify(body) }),
  updateLegalDocument: (id: string, body: unknown) =>
    request<LegalDocument>(`/admin/legal-documents/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteLegalDocument: (id: string) =>
    request<{ ok: boolean }>(`/admin/legal-documents/${id}`, { method: 'DELETE' }),
};
