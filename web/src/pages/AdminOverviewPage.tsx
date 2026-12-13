import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { api } from '@/lib/api';
import { formatCost, type DisplaySettings } from '@/lib/currency';
import { formatTokens } from '@/lib/utils';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';

export function AdminOverviewPage() {
  const { t } = useTranslation();
  const [data, setData] = useState<{
    summary: { total_requests: number; total_tokens: number; total_nano_usd: number };
    user_count: number;
    provider_count: number;
    virtual_model_count: number;
    display: DisplaySettings;
  } | null>(null);

  useEffect(() => {
    api.adminSummary().then(setData).catch(() => {});
  }, []);

  if (!data) {
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-bold">{t('nav.adminOverview')}</h1>

      <div className="grid gap-4 md:grid-cols-4">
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
        </Card>
        <Card>
          <CardHeader>
            <CardDescription>{t('nav.virtualModels')}</CardDescription>
            <CardTitle>{data.virtual_model_count}</CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader>
            <CardDescription>{t('common.cost')} / {t('common.tokens')}</CardDescription>
            <CardTitle>{formatCost(data.summary.total_nano_usd, data.display)}</CardTitle>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground">
            {data.summary.total_requests} req · {formatTokens(data.summary.total_tokens)} tok
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>{t('settings.title')}</CardTitle>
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
            <Link to="/admin/users">{t('nav.users')}</Link>
          </Button>
          <Button asChild variant="outline">
            <Link to="/admin/settings">{t('nav.settings')}</Link>
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
