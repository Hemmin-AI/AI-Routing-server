import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ArrowRight, BookOpen, Check, Copy, MessageSquare, Play, ShieldCheck } from 'lucide-react';
import { api, APIError, type AdminSummaryResponse, type PolicyGroup, type UsageTotals, type UserLogEntry, type UserUsageStats } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost, type DisplaySettings } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { formatLogStatusLabel, formatResetCycleLabel } from '@/lib/labels';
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
  topup_tokens_total?: number;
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
  const [monthStats, setMonthStats] = useState<UserUsageStats | null>(null);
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
      const now = new Date();
      const monthStart = new Date(now.getFullYear(), now.getMonth(), 1, 0, 0, 0, 0);
      api
        .myUsageStats(
          new URLSearchParams({ from: monthStart.toISOString(), to: now.toISOString() }),
        )
        .then(setMonthStats)
        .catch(() => setMonthStats(null));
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
  const quotaAssigned = Boolean(g && g.quota_mode !== 'unlimited' && (g.quota_limit ?? 0) > 0);
  const quotaPct = quotaAssigned
    ? Math.min(100, Math.max(0, Math.round(((quotaUsedRaw + reservedQuotaRaw) / (g?.quota_limit || 1)) * 100)))
    : 0;
  const remainingQuotaLabel = !g
    ? '-'
    : g.quota_mode === 'unlimited'
      ? t('common.unlimited')
      : (g.quota_limit ?? 0) <= 0
        ? t('dashboard.quotaNotAssigned')
        : formatQuotaValue(quotaRemainingRaw);
  const monthRequests =
    monthStats?.totals.requests ??
    (data?.shared_usage?.total_requests ?? 0) + (data?.byok_usage?.total_requests ?? 0);
  const monthSuccessRate =
    monthStats && monthStats.totals.requests > 0
      ? Math.round((monthStats.totals.success / monthStats.totals.requests) * 100)
      : null;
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
  const topupTokensTotal = Math.max(0, data?.topup_tokens_total ?? 0);
  const topupTokensRemaining = Math.max(0, data?.topup_tokens ?? 0);
  const topupTokensPct =
    topupTokensTotal > 0
      ? Math.min(
          100,
          Math.max(0, Math.round((Math.min(topupTokensRemaining, topupTokensTotal) / topupTokensTotal) * 100)),
        )
      : 0;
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
      to: '/connect',
      actionLabel: t('nav.connectGuide'),
    },
  ];

  const checklistComplete = checklistSteps.length > 0 && checklistSteps.every((step) => step.done);

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2 min-w-0">
          <h1 className="text-2xl font-bold">{t('dashboard.title')}</h1>
          {g && <Badge variant="secondary">{g.name}</Badge>}
        </div>
        {hasPermission('self.playground') && (
          <Button asChild size="sm">
            <Link to="/playground">
              <MessageSquare className="h-4 w-4" />
              {t('dashboard.openPlayground')}
            </Link>
          </Button>
        )}
      </div>

      {(effectiveLogging || totpStatus?.system_enabled) && (
        <div className="flex flex-wrap items-center gap-2">
          {effectiveLogging && (
            <Link
              to="/account?tab=privacy"
              className="inline-flex items-center gap-1.5 rounded-full border bg-card px-3 py-1 text-xs font-medium text-muted-foreground hover:bg-accent hover:text-foreground transition-colors"
            >
              <ShieldCheck className="h-3.5 w-3.5 text-primary" />
              {effectiveLogging.should_log
                ? effectiveLogging.reason === 'forced'
                  ? t('dashboard.loggingActiveForced')
                  : t('dashboard.loggingActiveOptIn')
                : t('dashboard.loggingInactive')}
            </Link>
          )}
          {totpStatus?.system_enabled && (
            <Link
              to="/account?tab=security"
              className="inline-flex items-center gap-1.5 rounded-full border bg-card px-3 py-1 text-xs font-medium text-muted-foreground hover:bg-accent hover:text-foreground transition-colors"
            >
              <ShieldCheck className="h-3.5 w-3.5 text-primary" />
              2FA: {totpStatus.user_enabled ? t('common.enabled') : t('account.totpNotRegistered')}
            </Link>
          )}
        </div>
      )}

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
          defaultOpen={!checklistComplete}
          hideWhenComplete
        />
      )}

      {data && g && (
        <div className="grid gap-4 md:grid-cols-3">
          <Card>
            <CardHeader className="pb-2">
              <CardDescription>{t('dashboard.remainingQuota')}</CardDescription>
              <CardTitle>
                {remainingQuotaLabel}
                {quotaExhausted && quotaAssigned && (
                  <Badge variant="warning" className="ml-2 align-middle">
                    {t('dashboard.quotaExhaustedShort')}
                  </Badge>
                )}
              </CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground space-y-2">
              {quotaAssigned ? (
                <div className="space-y-1">
                  <div className="flex items-center justify-between text-[11px]">
                    <span>{t('dashboard.quotaUsed')}</span>
                    <span>{quotaPct}%</span>
                  </div>
                  <div className="h-2 w-full overflow-hidden rounded-full bg-muted" aria-hidden="true">
                    <div
                      className="h-full rounded-full bg-primary transition-all"
                      style={{ width: `${quotaPct}%` }}
                    />
                  </div>
                  <div>
                    {formatQuotaValue(quotaUsedRaw + reservedQuotaRaw)} / {formatQuotaValue(g.quota_limit)}
                  </div>
                </div>
              ) : (
                <div>
                  {g.quota_mode === 'unlimited'
                    ? t('dashboard.unlimitedQuotaHint')
                    : t('dashboard.quotaNotAssignedHint')}
                </div>
              )}
              {hasReservedQuota && (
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
              )}
              <div className="space-y-0.5 border-t pt-2">
                <div className="flex items-center justify-between gap-2">
                  <span>{t('groups.resetCycle')}</span>
                  <span className="font-medium text-foreground">
                    {formatResetCycleLabel(t, g.reset_cycle, g.reset_day, g.reset_interval_days)}
                  </span>
                </div>
                {data.period_end && (
                  <div>
                    {t('dashboard.nextReset')}: {formatDateTime(data.period_end)}
                  </div>
                )}
              </div>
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
            <CardHeader className="pb-2">
              <CardDescription>{t('dashboard.topupBalance')}</CardDescription>
              <CardTitle>{formatCost(data.topup_nano_usd, data.display)}</CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground space-y-2">
              {topupTokensTotal > 0 ? (
                <div className="space-y-1">
                  <div className="flex items-center justify-between text-[11px]">
                    <span>{t('dashboard.topupTokensRemaining')}</span>
                    <span>{topupTokensPct}%</span>
                  </div>
                  <div className="h-2 w-full overflow-hidden rounded-full bg-muted" aria-hidden="true">
                    <div
                      className="h-full rounded-full bg-primary transition-all"
                      style={{ width: `${topupTokensPct}%` }}
                    />
                  </div>
                  <div>
                    {t('dashboard.topupTokensRemainingValue', {
                      remaining: formatTokens(topupTokensRemaining),
                      total: formatTokens(topupTokensTotal),
                    })}
                  </div>
                </div>
              ) : (
                <div>
                  + {formatTokens(data.topup_tokens)} {t('common.tokens')}
                </div>
              )}
              <div>{t('dashboard.topupBalanceHint')}</div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader className="pb-2">
              <CardDescription>{t('dashboard.thisMonthRequests')}</CardDescription>
              <CardTitle>{t('dashboard.requestCount', { count: monthRequests })}</CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground space-y-1">
              <div>
                {t('dashboard.successRateLabel')}:{' '}
                <span className="font-medium text-foreground">
                  {monthSuccessRate === null ? '—' : `${monthSuccessRate}%`}
                </span>
              </div>
              {monthStats && (
                <div>
                  {formatTokens(monthStats.totals.total_tokens)} {t('common.tokens')} ·{' '}
                  {formatCost(monthStats.totals.cost_nano_usd, data.display)}
                </div>
              )}
            </CardContent>
          </Card>
        </div>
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
                  {data.allowed_models.map((m) =>
                    hasPermission('self.playground') ? (
                      <Link
                        key={m}
                        to={`/playground?model=${encodeURIComponent(m)}`}
                        title={t('playground.openForModel')}
                        className="inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs font-mono hover:bg-accent transition-colors"
                      >
                        {m}
                        <Play className="h-3 w-3 text-primary" />
                      </Link>
                    ) : (
                      <Badge key={m} variant="outline" className="font-mono">
                        {m}
                      </Badge>
                    ),
                  )}
                </div>
              )}
            </CardContent>
          </Card>
        )}

        <Card className="min-w-0">
          <CardHeader>
            <div className="flex flex-wrap items-start justify-between gap-2">
              <div className="min-w-0">
                <CardTitle className="flex items-center gap-2">
                  <BookOpen className="h-4 w-4 text-primary" />
                  {t('dashboard.clientConfig')}
                </CardTitle>
                <CardDescription>{t('dashboard.clientGuideShortcutDesc')}</CardDescription>
              </div>
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="shrink-0"
                aria-label={t('dashboard.copyBaseUrl')}
                onClick={() => copyText('base', baseUrl)}
              >
                {copiedConfig === 'base' ? (
                  <Check className="h-3.5 w-3.5" />
                ) : (
                  <Copy className="h-3.5 w-3.5" />
                )}
                {copiedConfig === 'base' ? t('common.copied') : t('common.copy')}
              </Button>
            </div>
          </CardHeader>
          <CardContent className="space-y-2 text-xs">
            <div className="rounded bg-muted px-2.5 py-2 font-mono overflow-x-auto">
              <div className="whitespace-pre">{baseUrl}</div>
            </div>
            <Button asChild variant="outline" size="sm">
              <Link to="/connect">
                {t('dashboard.openConnectGuide')}
                <ArrowRight className="h-3.5 w-3.5" />
              </Link>
            </Button>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
