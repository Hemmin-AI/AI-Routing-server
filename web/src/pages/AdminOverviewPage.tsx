import { useCallback, useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Activity, AlertTriangle, Clock, RefreshCw, ScrollText, ShieldCheck } from 'lucide-react';
import {
  api,
  APIError,
  type AdminSummaryResponse,
  type AuditLogEntry,
} from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import {
  formatAuditActionLabel,
  formatAuditTargetTypeLabel,
  formatLogStatusLabel,
} from '@/lib/labels';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { EmptyState } from '@/components/EmptyState';
import { QuickStartChecklist, type ChecklistStep } from '@/components/QuickStartChecklist';

type OverviewPeriod = 'today' | '7d' | '30d' | 'all';

function periodRange(period: OverviewPeriod): { from?: string; to?: string; granularity: 'hour' | 'day' } {
  const now = new Date();
  if (period === 'today') {
    const start = new Date(now.getFullYear(), now.getMonth(), now.getDate(), 0, 0, 0, 0);
    return { from: start.toISOString(), to: now.toISOString(), granularity: 'hour' };
  }
  if (period === '7d') {
    return { from: new Date(now.getTime() - 7 * 24 * 60 * 60 * 1000).toISOString(), to: now.toISOString(), granularity: 'day' };
  }
  if (period === '30d') {
    return { from: new Date(now.getTime() - 30 * 24 * 60 * 60 * 1000).toISOString(), to: now.toISOString(), granularity: 'day' };
  }
  return { granularity: 'day' };
}

function formatTrendLabel(iso: string, granularity: 'hour' | 'day'): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  if (granularity === 'hour') {
    return `${String(d.getHours()).padStart(2, '0')}:00`;
  }
  return `${d.getMonth() + 1}/${d.getDate()}`;
}

