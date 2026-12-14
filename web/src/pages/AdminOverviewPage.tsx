import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { api, type AdminSummaryResponse } from '@/lib/api';
import { formatCost } from '@/lib/currency';
import { formatTokens } from '@/lib/utils';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { QuickStartChecklist, type ChecklistStep } from '@/components/QuickStartChecklist';

export function AdminOverviewPage() {
  const { t } = useTranslation();
  const [data, setData] = useState<AdminSummaryResponse | null>(null);
  const [myKeyCount, setMyKeyCount] = useState(0);

  useEffect(() => {
    api.adminSummary().then(setData).catch(() => {});
    api
      .myKeys()
      .then((res) => setMyKeyCount(res.keys.filter((k) => k.status === 'active').length))
      .catch(() => {});
  }, []);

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

  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-bold">{t('nav.adminOverview')}</h1>

      <QuickStartChecklist
        title={t('checklist.adminTitle')}
        description={t('checklist.adminDesc')}
        steps={adminSteps}
      />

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
            {data.upstream_model_count} upstream models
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
              {data.summary.total_requests} req · {formatTokens(data.summary.total_tokens)} tok
            </div>
            {(data.shared_usage || data.byok_usage) && (
              <div className="text-[11px] flex flex-wrap gap-x-2 gap-y-0.5 pt-1 border-t">
                <span>
                  {t('byok.sharedLabel')}: {data.shared_usage?.total_requests ?? 0} req (
                  {formatTokens(data.shared_usage?.total_tokens ?? 0)})
                </span>
                <span>
                  BYOK: {data.byok_usage?.total_requests ?? 0} req (
                  {formatTokens(data.byok_usage?.total_tokens ?? 0)})
                </span>
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>{t('checklist.quickLinksTitle')}</CardTitle>
          <CardDescription>{t('settings.subtitle')}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          <Button asChild variant="outline">
            <Link to="/admin/providers">{t('nav.providers')}</Link>
          </Button>
          <Button asChild variant="outline">
            <Link to="/admin/models">{t('nav.virtualModels')}</Link>
          </Button>
          <Button asChild variant="outline">
            <Link to="/admin/groups">{t('nav.policyGroups')}</Link>
          </Button>
          <Button asChild variant="outline">
            <Link to="/admin/auth">{t('nav.authSecurity')}</Link>
          </Button>
          <Button asChild variant="outline">
            <Link to="/admin/logging">{t('nav.loggingPolicy')}</Link>
          </Button>
          <Button asChild variant="outline">
            <Link to="/admin/legal">{t('nav.legalDocs')}</Link>
          </Button>
          <Button asChild variant="outline">
            <Link to="/admin/settings">{t('nav.settings')}</Link>
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
