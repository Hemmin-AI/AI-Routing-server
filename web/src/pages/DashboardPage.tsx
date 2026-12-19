import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ShieldCheck } from 'lucide-react';
import { api, APIError, type AdminSummaryResponse, type PolicyGroup, type UsageTotals, type UserLogEntry } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost, type DisplaySettings } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { formatLogStatusLabel, formatQuotaModeLabel, formatResetCycleLabel } from '@/lib/labels';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { QuickStartChecklist, type ChecklistStep } from '@/components/QuickStartChecklist';

interface UsagePayload {
  policy_group: PolicyGroup;
  period_start: string;
  period_end?: string;
  period_used_tokens: number;
  period_used_nano_usd: number;
  period_reserved_tokens?: number;
  period_reserved_usd?: number;
  topup_tokens: number;
  topup_nano_usd: number;
  allowed_models: string[];
  shared_usage?: UsageTotals;
  byok_usage?: UsageTotals;
  has_successful_request?: boolean;
  quota_state?: 'unlimited' | 'none' | 'active' | 'exhausted';
  has_available_quota_or_balance?: boolean;
  has_topup_balance?: boolean;
  display: DisplaySettings;
}

export function DashboardPage() {
  const { t } = useTranslation();
  const { user, isAdmin, hasPermission, effectiveLogging, totpStatus, byokEnabled } = useAuth();
  const canSetupAdmin =
    isAdmin &&
    hasPermission('admin.providers') &&
    hasPermission('admin.models') &&
    hasPermission('admin.groups');
  const [data, setData] = useState<UsagePayload | null>(null);
  const [adminSummary, setAdminSummary] = useState<AdminSummaryResponse | null>(null);
  const [activeKeyCount, setActiveKeyCount] = useState(0);
  const [usageBlocked, setUsageBlocked] = useState(false);
  const [recentLogs, setRecentLogs] = useState<UserLogEntry[]>([]);
  const [hasEnabledByokKey, setHasEnabledByokKey] = useState(false);
  const [copiedConfig, setCopiedConfig] = useState('');

  const copyText = async (key: string, value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedConfig(key);
      window.setTimeout(() => setCopiedConfig((prev) => (prev === key ? '' : prev)), 2000);
    } catch {
      // ignore clipboard failures
    }
  };

  const canRouterKeys = hasPermission('self.keys');
  const canUseKeys = canRouterKeys || byokEnabled;

  useEffect(() => {
    if (canRouterKeys) {
      api
        .myKeys()
        .then((res) => setActiveKeyCount(res.keys.filter((k) => k.status === 'active').length))
        .catch(() => {});
    } else {
      setActiveKeyCount(0);
    }
    if (canSetupAdmin) {
      api.adminSummary().then(setAdminSummary).catch(() => {});
    }
  }, [canSetupAdmin, canRouterKeys]);

  useEffect(() => {
    if (!byokEnabled) {
      setHasEnabledByokKey(false);
      return;
    }
    api
      .myBYOK()
      .then((res) => setHasEnabledByokKey((res.byok_keys || []).some((k) => k.enabled)))
      .catch(() => setHasEnabledByokKey(false));
  }, [byokEnabled]);

  useEffect(() => {
    if (effectiveLogging && !effectiveLogging.self_usage_allowed) {
      setUsageBlocked(true);
      return;
    }
    if (hasPermission('self.usage')) {
      api
        .myLogs(new URLSearchParams({ limit: '5', offset: '0' }))
        .then((res) => setRecentLogs(res.logs || []))
        .catch(() => setRecentLogs([]));
    }
    api
      .myUsage()
      .then((res) => {
        setData(res);
        setUsageBlocked(false);
      })
      .catch((err) => {
        if (err instanceof APIError && err.code === 'usage_view_disabled') {
          setUsageBlocked(true);
        }
      });
  }, [effectiveLogging, hasPermission]);

  if (!data && !usageBlocked) {
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  const g = data?.policy_group || user?.policy_group;
  const isBlockedZero =
    data &&
    g &&
    g.quota_mode !== 'unlimited' &&
    g.quota_limit === 0 &&
    data.topup_tokens === 0 &&
    data.topup_nano_usd === 0;

  const baseUrl = window.location.origin;

  const adminSetupNeeded =
    canSetupAdmin &&
    adminSummary &&
    (adminSummary.provider_count === 0 ||
      adminSummary.upstream_model_count === 0 ||
      adminSummary.virtual_model_count === 0 ||
      activeKeyCount === 0);

  const hasAllowedModels = (data?.allowed_models?.length ?? 0) > 0;
  const hasAnyTopupBalance = Boolean(data && (data.topup_tokens > 0 || data.topup_nano_usd > 0));
  const quotaExhausted = data?.quota_state
    ? data.quota_state === 'exhausted'
    : Boolean(
        data &&
          g &&
          ((g.quota_mode === 'tokens' &&
            g.quota_limit > 0 &&
            data.period_used_tokens >= g.quota_limit &&
            !hasAnyTopupBalance) ||
            (g.quota_mode === 'usd' &&
              g.quota_limit > 0 &&
              data.period_used_nano_usd >= g.quota_limit &&
              !hasAnyTopupBalance)),
      );
  const reservedQuotaRaw = data
    ? g?.quota_mode === 'usd'
      ? (data.period_reserved_usd ?? 0)
      : (data.period_reserved_tokens ?? 0)
    : 0;
  const hasReservedQuota = Boolean(
    data && g && g.quota_mode !== 'unlimited' && (g.quota_limit ?? 0) > 0 && reservedQuotaRaw > 0,
  );
  const quotaUsedRaw = data
    ? g?.quota_mode === 'usd'
      ? data.period_used_nano_usd
      : data.period_used_tokens
    : 0;
  const quotaRemainingRaw = Math.max(0, (g?.quota_limit ?? 0) - quotaUsedRaw - reservedQuotaRaw);
  const formatQuotaValue = (value: number) =>
    g?.quota_mode === 'usd' ? formatCost(value, data?.display) : formatTokens(value);
  const hasTopupBalance = data?.has_topup_balance ?? hasAnyTopupBalance;
  const hasQuotaOrBalance = data
    ? data.has_available_quota_or_balance ?? Boolean(!isBlockedZero && !quotaExhausted)
    : false;
  const byokReady = byokEnabled && hasEnabledByokKey;
  const serviceReady = hasAllowedModels && (hasQuotaOrBalance || byokReady);
  const hasActiveKey = activeKeyCount > 0;
  const hasSuccessfulRequest =
    Boolean(data?.has_successful_request) || recentLogs.some((l) => l.status === 'success');
  const quotaBlocking = !hasQuotaOrBalance && !byokReady;
  const topupParts: string[] = [];
  if (data) {
    if (data.topup_nano_usd > 0) topupParts.push(formatCost(data.topup_nano_usd, data.display));
    if (data.topup_tokens > 0) topupParts.push(`${formatTokens(data.topup_tokens)} ${t('common.tokens')}`);
  }
  const topupBalanceLabel = topupParts.join(' + ') || '0';
  const unavailableReasons: string[] = [];
  if (data) {
    if (!hasAllowedModels) unavailableReasons.push(t('dashboard.noAllowedModelsNotice'));
    if (quotaBlocking) {
      if (quotaExhausted && g) {
        const usedLabel =
          g.quota_mode === 'usd' && data.display
            ? formatCost(data.period_used_nano_usd, data.display)
            : formatTokens(data.period_used_tokens);
        const limitLabel =
          g.quota_mode === 'usd' && data.display
            ? formatCost(g.quota_limit, data.display)
            : formatTokens(g.quota_limit);
        const resetLabel = data.period_end ? formatDateTime(data.period_end) : '-';
        if (hasReservedQuota) {
          unavailableReasons.push(
            t('dashboard.quotaExhaustedNoticeReserved', {
              used: usedLabel,
              reserved: formatQuotaValue(reservedQuotaRaw),
              limit: limitLabel,
              reset: resetLabel,
            }),
          );
        } else {
          unavailableReasons.push(
            t('dashboard.quotaExhaustedNotice', {
              used: usedLabel,
              limit: limitLabel,
              reset: resetLabel,
            }),
          );
        }
      } else {
        unavailableReasons.push(
          byokEnabled ? t('dashboard.quotaZeroWarningByok') : t('dashboard.quotaZeroWarningNoByok'),
        );
      }
    }
  }
  const unavailableAction =
    quotaBlocking && quotaExhausted
      ? t('dashboard.quotaExhaustedAction')
      : byokEnabled
        ? t('dashboard.serviceUnavailableActionByok')
        : t('dashboard.serviceUnavailableActionAdmin');
  const checklistSteps: ChecklistStep[] = [
    {
      id: 'quota',
      title: t('checklist.userStep1Title'),
      desc: serviceReady
        ? t('checklist.userStep1ReadyDesc')
        : byokEnabled
          ? t('dashboard.quickStartPrepareDesc')
          : t('dashboard.quickStartPrepareDescNoByok'),
      done: serviceReady,
    },
    ...(canUseKeys
      ? [
          {
            id: 'keys',
            title: canRouterKeys ? t('checklist.userStep2Title') : t('byok.tabTitle'),
            desc: canRouterKeys
              ? t('checklist.adminStep4Desc', { count: activeKeyCount })
              : t('byok.desc'),
            done: hasActiveKey,
            to: canRouterKeys ? '/keys' : '/keys?tab=byok',
            actionLabel: canRouterKeys ? t('nav.apiKeys') : t('byok.addKey'),
          },
        ]
      : []),
    {
      id: 'connect',
      title: t('checklist.userStep3Title'),
      desc: t('checklist.userStep3Desc'),
      done: hasSuccessfulRequest,
    },
  ];

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between gap-2">
        <h1 className="text-2xl font-bold">{t('dashboard.title')}</h1>
        {g && <Badge variant="secondary">{g.name}</Badge>}
      </div>

      {unavailableReasons.length > 0 && (
        <Alert variant="warning">
          <div className="space-y-1.5 text-sm">
            <div className="font-semibold">{t('dashboard.serviceUnavailableTitle')}</div>
            <ul className="list-disc pl-5 text-xs space-y-0.5">
              {unavailableReasons.map((reason) => (
                <li key={reason}>{reason}</li>
              ))}
            </ul>
            <div className="text-xs">{unavailableAction}</div>
          </div>
        </Alert>
      )}
      {quotaExhausted && hasTopupBalance && hasQuotaOrBalance && hasAllowedModels && (
        <Alert variant="warning">
          <div className="space-y-1 text-xs">
            <div className="font-semibold">
              {t(hasReservedQuota ? 'dashboard.quotaReservedTopupTitle' : 'dashboard.quotaExhaustedTopupTitle')}
            </div>
            <div>
              {t(hasReservedQuota ? 'dashboard.quotaReservedTopupDesc' : 'dashboard.quotaExhaustedTopupDesc', {
                balance: topupBalanceLabel,
              })}
            </div>
          </div>
        </Alert>
      )}
      {usageBlocked && <Alert variant="warning">{t('dashboard.usageViewDisabled')}</Alert>}

      {adminSetupNeeded && (
        <Alert variant="warning">
          <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
            <span>{t('dashboard.adminSetupNotice')}</span>
            <Button asChild variant="outline" size="sm">
              <Link to="/admin">{t('dashboard.goToAdminDashboard')}</Link>
            </Button>
          </div>
        </Alert>
      )}

      {!isAdmin && canUseKeys && data && (
        <QuickStartChecklist
          title={t('checklist.userTitle')}
          description={t('checklist.userDesc')}
          steps={checklistSteps}
          collapsible
          defaultOpen={false}
          hideWhenComplete
        />
      )}

      {data && g && (
        <div className="grid gap-4 md:grid-cols-3">
          <Card>
            <CardHeader>
              <CardDescription>{t('dashboard.policyGroup')}</CardDescription>
              <CardTitle>{g.name}</CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground space-y-1">
              <div>
                {t('groups.quotaMode')}:{' '}
                <span className="font-medium text-foreground">{formatQuotaModeLabel(t, g.quota_mode)}</span>
              </div>
              <div>
                {t('groups.resetCycle')}:{' '}
                <span className="font-medium text-foreground">
                  {formatResetCycleLabel(t, g.reset_cycle, g.reset_day, g.reset_interval_days)}
                </span>
              </div>
              {data.period_end && (
                <div>
                  {t('dashboard.nextReset')}: {formatDateTime(data.period_end)}
                </div>
              )}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardDescription>{t('dashboard.quotaUsed')}</CardDescription>
              <CardTitle>
                {g.quota_mode === 'unlimited'
                  ? t('common.unlimited')
                  : g.quota_limit === 0
                    ? t('dashboard.quotaNotAssigned')
                    : quotaExhausted
                      ? t('dashboard.quotaExhaustedShort')
                      : g.quota_mode === 'tokens'
                        ? `${formatTokens(data.period_used_tokens)} / ${formatTokens(g.quota_limit)}`
                        : `${formatCost(data.period_used_nano_usd, data.display)} / ${formatCost(g.quota_limit, data.display)}`}
              </CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground space-y-1">
              {hasReservedQuota ? (
                <div className="space-y-1 rounded-md border bg-muted/20 p-2">
                  <div className="flex items-center justify-between gap-2">
                    <span>{t('dashboard.quotaUsedLabel')}</span>
                    <span className="font-medium text-foreground">{formatQuotaValue(quotaUsedRaw)}</span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span>{t('dashboard.quotaInFlightLabel')}</span>
                    <span className="font-medium text-foreground">{formatQuotaValue(reservedQuotaRaw)}</span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span>{t('dashboard.quotaAvailableLabel')}</span>
                    <span className="font-medium text-foreground">{formatQuotaValue(quotaRemainingRaw)}</span>
                  </div>
                  <p className="pt-1 text-[11px] text-muted-foreground">{t('dashboard.quotaReservedNote')}</p>
                </div>
              ) : (
                <div>
                  {formatTokens(data.period_used_tokens)} {t('common.tokens')} ·{' '}
                  {formatCost(data.period_used_nano_usd, data.display)}
                </div>
              )}
              {data.byok_usage && data.byok_usage.total_requests > 0 && (
                <div className="text-primary">
                  {t('byok.usageSummary', {
                    reqs: data.byok_usage.total_requests,
                    tokens: formatTokens(data.byok_usage.total_tokens),
                  })}
                </div>
              )}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardDescription>{t('dashboard.topupBalance')}</CardDescription>
              <CardTitle>{formatCost(data.topup_nano_usd, data.display)}</CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground">
              + {formatTokens(data.topup_tokens)} {t('common.tokens')}
            </CardContent>
          </Card>
        </div>
      )}

      {/* Compact Account & Security Summary linking to /account */}
      {(effectiveLogging || totpStatus?.system_enabled) && (
        <Card>
          <CardContent className="py-4 flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <ShieldCheck className="h-4 w-4 text-primary shrink-0" />
              <span className="font-medium">{t('nav.accountSecurity')}</span>
              {totpStatus?.system_enabled && (
                <Badge variant={totpStatus.user_enabled ? 'success' : 'secondary'}>
                  2FA: {totpStatus.user_enabled ? t('common.enabled') : t('account.totpNotRegistered')}
                </Badge>
              )}
              {effectiveLogging && (
                <Badge variant={effectiveLogging.should_log ? 'warning' : 'secondary'}>
                  {effectiveLogging.should_log
                    ? effectiveLogging.reason === 'forced'
                      ? t('dashboard.loggingActiveForced')
                      : t('dashboard.loggingActiveOptIn')
                    : t('dashboard.loggingInactive')}
                </Badge>
              )}
            </div>
            <Button asChild variant="outline" size="sm">
              <Link to="/account">{t('dashboard.manageAccountSecurity')}</Link>
            </Button>
          </CardContent>
        </Card>
      )}

      <Card>
        <CardHeader className="pb-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <CardTitle>{t('dashboard.recentRequests')}</CardTitle>
            <Button asChild variant="outline" size="sm">
              <Link to="/logs">{t('dashboard.viewAllLogs')}</Link>
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          {recentLogs.length === 0 ? (
            <p className="text-xs text-muted-foreground">{t('logs.noLogs')}</p>
          ) : (
            <div className="space-y-1.5">
              {recentLogs.map((l) => (
                <div
                  key={l.id}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs"
                >
                  <div className="min-w-0 flex-1">
                    <div className="font-mono font-medium truncate">{l.requested_model}</div>
                    <div className="text-[11px] text-muted-foreground">
                      {formatDateTime(l.created_at)} · {l.api_key_name || '-'}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                    <span className="text-muted-foreground">{formatTokens(l.total_tokens)} tok</span>
                    <span className="font-medium">
                      {l.is_byok ? <Badge variant="outline">BYOK</Badge> : formatCost(l.cost_nano_usd, data?.display)}
                    </span>
                    <Badge variant={l.status === 'success' ? 'success' : 'destructive'}>
                      {formatLogStatusLabel(t, l.status)}
                    </Badge>
                  </div>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      <div className="grid gap-4 md:grid-cols-2 min-w-0">
        {data && (
          <Card className="min-w-0">
            <CardHeader>
              <CardTitle>{t('dashboard.allowedModels')}</CardTitle>
            </CardHeader>
            <CardContent>
              {data.allowed_models.length === 0 ? (
                <p className="text-sm text-muted-foreground">{t('dashboard.noAllowedModels')}</p>
              ) : (
                <div className="flex flex-wrap gap-2">
                  {data.allowed_models.map((m) => (
                    <Badge key={m} variant="outline">
                      {m}
                    </Badge>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>
        )}

        <Card className="min-w-0">
          <CardHeader>
            <div className="flex flex-wrap items-start justify-between gap-2">
              <div className="min-w-0">
                <CardTitle>{t('dashboard.clientConfig')}</CardTitle>
                <CardDescription>{t('dashboard.clientConfigDesc')}</CardDescription>
              </div>
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="shrink-0"
                onClick={() => copyText('base', baseUrl)}
              >
                {copiedConfig === 'base' ? t('common.copied') : t('dashboard.copyBaseUrl')}
              </Button>
            </div>
          </CardHeader>
          <CardContent className="space-y-2 text-xs font-mono min-w-0">
            {[
              { key: 'openai', label: '# OpenAI / Codex CLI / OpenWebUI', line: `OPENAI_BASE_URL=${baseUrl}/v1` },
              { key: 'anthropic', label: '# Claude Code (Anthropic Messages)', line: `ANTHROPIC_BASE_URL=${baseUrl}` },
              { key: 'gemini', label: '# Gemini CLI / GenAI SDK', line: `GOOGLE_GEMINI_BASE_URL=${baseUrl}` },
            ].map((item) => (
              <div key={item.key} className="p-2.5 rounded bg-muted space-y-1 min-w-0">
                <div className="flex items-center justify-between gap-2">
                  <div className="text-[11px] text-muted-foreground font-sans min-w-0 truncate">{item.label}</div>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="h-6 px-2 text-[11px] shrink-0"
                    onClick={() => copyText(item.key, item.line)}
                  >
                    {copiedConfig === item.key ? t('common.copied') : t('common.copy')}
                  </Button>
                </div>
                <div className="overflow-x-auto">
                  <div className="whitespace-pre">{item.line}</div>
                </div>
              </div>
            ))}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