export function AdminOverviewPage() {
  const { t } = useTranslation();
  const { hasPermission } = useAuth();
  const [data, setData] = useState<AdminSummaryResponse | null>(null);
  const [auditLogs, setAuditLogs] = useState<AuditLogEntry[]>([]);
  const [error, setError] = useState('');
  const [myKeyCount, setMyKeyCount] = useState(0);
  const [period, setPeriod] = useState<OverviewPeriod>('today');
  const [loading, setLoading] = useState(false);
  const [reloadTick, setReloadTick] = useState(0);

  const canSetupAdmin =
    hasPermission('admin.providers') && hasPermission('admin.models') && hasPermission('admin.groups');
  const canViewLogs = hasPermission('admin.logs.metadata') || hasPermission('admin.logs.scoped.metadata');
  const canAudit = hasPermission('admin.logs.metadata');
  const canViewUsers = hasPermission('admin.users') || hasPermission('admin.billing');
  const canViewProviders = hasPermission('admin.providers') || hasPermission('admin.models');
  const canViewModels = hasPermission('admin.models');

  const periodMeta = useMemo(() => periodRange(period), [period]);

  const loadSummary = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const params = new URLSearchParams();
      if (periodMeta.from) params.set('from', periodMeta.from);
      if (periodMeta.to) params.set('to', periodMeta.to);
      const res = await api.adminSummary(params);
      setData(res);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to load summary');
    } finally {
      setLoading(false);
    }
  }, [periodMeta]);

  useEffect(() => {
    void loadSummary();
  }, [loadSummary, reloadTick]);

  useEffect(() => {
    api
      .myKeys()
      .then((res) => setMyKeyCount(res.keys.filter((k) => k.status === 'active').length))
      .catch(() => {});
    if (canAudit) {
      api
        .adminAuditLogs()
        .then((res) => setAuditLogs((res.audit_logs || []).slice(0, 6)))
        .catch(() => setAuditLogs([]));
    }
  }, [canAudit]);

  if (error && !data) {
    return (
      <div className="space-y-4">
        <h1 className="text-2xl font-bold">{t('nav.adminOverview')}</h1>
        <Alert variant="destructive">{error}</Alert>
        <Button variant="outline" onClick={() => setReloadTick((v) => v + 1)}>
          {t('common.retry')}
        </Button>
      </div>
    );
  }

  if (!data) {
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  const defaultQuotaOpen =
    data.default_user_group_quota_mode === 'unlimited' || data.default_user_group_quota_limit > 0;
  const adminSteps: ChecklistStep[] = [
    {
      id: 'providers',
      title: t('checklist.adminStep1Title'),
      desc: t('checklist.adminStep1Desc', {
        providers: data.provider_count,
        upstreams: data.upstream_model_count,
      }),
      done: data.provider_count > 0 && data.upstream_model_count > 0,
      to: '/admin/providers',
      actionLabel: t('nav.providers'),
    },
    {
      id: 'models',
      title: t('checklist.adminStep2Title'),
      desc: t('checklist.adminStep2Desc', { count: data.virtual_model_count }),
      done: data.virtual_model_count > 0,
      to: '/admin/models',
      actionLabel: t('nav.virtualModels'),
    },
    {
      id: 'groups',
      title: t('checklist.adminStep3Title'),
      desc: defaultQuotaOpen ? t('checklist.adminStep3OpenDesc') : t('checklist.adminStep3ZeroDesc'),
      done: defaultQuotaOpen,
      to: '/admin/groups',
      actionLabel: t('nav.policyGroups'),
    },
    {
      id: 'keys',
      title: t('checklist.adminStep4Title'),
      desc: t('checklist.adminStep4Desc', { count: myKeyCount }),
      done: myKeyCount > 0,
      to: '/keys',
      actionLabel: t('nav.apiKeys'),
    },
  ];
  const adminStepsComplete = adminSteps.every((step) => step.done);

  const overview = data.overview;
  const totals = overview?.totals;
  const totalRequests = totals?.requests ?? data.summary.total_requests;
  const totalTokens = totals?.total_tokens ?? data.summary.total_tokens;
  const totalCost = totals?.cost_nano_usd ?? data.summary.total_nano_usd;
  const successRate =
    totals && totals.requests > 0 ? Math.round((totals.success / totals.requests) * 100) : null;
  const trend = overview?.trend || [];
  const maxTrendRequests = Math.max(1, ...trend.map((p) => p.requests));
  const maxModelRequests = Math.max(1, ...(overview?.by_model || []).map((m) => m.requests));
  const periodLabels: Record<OverviewPeriod, string> = {
    today: t('adminOverview.periodToday'),
    '7d': t('adminOverview.period7d'),
    '30d': t('adminOverview.period30d'),
    all: t('adminOverview.periodAll'),
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-bold">{t('nav.adminOverview')}</h1>
          <p className="text-sm text-muted-foreground mt-1">{t('adminOverview.subtitle')}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <div className="flex flex-wrap gap-1.5" role="group" aria-label={t('adminOverview.periodLabel')}>
            {(
              [
                ['today', periodLabels.today],
                ['7d', periodLabels['7d']],
                ['30d', periodLabels['30d']],
                ['all', periodLabels.all],
              ] as Array<[OverviewPeriod, string]>
            ).map(([value, label]) => (
              <Button
                key={value}
                type="button"
                size="sm"
                variant={period === value ? 'default' : 'outline'}
                aria-pressed={period === value}
                onClick={() => setPeriod(value)}
              >
                {label}
              </Button>
            ))}
          </div>
          <Button variant="outline" size="sm" onClick={() => setReloadTick((v) => v + 1)} disabled={loading}>
            <RefreshCw className="h-3.5 w-3.5" />
            {t('common.refresh')}
          </Button>
        </div>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}

      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
        <span className="inline-flex items-center gap-1 font-medium text-foreground">
          <Activity className="h-3.5 w-3.5 text-primary" />
          {t('adminOverview.periodSummary', {
            period: periodLabels[period],
            tokens: formatTokens(totalTokens),
          })}
        </span>
        {canViewUsers && (
          <Link to="/admin/users" className="hover:text-foreground hover:underline">
            {t('adminOverview.secondaryUsers', { count: data.user_count })}
          </Link>
        )}
        {canViewProviders && (
          <Link to="/admin/providers" className="hover:text-foreground hover:underline">
            {t('adminOverview.secondaryProviders', {
              providers: data.provider_count,
              upstreams: data.upstream_model_count,
            })}
          </Link>
        )}
        {canViewModels && (
          <Link to="/admin/models" className="hover:text-foreground hover:underline">
            {t('adminOverview.secondaryModels', { count: data.virtual_model_count })}
          </Link>
        )}
      </div>

      {canSetupAdmin && !adminStepsComplete && (
        <QuickStartChecklist
          title={t('checklist.adminTitle')}
          description={t('checklist.adminDesc')}
          steps={adminSteps}
          collapsible
          defaultOpen
          hideWhenComplete
        />
      )}

      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>{t('adminOverview.totalRequests')}</CardDescription>
            <CardTitle>{formatTokens(totalRequests)}</CardTitle>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground">
            {t('adminOverview.errorCount', { count: totals?.error ?? 0 })}
          </CardContent>
        </Card>
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>{t('adminOverview.successRate')}</CardDescription>
            <CardTitle>{successRate === null ? '—' : `${successRate}%`}</CardTitle>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground">
            {t('adminOverview.successCount', { count: totals?.success ?? 0 })}
          </CardContent>
        </Card>
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>{t('adminOverview.totalCost')}</CardDescription>
            <CardTitle>{formatCost(totalCost, data.display)}</CardTitle>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground">
            {periodLabels[period]} · {t('adminOverview.sharedLabel')}
          </CardContent>
        </Card>
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>{t('adminOverview.avgLatency')}</CardDescription>
            <CardTitle>
              {totals && totals.requests > 0 ? `${totals.avg_latency_ms.toLocaleString()}ms` : '—'}
            </CardTitle>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground flex items-center gap-1">
            <Clock className="h-3 w-3" />
            {t('adminOverview.avgLatencyHint')}
          </CardContent>
        </Card>
      </div>

      <div className="grid gap-4 lg:grid-cols-2 min-w-0">
        <Card className="min-w-0">
          <CardHeader className="pb-2">
            <CardTitle>{t('adminOverview.trendTitle')}</CardTitle>
            <CardDescription>{t('adminOverview.trendDesc')}</CardDescription>
          </CardHeader>
          <CardContent>
            {trend.length === 0 ? (
              <EmptyState
                icon={<Activity className="h-8 w-8" />}
                title={t('adminOverview.noDataTitle')}
                description={t('adminOverview.noDataDesc')}
              />
            ) : (
              <div className="space-y-2">
                <div className="flex h-36 items-end gap-1.5 overflow-x-auto pb-1" role="img" aria-label={t('adminOverview.trendTitle')}>
                  {trend.map((p) => {
                    const height = Math.max(4, Math.round((p.requests / maxTrendRequests) * 100));
                    const errorPct = p.requests > 0 ? (p.error / p.requests) * 100 : 0;
                    return (
                      <div
                        key={p.bucket}
                        className="flex h-full min-w-[10px] flex-1 flex-col items-center justify-end gap-1"
                        title={`${formatDateTime(p.bucket)} · ${t('adminOverview.trendTooltip', {
                          requests: p.requests,
                          errors: p.error,
                          tokens: formatTokens(p.total_tokens),
                        })}`}
                      >
                        <div className="relative flex w-full max-w-[28px] items-end" style={{ height: `${height}%` }}>
                          <div className="relative h-full w-full rounded-t bg-primary/70">
                            {p.error > 0 && (
                              <div
                                className="absolute bottom-0 left-0 w-full rounded-t bg-destructive"
                                style={{ height: `${Math.max(4, errorPct)}%` }}
                              />
                            )}
                          </div>
                        </div>
                      </div>
                    );
                  })}
                </div>
                <div className="flex justify-between text-[10px] text-muted-foreground">
                  <span>{formatTrendLabel(trend[0].bucket, periodMeta.granularity)}</span>
                  <span>{formatTrendLabel(trend[trend.length - 1].bucket, periodMeta.granularity)}</span>
                </div>
              </div>
            )}
          </CardContent>
        </Card>

        <Card className="min-w-0">
          <CardHeader className="pb-2">
            <CardTitle className="flex items-center gap-2">
              <ShieldCheck className="h-4 w-4 text-primary" />
              {t('adminOverview.providerStatusTitle')}
            </CardTitle>
            <CardDescription>{t('adminOverview.providerStatusDesc')}</CardDescription>
          </CardHeader>
          <CardContent>
            {!overview || overview.providers.length === 0 ? (
              <p className="text-xs text-muted-foreground">{t('adminOverview.noProviders')}</p>
            ) : (
              <div className="space-y-2">
                {overview.providers.map((p) => {
                  const hasErrors = p.errors > 0;
                  const healthy = p.enabled && !hasErrors;
                  return (
                    <div key={p.id} className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs">
                      <div className="flex min-w-0 items-center gap-2">
                        <span
                          className={`h-2.5 w-2.5 shrink-0 rounded-full ${
                            !p.enabled ? 'bg-muted-foreground/40' : hasErrors ? 'bg-destructive' : 'bg-emerald-500'
                          }`}
                          aria-hidden="true"
                        />
                        <div className="min-w-0">
                          <div className="font-medium truncate">{p.name}</div>
                          <div className="text-[11px] text-muted-foreground">
                            {t('adminOverview.providerRequestsErrors', {
                              requests: p.requests,
                              errors: p.errors,
                            })}
                            {p.last_error_at ? ` · ${t('adminOverview.lastErrorAt', { time: formatDateTime(p.last_error_at) })}` : ''}
                          </div>
                        </div>
                      </div>
                      <Badge variant={!p.enabled ? 'secondary' : hasErrors ? 'destructive' : healthy ? 'success' : 'warning'} className="whitespace-nowrap">
                        {!p.enabled
                          ? t('adminOverview.providerDisabled')
                          : hasErrors
                            ? t('adminOverview.providerError')
                            : p.requests > 0
                              ? t('adminOverview.providerHealthy')
                              : t('adminOverview.providerIdle')}
                      </Badge>
                    </div>
                  );
                })}
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      <div className="grid gap-4 lg:grid-cols-2 min-w-0">
        <Card className="min-w-0">
          <CardHeader className="pb-2">
            <CardTitle>{t('adminOverview.modelUsageTitle')}</CardTitle>
            <CardDescription>{t('adminOverview.modelUsageDesc')}</CardDescription>
          </CardHeader>
          <CardContent>
            {!overview || overview.by_model.length === 0 ? (
              <p className="text-xs text-muted-foreground">{t('adminOverview.noModelUsage')}</p>
            ) : (
              <div className="space-y-2.5">
                {overview.by_model.map((m) => (
                  <div key={m.model} className="space-y-1">
                    <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                      <span className="min-w-0 truncate font-mono">{m.model}</span>
                      <span className="text-muted-foreground">
                        {t('logs.modelStatLine', {
                          requests: m.requests,
                          tokens: formatTokens(m.total_tokens),
                          cost: formatCost(m.cost_nano_usd, data.display),
                        })}
                      </span>
                    </div>
                    <div className="h-2 w-full overflow-hidden rounded-full bg-muted" aria-hidden="true">
                      <div
                        className="h-full rounded-full bg-primary"
                        style={{ width: `${Math.max(2, Math.round((m.requests / maxModelRequests) * 100))}%` }}
                      />
                    </div>
                  </div>
                ))}
              </div>
            )}
          </CardContent>
        </Card>

        <Card className="min-w-0">
          <CardHeader className="pb-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <CardTitle className="flex items-center gap-2">
                  <AlertTriangle className="h-4 w-4 text-destructive" />
                  {t('adminOverview.recentErrorsTitle')}
                </CardTitle>
                <CardDescription>{t('adminOverview.recentErrorsDesc')}</CardDescription>
              </div>
              {canViewLogs && (
                <Button asChild variant="outline" size="sm">
                  <Link to="/admin/logs">{t('dashboard.viewAllLogs')}</Link>
                </Button>
              )}
            </div>
          </CardHeader>
          <CardContent>
            {!overview || overview.recent_errors.length === 0 ? (
              <p className="text-xs text-muted-foreground">{t('adminOverview.recentErrorsEmpty')}</p>
            ) : (
              <div className="space-y-1.5">
                {overview.recent_errors.map((e) => {
                  const params = new URLSearchParams();
                  if (e.user_id) params.set('user_id', e.user_id);
                  if (e.requested_model) params.set('model', e.requested_model);
                  if (e.status) params.set('status', e.status);
                  return (
                    <Link
                      key={e.id}
                      to={`/admin/logs?${params.toString()}`}
                      className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs hover:bg-accent transition-colors"
                    >
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Badge variant="destructive" className="whitespace-nowrap">
                            {formatLogStatusLabel(t, e.status)} ({e.http_status})
                          </Badge>
                          <span className="font-mono truncate">{e.requested_model}</span>
                        </div>
                        <div className="mt-0.5 text-[11px] text-muted-foreground truncate">
                          {e.user_email || '-'} · {e.provider_name || '-'} · {formatDateTime(e.created_at)}
                        </div>
                      </div>
                      <span className="shrink-0 text-[11px] text-muted-foreground">{e.latency_ms}ms</span>
                    </Link>
                  );
                })}
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      {canAudit && (
        <Card>
          <CardHeader className="pb-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <CardTitle className="flex items-center gap-2">
                <ScrollText className="h-4 w-4 text-primary" />
                {t('adminOverview.recentAuditTitle')}
              </CardTitle>
              <Button asChild variant="outline" size="sm">
                <Link to="/admin/audit">{t('adminOverview.viewAllAudit')}</Link>
              </Button>
            </div>
          </CardHeader>
          <CardContent>
            {auditLogs.length === 0 ? (
              <EmptyState
                icon={<ScrollText className="h-8 w-8" />}
                title={t('logs.auditEmptyTitle')}
                description={t('logs.auditEmptyDesc')}
              />
            ) : (
              <div className="space-y-1.5">
                {auditLogs.map((a) => (
                  <div
                    key={a.id}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="font-medium truncate">{formatAuditActionLabel(t, a.action)}</div>
                      <div className="text-[11px] text-muted-foreground">
                        {a.actor_email || '-'} · {formatDateTime(a.created_at)}
                      </div>
                    </div>
                    <span className="text-[11px] text-muted-foreground truncate max-w-[220px]">
                      {formatAuditTargetTypeLabel(t, a.target_type)} ({a.target_id.slice(0, 8)})
                    </span>
                  </div>
                ))}
              </div>
            )}
          </CardContent>
        </Card>
      )}
    </div>
  );
}
