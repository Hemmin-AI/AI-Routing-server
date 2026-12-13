import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, type PolicyGroup } from '@/lib/api';
import { formatCost, type DisplaySettings } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';

interface UsagePayload {
  policy_group: PolicyGroup;
  period_start: string;
  period_end?: string;
  period_used_tokens: number;
  period_used_nano_usd: number;
  topup_tokens: number;
  topup_nano_usd: number;
  allowed_models: string[];
  display: DisplaySettings;
}

export function DashboardPage() {
  const { t } = useTranslation();
  const [data, setData] = useState<UsagePayload | null>(null);

  useEffect(() => {
    api.myUsage().then(setData).catch(() => {});
  }, []);

  if (!data) {
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  const g = data.policy_group;
  const isBlockedZero =
    g.quota_mode !== 'unlimited' &&
    g.quota_limit === 0 &&
    data.topup_tokens === 0 &&
    data.topup_nano_usd === 0;

  const baseUrl = window.location.origin;

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-2xl font-bold">{t('dashboard.title')}</h1>
        <Badge variant="secondary">{g.name}</Badge>
      </div>

      {isBlockedZero && <Alert variant="warning">{t('dashboard.quotaZeroWarning')}</Alert>}

      <div className="grid gap-4 md:grid-cols-3">
        <Card>
          <CardHeader>
            <CardDescription>{t('dashboard.policyGroup')}</CardDescription>
            <CardTitle>{g.name}</CardTitle>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground space-y-1">
            <div>
              {t('groups.quotaMode')}: <span className="font-medium text-foreground">{g.quota_mode}</span>
            </div>
            <div>
              {t('groups.resetCycle')}: <span className="font-medium text-foreground">{g.reset_cycle}</span>
            </div>
            {data.period_end && <div>Reset: {formatDateTime(data.period_end)}</div>}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardDescription>{t('dashboard.quotaUsed')}</CardDescription>
            <CardTitle>
              {g.quota_mode === 'unlimited'
                ? t('common.unlimited')
                : g.quota_mode === 'tokens'
                  ? `${formatTokens(data.period_used_tokens)} / ${formatTokens(g.quota_limit)}`
                  : `${formatCost(data.period_used_nano_usd, data.display)} / ${formatCost(g.quota_limit, data.display)}`}
            </CardTitle>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground">
            {formatTokens(data.period_used_tokens)} {t('common.tokens')} · {formatCost(data.period_used_nano_usd, data.display)}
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

      <div className="grid gap-4 md:grid-cols-2">
        <Card>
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

        <Card>
          <CardHeader>
            <CardTitle>{t('dashboard.clientConfig')}</CardTitle>
            <CardDescription>{t('dashboard.clientConfigDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-2 text-xs font-mono">
            <div className="p-2.5 rounded bg-muted overflow-x-auto">
              <div># OpenAI / Codex CLI / OpenWebUI</div>
              <div>OPENAI_BASE_URL={baseUrl}/v1</div>
            </div>
            <div className="p-2.5 rounded bg-muted overflow-x-auto">
              <div># Claude Code (Anthropic Messages)</div>
              <div>ANTHROPIC_BASE_URL={baseUrl}</div>
            </div>
            <div className="p-2.5 rounded bg-muted overflow-x-auto">
              <div># Gemini CLI / GenAI SDK</div>
              <div>GOOGLE_GEMINI_BASE_URL={baseUrl}</div>
            </div>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
