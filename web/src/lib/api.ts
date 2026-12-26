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
  logging_policy_signature?: string;
}

export interface AcceptedDocument {
  id: string;
  version: number;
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

export interface LogPurgePreview {
  request_logs: number;
  bodies: number;
  response_states: number;
}

export type LogPurgeMode = 'bodies' | 'logs';

export interface LogPurgeResult {
  deleted_request_logs: number;
  deleted_bodies: number;
  deleted_response_states: number;
}

export interface UsageTotals {
  total_requests: number;
  total_tokens: number;
  total_nano_usd: number;
}

export interface UsageStatsTotals {
  requests: number;
  success: number;
  error: number;
  aborted: number;
  total_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  cost_nano_usd: number;
}

export interface ModelUsageStat {
  model: string;
  requests: number;
  total_tokens: number;
  cost_nano_usd: number;
}

export interface OriginUsageStat {
  origin: 'api_key' | 'playground' | string;
  requests: number;
  total_tokens: number;
  cost_nano_usd: number;
}

export interface UserUsageStats {
  totals: UsageStatsTotals;
  by_model: ModelUsageStat[];
  by_origin: OriginUsageStat[];
}

export interface SessionSummary {
  session_id: string;
  session_source?: string;
  first_at: string;
  last_at: string;
  requests: number;
  total_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  cost_nano_usd: number;
  models: string[];
}

export interface ConversationMessage {
  role: string;
  content?: unknown;
  tool_calls?: unknown;
  tool_call_id?: string;
  name?: string;
}

export interface ConversationSessionDetail {
  session_id: string;
  logs: UserLogEntry[];
  transcript: ConversationMessage[];
  body_view_allowed: boolean;
  has_more: boolean;
  total: number;
  limit: number;
  offset: number;
}

export interface AdminOverviewTotals {
  requests: number;
  success: number;
  error: number;
  aborted: number;
  total_tokens: number;
  cost_nano_usd: number;
  avg_latency_ms: number;
}

export interface AdminOverviewTrendPoint {
  bucket: string;
  requests: number;
  error: number;
  total_tokens: number;
  cost_nano_usd: number;
}

export interface AdminOverviewError {
  id: string;
  request_id: string;
  created_at: string;
  status: string;
  http_status: number;
  error_code: string;
  requested_model: string;
  user_id: string;
  user_email: string;
  provider_name: string;
  latency_ms: number;
  cost_nano_usd: number;
}

export interface AdminOverviewProvider {
  id: string;
  name: string;
  enabled: boolean;
  requests: number;
  errors: number;
  last_error_at?: string;
}

export interface AdminOverviewData {
  totals: AdminOverviewTotals;
  trend: AdminOverviewTrendPoint[];
  by_model: ModelUsageStat[];
  recent_errors: AdminOverviewError[];
  providers: AdminOverviewProvider[];
}

export interface AdminSummaryResponse {
  summary: UsageTotals;
  shared_usage?: UsageTotals;
  byok_usage?: UsageTotals;
  overview?: AdminOverviewData;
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

export interface TOTPStatus {
  system_enabled: boolean;
  user_enabled: boolean;
  policy: 'optional' | 'required';
  enrollment_required: boolean;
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
  log_view_group_ids: string[];
  log_force_override: boolean | null;
  log_user_choice_override: boolean | null;
  log_self_view_override: boolean | null;
  log_self_delete_override: boolean | null;
  log_self_usage_override: boolean | null;
  created_at: string;
  updated_at: string;
}

export interface PolicyGroupTemplate {
  slug: string;
  name: string;
  description: string;
  quota_mode: 'unlimited' | 'tokens' | 'usd';
  quota_limit: number;
  reset_cycle: 'daily' | 'monthly_day' | 'signup_interval' | 'never';
  permissions: string[];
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
  totp_enabled?: boolean;
  external_idp?: string;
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
  byok_mode: 'auto' | 'shared_only' | 'byok_only';
  sub_limit_mode: 'none' | 'tokens' | 'usd';
  sub_limit_value: number;
  used_tokens: number;
  used_nano_usd: number;
  last_used_at?: string;
  revoked_at?: string;
  created_at: string;
}

export interface UserProviderKey {
  id: string;
  user_id: string;
  name: string;
  adapter_type: string;
  base_url: string;
  auth_type: 'api_key' | 'custom_header';
  key_prefix: string;
  allowed_models: string[];
  prefer_byok: boolean;
  enabled: boolean;
  last_used_at?: string;
  created_at: string;
  updated_at: string;
}

export interface InviteLink {
  id: string;
  code: string;
  created_by?: string;
  creator_email?: string;
  policy_group_id: string;
  policy_group_name?: string;
  initial_topup_tokens: number;
  initial_topup_nano_usd: number;
  invited_email: string;
  memo: string;
  max_uses: number;
  used_count: number;
  expires_at?: string;
  revoked_at?: string;
  created_at: string;
}

export interface InvitePreview {
  valid: boolean;
  code: string;
  policy_group_name: string;
  invited_email: string;
  initial_topup_tokens: number;
  initial_topup_nano_usd: number;
  expires_at?: string;
  logging_policy_signature?: string;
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
  is_byok: boolean;
  status: string;
  http_status: number;
  usage_status: string;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  reasoning_tokens: number;
  total_tokens: number;
  cost_nano_usd: number;
  latency_ms: number;
  body_logged: boolean;
  body_masked: boolean;
  body_expired: boolean;
  session_id?: string;
  session_source?: string;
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
  body_hard_deleted_at?: string;
  user_deleted_at?: string;
  fallback_attempts?: number;
}

export interface ProviderInstance {
  id: string;
  name: string;
  adapter_type: string;
  base_url: string;
  auth_type: string;
  has_credentials: boolean;
  key_count?: number;
  key_pool_hints?: string[];
  extra_headers: Record<string, string>;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface CodexLoginStart {
  provider_id: string;
  authorization_url: string;
  state: string;
  redirect_uri: string;
  expires_at: string;
}

export interface CodexLoginResult {
  provider_id: string;
  status: string;
  account_id?: string;
  email?: string;
  plan_type?: string;
}

export interface CodexDeviceLoginStart {
  provider_id: string;
  verification_url: string;
  user_code: string;
  interval_seconds: number;
  expires_at: string;
}

export interface CodexOAuthStatus {
  provider_id: string;
  connected: boolean;
  status: string;
  login_status?: string;
  account_id?: string;
  email?: string;
  plan_type?: string;
  token_expires_at?: string;
  token_expired: boolean;
  has_refresh_token: boolean;
  login_expires_at?: string;
  verification_url?: string;
  user_code?: string;
  error?: string;
}

export interface DiscoveredProviderModel {
  id: string;
  display_name?: string;
  owned_by?: string;
  supported_reasoning_efforts?: string[];
  default_reasoning_effort?: string;
}

export interface ProviderModelImportResult {
  created_upstream: number;
  skipped_upstream: number;
  created_virtual: number;
  skipped_virtual: number;
  virtual_model_names?: string[];
}

export interface PricingTier {
  min_prompt_tokens: number;
  input_nano_usd_per_mtok: number;
  output_nano_usd_per_mtok: number;
  cache_read_nano_usd_per_mtok: number;
  cache_write_nano_usd_per_mtok: number;
  reasoning_nano_usd_per_mtok: number;
  embedding_nano_usd_per_mtok: number;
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
  pricing_tiers?: PricingTier[];
  long_context_threshold_tokens: number;
  long_context_input_nano_usd_per_mtok: number;
  long_context_output_nano_usd_per_mtok: number;
  supported_reasoning_efforts?: string[];
  default_reasoning_effort?: string;
  enabled: boolean;
}

export interface PlaygroundModelPricing {
  input_nano_usd_per_mtok: number;
  output_nano_usd_per_mtok: number;
  cache_read_nano_usd_per_mtok: number;
  cache_write_nano_usd_per_mtok: number;
  reasoning_nano_usd_per_mtok: number;
}

export interface PlaygroundModel {
  name: string;
  description?: string;
  targets?: VirtualModelTarget[];
  supported_reasoning_efforts?: string[];
  default_reasoning_effort?: string;
  pricing?: PlaygroundModelPricing;
}

export interface OpenRouterCatalogModel {
  id: string;
  name: string;
  context_length: number;
  input_nano_usd_per_mtok: number;
  output_nano_usd_per_mtok: number;
  cache_read_nano_usd_per_mtok: number;
  cache_write_nano_usd_per_mtok: number;
  reasoning_nano_usd_per_mtok: number;
  pricing_tiers: PricingTier[];
}

export interface OpenRouterPricingApplyResult {
  catalog_size: number;
  matched: number;
  unmatched: number;
  ambiguous: number;
  updated_models: string[];
  unmatched_models: string[];
  ambiguous_models: string[];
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

export interface SMTPConfig {
  host: string;
  port: number;
  tls_mode: 'starttls' | 'implicit_tls' | 'none';
  username: string;
  from_address: string;
  from_name: string;
}

export interface OIDCConfig {
  provider_name: string;
  issuer_url: string;
  client_id: string;
  scopes: string;
  redirect_url: string;
  auto_create_users: boolean;
  authorization_endpoint: string;
  token_endpoint: string;
  userinfo_endpoint: string;
  jwks_uri: string;
}

export interface SAMLConfig {
  provider_name: string;
  sp_entity_id: string;
  acs_url: string;
  idp_metadata_xml: string;
  idp_entity_id: string;
  idp_sso_url: string;
  idp_cert_pem: string;
  attr_email: string;
  attr_name: string;
  auto_create_users: boolean;
}

export interface SystemSettings {
  self_signup_enabled: boolean;
  display_currency: string;
  exchange_rate_mode: 'fixed' | 'auto';
  fixed_exchange_rate: string;
  auto_exchange_rate: string;
  auto_exchange_rate_currency?: string;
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
  byok_enabled: boolean;
  totp_enabled: boolean;
  totp_admin_policy: 'optional' | 'required';
  totp_user_policy: 'optional' | 'required';
  domain_restriction_enabled: boolean;
  allowed_email_domains: string[];
  email_verification_required: boolean;
  smtp_enabled: boolean;
  smtp_config: SMTPConfig;
  smtp_has_password: boolean;
  oidc_enabled: boolean;
  oidc_config: OIDCConfig;
  oidc_has_client_secret: boolean;
  saml_enabled: boolean;
  saml_config: SAMLConfig;
  admin_network_mode: 'same_port' | 'internal_only' | 'separate_port';
  admin_separate_addr: string;
  admin_allowed_cidrs: string[];
}

export interface SystemVersionInfo {
  version: string;
  commit: string;
  build_date: string;
  go_version: string;
}

export interface UpdateCheckStatus {
  enabled: boolean;
  repo: string;
  channel: string;
  current_version: string;
  latest_version: string;
  update_available: boolean;
  release_url: string;
  release_name: string;
  release_notes: string;
  published_at: string;
  checked_at: string;
  interval_seconds: number;
  error?: string;
}

export interface UpdateHistoryEntry {
  state: string;
  target_version?: string;
  message?: string;
  error?: string;
  backup_path?: string;
  at: string;
}

export interface UpdaterState {
  state: string;
  running: boolean;
  can_rollback?: boolean;
  backup_keep?: number;
  history?: UpdateHistoryEntry[];
  target_version?: string;
  previous_version?: string;
  message?: string;
  error?: string;
  backup_path?: string;
  started_at?: string;
  updated_at?: string;
}

export interface UpdaterAvailability {
  available: boolean;
  state: UpdaterState;
  error?: string;
}

export interface UpdateSettings {
  enabled: boolean;
  interval_hours: number;
  channel: string;
  notify_webhook_url: string;
  notify_email_enabled: boolean;
  auto_apply_enabled: boolean;
  auto_apply_time: string;
}

export interface SystemUpdateStatus {
  version: SystemVersionInfo;
  update: UpdateCheckStatus;
  updater: UpdaterAvailability;
  settings: UpdateSettings;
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
  logging_policy_signature?: string;
  domain_restriction_enabled?: boolean;
  allowed_email_domains?: string[];
  email_verification_required?: boolean;
  oidc_enabled?: boolean;
  oidc_provider_name?: string;
  saml_enabled?: boolean;
  saml_provider_name?: string;
  totp_enabled?: boolean;
  byok_enabled?: boolean;
}

export interface ProfileResponse {
  user: User;
  csrf_token: string;
  display: DisplaySettings;
  effective_logging: EffectiveLoggingPolicy;
  legal_consent: LegalConsentStatus;
  totp_status?: TOTPStatus;
  byok_enabled?: boolean;
  byok_system_enabled?: boolean;
}

export interface LoginResponse {
  user?: User;
  csrf_token?: string;
  mfa_required?: boolean;
  mfa_token?: string;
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

async function downloadText(
  path: string,
  body: unknown,
): Promise<{ text: string; filename: string; count: number }> {
  const headers = new Headers({
    'Content-Type': 'application/json',
    Accept: 'application/x-ndjson, application/json',
  });
  if (csrfTokenMemory) {
    headers.set('X-CSRF-Token', csrfTokenMemory);
  }
  const resp = await fetch(path, {
    method: 'POST',
    headers,
    credentials: 'include',
    body: JSON.stringify(body),
  });
  const text = await resp.text();
  if (!resp.ok) {
    let parsed: { error?: { code?: string; message?: string } } = {};
    try {
      parsed = JSON.parse(text);
    } catch {
      // ignore
    }
    throw new APIError(
      resp.status,
      parsed?.error?.code || 'http_error',
      parsed?.error?.message || `HTTP ${resp.status}`,
    );
  }
  const cd = resp.headers.get('Content-Disposition') || '';
  const match = cd.match(/filename="([^"]+)"/);
  const filename = match?.[1] || 'ai-routing-export.jsonl';
  const count = Number(resp.headers.get('X-Export-Count') || '0');
  return { text, filename, count };
}

export const api = {
  authStatus: () => request<AuthStatusResponse>('/api/auth/status'),
  validateInvite: (code: string) => request<InvitePreview>(`/api/auth/invite/${encodeURIComponent(code)}`),
  sendVerificationCode: (email: string) =>
    request<{ ok: boolean }>('/api/auth/send-verification-code', {
      method: 'POST',
      body: JSON.stringify({ email }),
    }),
  activeLegal: () =>
    request<{ legal_enabled: boolean; documents: LegalDocument[]; logging_summary: LoggingSummary }>(
      '/api/legal/active',
    ),
  signup: (body: {
    email: string;
    display_name: string;
    password: string;
    accepted_document_ids?: string[];
    accepted_documents?: AcceptedDocument[];
    logging_policy_signature?: string;
    locale?: string;
    invite_code?: string;
    verification_code?: string;
  }) =>
    request<{ user: User; csrf_token: string }>('/api/auth/signup', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  login: (body: { email: string; password: string }) =>
    request<LoginResponse>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  verifyLogin2FA: (body: { mfa_token: string; code: string }) =>
    request<{ user: User; csrf_token: string }>('/api/auth/login/2fa', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  logout: () => request<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),

  profile: () => request<ProfileResponse>('/me/profile'),
  changeMyPassword: (body: { current_password: string; new_password: string }) =>
    request<{ ok: boolean }>('/me/password', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateMyPreferences: (body: { data_sharing_enabled?: boolean; complete_onboarding?: boolean }) =>
    request<{ user: User; effective_logging: EffectiveLoggingPolicy }>('/me/preferences', {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  submitLegalConsent: (body: {
    accepted_document_ids: string[];
    accepted_documents: AcceptedDocument[];
    logging_policy_signature: string;
    locale: string;
  }) =>
    request<{ ok: boolean; legal_consent: LegalConsentStatus }>('/me/legal/consent', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  setupTOTP: () => request<{ secret: string; otpauth_url: string }>('/me/2fa/setup', { method: 'POST' }),
  verifyTOTP: (code: string) =>
    request<{ ok: boolean; recovery_codes: string[] }>('/me/2fa/verify', {
      method: 'POST',
      body: JSON.stringify({ code }),
    }),
  disableTOTP: (body: { password: string; code: string }) =>
    request<{ ok: boolean }>('/me/2fa/disable', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  myKeys: () => request<{ keys: APIKey[] }>('/me/keys'),
  createMyKey: (body: {
    name: string;
    forced_model?: string;
    byok_mode?: 'auto' | 'shared_only' | 'byok_only';
    sub_limit_mode: string;
    sub_limit_value: number;
  }) =>
    request<{ key: APIKey; raw_key: string }>('/me/keys', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateMyKey: (
    id: string,
    body: {
      forced_model: string;
      byok_mode?: 'auto' | 'shared_only' | 'byok_only';
      sub_limit_mode: string;
      sub_limit_value: number;
    },
  ) =>
    request<{ key: APIKey }>(`/me/keys/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),
  revokeMyKey: (id: string) => request<{ ok: boolean }>(`/me/keys/${id}`, { method: 'DELETE' }),

  myBYOK: () => request<{ byok_keys: UserProviderKey[] }>('/me/byok'),
  createBYOK: (body: unknown) =>
    request<UserProviderKey>('/me/byok', { method: 'POST', body: JSON.stringify(body) }),
  updateBYOK: (id: string, body: unknown) =>
    request<UserProviderKey>(`/me/byok/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteBYOK: (id: string) => request<{ ok: boolean }>(`/me/byok/${id}`, { method: 'DELETE' }),

  myUsage: () =>
    request<{
      policy_group: PolicyGroup;
      period_start: string;
      period_end?: string;
      period_used_tokens: number;
      period_used_nano_usd: number;
      topup_tokens: number;
      topup_tokens_total: number;
      topup_nano_usd: number;
      ledger: BalanceLedgerEntry[];
      allowed_models: string[];
      shared_usage?: UsageTotals;
      byok_usage?: UsageTotals;
      display: DisplaySettings;
    }>('/me/usage'),
  myUsageStats: (params: URLSearchParams) =>
    request<UserUsageStats>(`/me/usage/stats?${params.toString()}`),
  myLogs: (params: URLSearchParams) =>
    request<{ logs: UserLogEntry[]; total: number }>(`/me/logs?${params.toString()}`),
  myLogSessions: (params: URLSearchParams) =>
    request<{ sessions: SessionSummary[]; total: number }>(`/me/logs/sessions?${params.toString()}`),
  myLogSessionDetail: (sessionId: string, params?: URLSearchParams) =>
    request<ConversationSessionDetail>(
      `/me/logs/sessions/${encodeURIComponent(sessionId)}${params && params.toString() ? `?${params.toString()}` : ''}`,
    ),
  myLogBody: (id: string) =>
    request<{ log?: UserLogEntry; body: StoredConversationPayload }>(`/me/logs/${id}/body`),
  softDeleteMyLog: (id: string) => request<{ ok: boolean }>(`/me/logs/${id}`, { method: 'DELETE' }),

  adminSummary: (params?: URLSearchParams) =>
    request<AdminSummaryResponse>(`/admin/usage/summary${params && params.toString() ? `?${params.toString()}` : ''}`),
  adminSettings: () => request<SystemSettings>('/admin/settings'),
  adminSystemUpdate: () => request<SystemUpdateStatus>('/admin/system/update'),
  checkSystemUpdate: () =>
    request<SystemUpdateStatus>('/admin/system/update/check', { method: 'POST' }),
  updateSystemUpdateSettings: (body: Partial<UpdateSettings> & { backup_keep?: number }) =>
    request<SystemUpdateStatus>('/admin/system/update/settings', {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  applySystemUpdate: (body: { version: string; confirm: boolean; password: string }) =>
    request<SystemUpdateStatus>('/admin/system/update/apply', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  rollbackSystemUpdate: (body: { confirm: boolean; password: string }) =>
    request<SystemUpdateStatus>('/admin/system/update/rollback', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateAdminSettings: (body: Partial<SystemSettings>) =>
    request<SystemSettings>('/admin/settings', { method: 'PUT', body: JSON.stringify(body) }),
  refreshExchangeRate: () =>
    request<{ rate: string; settings: SystemSettings }>('/admin/settings/refresh-rate', { method: 'POST' }),
  updateAuthConfig: (body: Record<string, unknown>) =>
    request<SystemSettings>('/admin/auth/config', { method: 'PUT', body: JSON.stringify(body) }),
  testSMTP: (body: { to_email: string; smtp_config?: SMTPConfig; smtp_password?: string }) =>
    request<{ ok: boolean; to_email?: string; error?: string }>('/admin/auth/smtp/test', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  testOIDC: (body: { oidc_config?: OIDCConfig }) =>
    request<{ ok: boolean; jwks_count?: number; error?: string }>('/admin/auth/oidc/test', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  testSAML: (body: { saml_config?: SAMLConfig }) =>
    request<{
      valid: boolean;
      idp_entity_id: string;
      idp_sso_url: string;
      cert_subject: string;
      cert_not_before: string;
      cert_not_after: string;
      error?: string;
    }>('/admin/auth/saml/test', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  adminProviders: () => request<{ providers: ProviderInstance[] }>('/admin/providers'),
  createProvider: (body: unknown) =>
    request<ProviderInstance>('/admin/providers', { method: 'POST', body: JSON.stringify(body) }),
  updateProvider: (id: string, body: unknown) =>
    request<ProviderInstance>(`/admin/providers/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteProvider: (id: string) =>
    request<{ ok: boolean }>(`/admin/providers/${id}`, { method: 'DELETE' }),
  discoverProviderModels: (id: string) =>
    request<{ provider_id: string; models: DiscoveredProviderModel[] }>(
      `/admin/providers/${id}/discover-models`,
      { method: 'POST' },
    ),
  importProviderModels: (
    id: string,
    body: {
      models: Array<{
        upstream_model_id: string;
        display_name?: string;
        supported_reasoning_efforts?: string[];
        default_reasoning_effort?: string;
      }>;
      create_virtual_models: boolean;
    },
  ) =>
    request<ProviderModelImportResult>(`/admin/providers/${id}/models/import`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  codexLoginStart: (id: string, body?: { redirect_uri?: string }) =>
    request<CodexLoginStart>(`/admin/providers/${id}/codex/login/start`, {
      method: 'POST',
      body: body ? JSON.stringify(body) : undefined,
    }),
  codexDeviceLoginStart: (id: string) =>
    request<CodexDeviceLoginStart>(`/admin/providers/${id}/codex/device/start`, {
      method: 'POST',
    }),
  codexLoginComplete: (id: string, body: { callback_url?: string; state?: string; code?: string }) =>
    request<CodexLoginResult>(`/admin/providers/${id}/codex/login/complete`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  codexLoginStatus: (id: string) =>
    request<CodexOAuthStatus>(`/admin/providers/${id}/codex/login/status`),
  codexLogout: (id: string) =>
    request<{ ok: boolean; provider_id: string; connected: boolean; status: string }>(
      `/admin/providers/${id}/codex/logout`,
      { method: 'POST' },
    ),

  adminUpstreamModels: () => request<{ upstream_models: UpstreamModel[] }>('/admin/upstream-models'),
  createUpstreamModel: (body: unknown) =>
    request<UpstreamModel>('/admin/upstream-models', { method: 'POST', body: JSON.stringify(body) }),
  updateUpstreamModel: (id: string, body: unknown) =>
    request<UpstreamModel>(`/admin/upstream-models/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  refreshUpstreamModelCapabilities: (id: string) =>
    request<{ model: UpstreamModel; metadata_found: boolean }>(
      `/admin/upstream-models/${id}/refresh-capabilities`,
      { method: 'POST' },
    ),
  deleteUpstreamModel: (id: string) =>
    request<{ ok: boolean }>(`/admin/upstream-models/${id}`, { method: 'DELETE' }),
  adminOpenRouterModels: (refresh = false) =>
    request<{ models: OpenRouterCatalogModel[] }>(
      `/admin/pricing/openrouter/models${refresh ? '?refresh=1' : ''}`,
    ),
  applyOpenRouterPricing: () =>
    request<OpenRouterPricingApplyResult>('/admin/upstream-models/openrouter-pricing', { method: 'POST' }),

  myPlaygroundModels: () => request<{ models: PlaygroundModel[] }>('/me/playground/models'),
  myPlaygroundChat: (body: unknown, signal?: AbortSignal, sessionId?: string) => {
    const headers = new Headers({
      'Content-Type': 'application/json',
      Accept: 'text/event-stream, application/json',
    });
    if (csrfTokenMemory) headers.set('X-CSRF-Token', csrfTokenMemory);
    if (sessionId) headers.set('X-Session-ID', sessionId);
    return fetch('/me/playground/chat', {
      method: 'POST',
      headers,
      credentials: 'include',
      body: JSON.stringify(body),
      signal,
    });
  },

  adminVirtualModels: () => request<{ virtual_models: VirtualModel[] }>('/admin/virtual-models'),
  createVirtualModel: (body: unknown) =>
    request<VirtualModel>('/admin/virtual-models', { method: 'POST', body: JSON.stringify(body) }),
  updateVirtualModel: (id: string, body: unknown) =>
    request<VirtualModel>(`/admin/virtual-models/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteVirtualModel: (id: string) =>
    request<{ ok: boolean }>(`/admin/virtual-models/${id}`, { method: 'DELETE' }),

  adminPolicyGroupTemplates: () =>
    request<{ templates: PolicyGroupTemplate[] }>('/admin/policy-group-templates'),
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
  resetUser2FA: (id: string) =>
    request<{ ok: boolean }>(`/admin/users/${id}/reset-2fa`, { method: 'POST' }),
  topUpUser: (
    id: string,
    body: { delta_tokens: number; delta_nano_usd: number; memo: string; idempotency_key?: string },
    idempotencyKey?: string,
  ) => {
    const key = (idempotencyKey || body.idempotency_key || '').trim();
    const headers: Record<string, string> = {};
    if (key) headers['Idempotency-Key'] = key;
    return request<unknown>(`/admin/users/${id}/topup`, {
      method: 'POST',
      headers,
      body: JSON.stringify(key ? { ...body, idempotency_key: key } : body),
    });
  },
  userLedger: (id: string) => request<{ ledger: BalanceLedgerEntry[] }>(`/admin/users/${id}/ledger`),
  adminUserKeys: (id: string) => request<{ keys: APIKey[] }>(`/admin/users/${id}/keys`),
  adminRevokeUserKey: (userId: string, keyId: string) =>
    request<{ ok: boolean }>(`/admin/users/${userId}/keys/${keyId}`, { method: 'DELETE' }),

  adminInvites: () => request<{ invites: InviteLink[] }>('/admin/invites'),
  createInvite: (body: {
    policy_group_id: string;
    initial_topup_tokens: number;
    initial_topup_nano_usd: number;
    invited_email?: string;
    memo?: string;
    max_uses: number;
    expires_in_hours: number;
    send_email?: boolean;
  }) =>
    request<{ invite: InviteLink; email_sent: boolean; email_error?: string }>('/admin/invites', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  revokeInvite: (id: string) => request<{ ok: boolean }>(`/admin/invites/${id}`, { method: 'DELETE' }),

  adminLogAccounts: () =>
    request<{
      scope_all: boolean;
      users: User[];
      policy_groups: PolicyGroup[];
      providers: Array<{ id: string; name: string }>;
    }>('/admin/logs/accounts'),
  adminLogAccountKeys: (userId: string) =>
    request<{ keys: APIKey[] }>(`/admin/logs/accounts/${userId}/keys`),
  adminLogs: (params: URLSearchParams) =>
    request<{ logs: AdminLogEntry[]; total: number; scope_all: boolean }>(`/admin/logs?${params.toString()}`),
  adminLogSessions: (params: URLSearchParams) =>
    request<{ sessions: SessionSummary[]; total: number; scope_all: boolean }>(
      `/admin/logs/sessions?${params.toString()}`,
    ),
  adminLogSessionDetail: (sessionId: string, params?: URLSearchParams) =>
    request<ConversationSessionDetail & { scope_all: boolean }>(
      `/admin/logs/sessions/${encodeURIComponent(sessionId)}${params && params.toString() ? `?${params.toString()}` : ''}`,
    ),
  adminLogBody: (id: string) =>
    request<{ log: AdminLogEntry; body: StoredConversationPayload }>(`/admin/logs/${id}/body`),
  hardDeleteLogs: (body: { log_ids: string[]; reason: string }) =>
    request<{ deleted_count: number }>('/admin/logs/hard-delete', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  exportLogs: (body: {
    format: 'messages_jsonl' | 'raw_trace_jsonl';
    from?: string;
    to?: string;
    model?: string;
    user_id?: string;
    policy_group_id?: string;
    api_key_id?: string;
    only_success: boolean;
    exclude_soft_deleted: boolean;
    reapply_masking: boolean;
  }) => downloadText('/admin/logs/export', body),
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
  purgeLogsPreview: (params: URLSearchParams) =>
    request<LogPurgePreview>(`/admin/logs/purge-preview?${params.toString()}`),
  purgeLogs: (body: {
    mode: LogPurgeMode;
    from?: string;
    to?: string;
    user_id?: string;
    session_id?: string;
    reason?: string;
  }) =>
    request<LogPurgeResult>('/admin/logs/purge', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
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
