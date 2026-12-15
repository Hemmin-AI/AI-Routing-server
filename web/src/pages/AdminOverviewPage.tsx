import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { api, APIError, type AdminSummaryResponse } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost } from '@/lib/currency';
import { formatTokens } from '@/lib/utils';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Alert } from '@/components/ui/alert';
import { QuickStartChecklist, type ChecklistStep } from '@/components/QuickStartChecklist';

export function AdminOverviewPage() {
  const { t } = useTranslation();
  const { hasPermission } = useAuth();
  const [data, setData] = useState<AdminSummaryResponse | null>(null);
  const [error, setError] = useState('');
  const [myKeyCount, setMyKeyCount] = useState(0);

  const canSetupAdmin =
    hasPermission('admin.providers') && hasPermission('admin.models') && hasPermission('admin.groups');
  const canViewLogs = hasPermission('admin.logs.metadata') || hasPermission('admin.logs.scoped.metadata');

  useEffect(() => {
    api
      .adminSummary()
      .then(setData)
      .catch((err) => setError(err instanceof APIError ? err.message : 'Failed to load summary'));
    api
      .myKeys()
      .then((res) => setMyKeyCount(res.keys.filter((k) => k.status === 'active').length))
      .catch(() => {});
  }, []);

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
    { to: '/admin/groups', label: t('nav.policyGroups'), show: hasPermission('admin.groups') },
    { to: '/admin/users', label: t('nav.users'), show: hasPermission('admin.users') || hasPermission('admin.billing') },
    { to: '/admin/logs', label: t('nav.adminLogs'), show: canViewLogs },
    { to: '/admin/auth', label: t('nav.authSecurity'), show: hasPermission('admin.settings') },
    { to: '/admin/logging', label: t('nav.loggingPolicy'), show: hasPermission('admin.settings') },
    { to: '/admin/legal', label: t('nav.legalDocs'), show: hasPermission('admin.settings') },
    { to: '/admin/settings', label: t('nav.settings'), show: hasPermission('admin.settings') },
  ].filter((x) => x.show);

  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-bold">{t('nav.adminOverview')}</h1>

      {canSetupAdmin && (
        <QuickStartChecklist
          title={t('checklist.adminTitle')}
          description={t('checklist.adminDesc')}
          steps={adminSteps}
        />
      )}

      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Card>
          <CardHeader>
            <CardDescription>{t('nav.users')}</CardDescription>
            <CardTitle>{data.user_count}</CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader>
            <CardDescription>{t('nav.providers')}</CardDescription>
            <CardTitle>{data.provider_count}</CardTitle>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground">
            {t('providers.upstreamCount', { count: data.upstream_model_count })}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardDescription>{t('nav.virtualModels')}</CardDescription>
            <CardTitle>{data.virtual_model_count}</CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader>
            <CardDescription>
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
      </div>

      {quickLinks.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle>{t('checklist.quickLinksTitle')}</CardTitle>
            <CardDescription>{t('settings.subtitle')}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap gap-2">
            {quickLinks.map((ql) => (
              <Button key={ql.to} asChild variant="outline">
                <Link to={ql.to}>{ql.label}</Link>
              </Button>
            ))}
          </CardContent>
        </Card>
      )}
    </div>
  );
}
