import type { TFunction } from 'i18next';

const PERM_KEY_MAP: Record<string, string> = {
  'self.keys': 'labels.perm_self_keys',
  'self.usage': 'labels.perm_self_usage',
  'self.byok': 'labels.perm_self_byok',
  'self.playground': 'labels.perm_self_playground',
  'admin.settings': 'labels.perm_admin_settings',
  'admin.update': 'labels.perm_admin_update',
  'admin.providers': 'labels.perm_admin_providers',
  'admin.models': 'labels.perm_admin_models',
  'admin.users': 'labels.perm_admin_users',
  'admin.groups': 'labels.perm_admin_groups',
  'admin.billing': 'labels.perm_admin_billing',
  'admin.logs.metadata': 'labels.perm_admin_logs_metadata',
  'admin.logs.body': 'labels.perm_admin_logs_body',
  'admin.logs.scoped.metadata': 'labels.perm_admin_logs_scoped_metadata',
  'admin.logs.scoped.body': 'labels.perm_admin_logs_scoped_body',
  'admin.logs.delete': 'labels.perm_admin_logs_delete',
  'admin.logs.export': 'labels.perm_admin_logs_export',
};

const ADAPTER_KEY_MAP: Record<string, string> = {
  openai_chat: 'labels.adapter_openai_chat',
  openai_responses: 'labels.adapter_openai_responses',
  anthropic_messages: 'labels.adapter_anthropic_messages',
  gemini_native: 'labels.adapter_gemini_native',
  openai_embeddings: 'labels.adapter_openai_embeddings',
  gemini_embeddings: 'labels.adapter_gemini_embeddings',
};

const AUTH_TYPE_KEY_MAP: Record<string, string> = {
  api_key: 'labels.auth_api_key',
  custom_header: 'labels.auth_custom_header',
  none: 'labels.auth_none',
  codex_oauth: 'labels.auth_codex_oauth',
};

const LOG_STATUS_KEY_MAP: Record<string, string> = {
  success: 'labels.status_success',
  error: 'labels.status_error',
  quota_exceeded: 'labels.status_quota_exceeded',
  rate_limited: 'labels.status_rate_limited',
  aborted: 'labels.status_aborted',
};

const BODY_REASON_KEY_MAP: Record<string, string> = {
  forced: 'labels.bodyReason_forced',
  user_opt_in: 'labels.bodyReason_user_opt_in',
  disabled: 'labels.bodyReason_disabled',
  opt_out: 'labels.bodyReason_opt_out',
  none: 'labels.bodyReason_disabled',
};

const DOC_TYPE_KEY_MAP: Record<string, string> = {
  terms: 'labels.docType_terms',
  privacy: 'labels.docType_privacy',
  logging_notice: 'labels.docType_logging_notice',
  custom: 'labels.docType_custom',
};

export function formatPermissionLabel(t: TFunction, perm: string): string {
  const k = PERM_KEY_MAP[perm];
  return k ? t(k) : perm;
}

export function formatAdapterLabel(t: TFunction, adapter: string): string {
  const k = ADAPTER_KEY_MAP[adapter];
  return k ? t(k) : adapter;
}

export function formatAuthTypeLabel(t: TFunction, authType: string): string {
  const k = AUTH_TYPE_KEY_MAP[authType];
  return k ? t(k) : authType;
}

export function formatQuotaModeLabel(t: TFunction, mode: string): string {
  switch (mode) {
    case 'unlimited':
      return t('common.unlimited');
    case 'tokens':
      return t('labels.quotaMode_tokens');
    case 'usd':
      return t('labels.quotaMode_usd');
    default:
      return mode;
  }
}

export function formatResetCycleLabel(
  t: TFunction,
  cycle: string,
  resetDay?: number,
  resetIntervalDays?: number,
): string {
  switch (cycle) {
    case 'daily':
      return t('labels.resetCycle_daily');
    case 'monthly_day':
      return resetDay
        ? t('labels.resetCycle_monthly_day_val', { day: resetDay })
        : t('labels.resetCycle_monthly_day');
    case 'signup_interval':
      return resetIntervalDays
        ? t('labels.resetCycle_signup_interval_val', { days: resetIntervalDays })
        : t('labels.resetCycle_signup_interval');
    case 'never':
      return t('labels.resetCycle_never');
    default:
      return cycle;
  }
}

