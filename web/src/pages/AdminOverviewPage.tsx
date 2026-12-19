import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Activity, Bot, Cpu, ScrollText, Users } from 'lucide-react';
import { api, APIError, type AdminSummaryResponse, type AuditLogEntry } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Alert } from '@/components/ui/alert';
import { EmptyState } from '@/components/EmptyState';
import { QuickStartChecklist, type ChecklistStep } from '@/components/QuickStartChecklist';

export function AdminOverviewPage() {
  const { t } = useTranslation();
  const { hasPermission } = useAuth();
  const [data, setData] = useState<AdminSummaryResponse | null>(null);
  const [auditLogs, setAuditLogs] = useState<AuditLogEntry[]>([]);
  const [error, setError] = useState('');
  const [myKeyCount, setMyKeyCount] = useState(0);

  const canSetupAdmin =
    hasPermission('admin.providers') && hasPermission('admin.models') && hasPermission('admin.groups');
  const canViewLogs = hasPermission('admin.logs.metadata') || hasPermission('admin.logs.scoped.metadata');
  const canAudit = hasPermission('admin.logs.metadata');
  const canViewUsers = hasPermission('admin.users') || hasPermission('admin.billing');
  const canViewProviders = hasPermission('admin.providers') || hasPermission('admin.models');
  const canViewModels = hasPermission('admin.models');

  useEffect(() => {
    api
      .adminSummary()
      .then(setData)
      .catch((err) => setError(err instanceof APIError ? err.message : 'Failed to load summary'));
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

  if (error) {
    return (
      <div className="space-y-4">
        <h1 className="text-2xl font-bold">{t('nav.adminOverview')}</h1>
        <Alert variant="destructive">{error}</Alert>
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

  const quickLinks = [
    { to: '/admin/providers', label: t('nav.providers'), show: hasPermission('admin.providers') || hasPermission('admin.models') },
    { to: '/admin/models', label: t('nav.virtualModels'), show: hasPermission('admin.models') },
    { to: '/admin/routing', label: t('nav.routingPolicy'), show: hasPermission('admin.settings') },
    { to: '/admin/groups', label: t('nav.policyGroups'), show: hasPermission('admin.groups') },
    { to: '/admin/users', label: t('nav.users'), show: hasPermission('admin.users') || hasPermission('admin.billing') },
    { to: '/admin/logs', label: t('nav.adminLogs'), show: canViewLogs },
    { to: '/admin/audit', label: t('nav.auditLogs'), show: canAudit },
    { to: '/admin/auth', label: t('nav.authSecurity'), show: hasPermission('admin.settings') },
    { to: '/admin/logging', label: t('nav.loggingPolicy'), show: hasPermission('admin.settings') },
    { to: '/admin/legal', label: t('nav.legalDocs'), show: hasPermission('admin.settings') },
  ].filter((x) => x.show);

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold">{t('nav.adminOverview')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('adminOverview.subtitle')}</p>
      </div>

      {canSetupAdmin && (
        <QuickStartChecklist
          title={t('checklist.adminTitle')}
          description={t('checklist.adminDesc')}
          steps={adminSteps}
          collapsible
          defaultOpen={false}
          hideWhenComplete
        />
      )}

      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        {canViewUsers ? (
          <Link to="/admin/users" className="block group">
            <Card className="h-full transition-colors group-hover:border-primary/50">
              <CardHeader>
                <CardDescription className="flex items-center gap-1.5">
                  <Users className="h-3.5 w-3.5" />
                  {t('nav.users')}
                </CardDescription>
                <CardTitle>{data.user_count}</CardTitle>
              </CardHeader>
            </Card>
          </Link>
        ) : (
          <Card className="h-full">
            <CardHeader>
              <CardDescription className="flex items-center gap-1.5">
                <Users className="h-3.5 w-3.5" />
                {t('nav.users')}
              </CardDescription>
              <CardTitle>{data.user_count}</CardTitle>
            </CardHeader>
          </Card>
        )}
        {canViewProviders ? (
          <Link to="/admin/providers" className="block group">
            <Card className="h-full transition-colors group-hover:border-primary/50">
              <CardHeader>
                <CardDescription className="flex items-center gap-1.5">
                  <Cpu className="h-3.5 w-3.5" />
                  {t('nav.providers')}
                </CardDescription>
                <CardTitle>{data.provider_count}</CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                {t('providers.upstreamCount', { count: data.upstream_model_count })}
              </CardContent>
            </Card>
          </Link>
        ) : (
          <Card className="h-full">
            <CardHeader>
              <CardDescription className="flex items-center gap-1.5">
                <Cpu className="h-3.5 w-3.5" />
                {t('nav.providers')}
              </CardDescription>
              <CardTitle>{data.provider_count}</CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground">
              {t('providers.upstreamCount', { count: data.upstream_model_count })}
            </CardContent>
          </Card>
        )}
        {canViewModels ? (
          <Link to="/admin/models" className="block group">
            <Card className="h-full transition-colors group-hover:border-primary/50">
              <CardHeader>
                <CardDescription className="flex items-center gap-1.5">
                  <Bot className="h-3.5 w-3.5" />
                  {t('nav.virtualModels')}
                </CardDescription>
                <CardTitle>{data.virtual_model_count}</CardTitle>
              </CardHeader>
            </Card>
          </Link>
        ) : (
          <Card className="h-full">
            <CardHeader>
              <CardDescription className="flex items-center gap-1.5">
                <Bot className="h-3.5 w-3.5" />
                {t('nav.virtualModels')}
              </CardDescription>
              <CardTitle>{data.virtual_model_count}</CardTitle>
            </CardHeader>
          </Card>
        )}
        {canViewLogs ? (
          <Link to="/admin/logs" className="block group">
          <Card className="h-full transition-colors group-hover:border-primary/50">
            <CardHeader>
              <CardDescription className="flex items-center gap-1.5">
                <Activity className="h-3.5 w-3.5" />
                {t('common.cost')} / {t('common.tokens')}
              </CardDescription>
              <CardTitle>{formatCost(data.summary.total_nano_usd, data.display)}</CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground space-y-1">
              <div>
                {t('dashboard.usageCountSummary', {
                  reqs: data.summary.total_requests,
                  tokens: formatTokens(data.summary.total_tokens),
                })}
              </div>
              {(data.shared_usage || data.byok_usage) && (
                <div className="text-[11px] flex flex-wrap gap-x-2 gap-y-0.5 pt-1 border-t">
                  <span>
                    {t('byok.sharedLabel')}:{' '}
                    {t('dashboard.usageCountSummary', {
                      reqs: data.shared_usage?.total_requests ?? 0,
                      tokens: formatTokens(data.shared_usage?.total_tokens ?? 0),
                    })}
                  </span>
                  <span>
                    BYOK:{' '}
                    {t('dashboard.usageCountSummary', {
                      reqs: data.byok_usage?.total_requests ?? 0,
                      tokens: formatTokens(data.byok_usage?.total_tokens ?? 0),
                    })}
                  </span>
                </div>
              )}
            </CardContent>
          </Card>
          </Link>
        ) : (
          <Card className="h-full">
            <CardHeader>
              <CardDescription className="flex items-center gap-1.5">
                <Activity className="h-3.5 w-3.5" />
                {t('common.cost')} / {t('common.tokens')}
              </CardDescription>
              <CardTitle>{formatCost(data.summary.total_nano_usd, data.display)}</CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground space-y-1">
              <div>
                {t('dashboard.usageCountSummary', {
                  reqs: data.summary.total_requests,
                  tokens: formatTokens(data.summary.total_tokens),
                })}
              </div>
              {(data.shared_usage || data.byok_usage) && (
                <div className="text-[11px] flex flex-wrap gap-x-2 gap-y-0.5 pt-1 border-t">
                  <span>
                    {t('byok.sharedLabel')}:{' '}
                    {t('dashboard.usageCountSummary', {
                      reqs: data.shared_usage?.total_requests ?? 0,
                      tokens: formatTokens(data.shared_usage?.total_tokens ?? 0),
                    })}
                  </span>
                  <span>
                    BYOK:{' '}
                    {t('dashboard.usageCountSummary', {
                      reqs: data.byok_usage?.total_requests ?? 0,
                      tokens: formatTokens(data.byok_usage?.total_tokens ?? 0),
                    })}
                  </span>
                </div>
              )}
            </CardContent>
          </Card>
        )}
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
                      <div className="font-mono font-medium truncate">{a.action}</div>
                      <div className="text-[11px] text-muted-foreground">
                        {a.actor_email || '-'} · {formatDateTime(a.created_at)}
                      </div>
                    </div>
                    <span className="text-[11px] text-muted-foreground font-mono truncate max-w-[220px]">
                      {a.target_type} ({a.target_id.slice(0, 8)})
                    </span>
                  </div>
                ))}
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {quickLinks.length > 0 && (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="text-base">{t('checklist.quickLinksTitle')}</CardTitle>
            <CardDescription className="text-xs">{t('checklist.quickLinksDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap gap-1.5">
            {quickLinks.map((ql) => (
              <Button key={ql.to} asChild variant="outline" size="sm" className="h-7 text-xs">
                <Link to={ql.to}>{ql.label}</Link>
              </Button>
            ))}
          </CardContent>
        </Card>
      )}
    </div>
  );
}