export function formatLogStatusLabel(t: TFunction, status: string): string {
  const k = LOG_STATUS_KEY_MAP[status];
  return k ? t(k) : status;
}

export function formatBodyReasonLabel(t: TFunction, reason: string): string {
  const k = BODY_REASON_KEY_MAP[reason];
  return k ? t(k) : reason;
}

export function formatDocTypeLabel(t: TFunction, docType: string): string {
  const k = DOC_TYPE_KEY_MAP[docType];
  return k ? t(k) : docType;
}


const AUDIT_ACTION_KEY_MAP: Record<string, string> = {
  'api_key.admin_revoke': 'auditActions.api_key_admin_revoke',
  'auth.oidc_login': 'auditActions.auth_oidc_login',
  'auth.password_changed': 'auditActions.auth_password_changed',
  'auth.saml_login': 'auditActions.auth_saml_login',
  'auth.totp_disabled': 'auditActions.auth_totp_disabled',
  'auth.totp_enabled': 'auditActions.auth_totp_enabled',
  'auth.totp_recovery_used': 'auditActions.auth_totp_recovery_used',
  'auth_config.update': 'auditActions.auth_config_update',
  'invite.create': 'auditActions.invite_create',
  'invite.redeemed': 'auditActions.invite_redeemed',
  'invite.revoke': 'auditActions.invite_revoke',
  'legal.create': 'auditActions.legal_create',
  'legal.delete': 'auditActions.legal_delete',
  'legal.update': 'auditActions.legal_update',
  'log.admin_body_hard_delete': 'auditActions.log_admin_body_hard_delete',
  'log.admin_purge': 'auditActions.log_admin_purge',
  'log.admin_body_view': 'auditActions.log_admin_body_view',
  'log.dataset_export': 'auditActions.log_dataset_export',
  'log.user_soft_delete': 'auditActions.log_user_soft_delete',
  'logs.run_retention': 'auditActions.logs_run_retention',
  'policy_group.create': 'auditActions.policy_group_create',
  'policy_group.delete': 'auditActions.policy_group_delete',
  'policy_group.update': 'auditActions.policy_group_update',
  'provider.create': 'auditActions.provider_create',
  'provider.delete': 'auditActions.provider_delete',
  'provider.models_import': 'auditActions.provider_models_import',
  'provider.update': 'auditActions.provider_update',
  'settings.update': 'auditActions.settings_update',
  'upstream_models.openrouter_pricing': 'auditActions.upstream_models_openrouter_pricing',
  'user.admin_reset_2fa': 'auditActions.user_admin_reset_2fa',
  'user.balance.adjust': 'auditActions.user_balance_adjust',
  'user.update': 'auditActions.user_update',
};

const AUDIT_TARGET_KEY_MAP: Record<string, string> = {
  api_key: 'auditTargets.api_key',
  auth: 'auditTargets.auth',
  invite_link: 'auditTargets.invite_link',
  legal_document: 'auditTargets.legal_document',
  policy_group: 'auditTargets.policy_group',
  provider_instance: 'auditTargets.provider_instance',
  request_log: 'auditTargets.request_log',
  system_settings: 'auditTargets.system_settings',
  upstream_model: 'auditTargets.upstream_model',
  user: 'auditTargets.user',
  user_provider_key: 'auditTargets.user_provider_key',
  virtual_model: 'auditTargets.virtual_model',
};

export function formatAuditActionLabel(t: TFunction, action: string): string {
  const key = AUDIT_ACTION_KEY_MAP[action];
  return key ? t(key) : action;
}

export function formatAuditTargetTypeLabel(t: TFunction, targetType: string): string {
  const key = AUDIT_TARGET_KEY_MAP[targetType];
  return key ? t(key) : targetType;
}

export function summarizeAuditDetails(details: Record<string, unknown> | undefined | null): string {
  const entries = Object.entries(details || {});
  if (entries.length === 0) return '-';
  return entries
    .slice(0, 2)
    .map(([key, value]) => {
      if (value === null || value === undefined) return `${key}=null`;
      if (typeof value === 'boolean' || typeof value === 'number') return `${key}=${value}`;
      if (Array.isArray(value)) return `${key}[${value.length}]`;
      if (typeof value === 'object') return `${key}{…}`;
      const text = String(value);
      return `${key}=${text.length > 20 ? `${text.slice(0, 20)}…` : text}`;
    })
    .join(', ');
}
