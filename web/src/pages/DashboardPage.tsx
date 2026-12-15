import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ShieldCheck } from 'lucide-react';
import { api, APIError, type AdminSummaryResponse, type PolicyGroup, type UsageTotals } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost, type DisplaySettings } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Switch } from '@/components/ui/switch';
import { Label } from '@/components/ui/label';
import { Button } from '@/components/ui/button';
import { QuickStartChecklist, type ChecklistStep } from '@/components/QuickStartChecklist';
import { TotpModal } from '@/components/TotpModal';

interface UsagePayload {
  policy_group: PolicyGroup;
  period_start: string;
  period_end?: string;
  period_used_tokens: number;
  period_used_nano_usd: number;
  topup_tokens: number;
  topup_nano_usd: number;
  allowed_models: string[];
  shared_usage?: UsageTotals;
  byok_usage?: UsageTotals;
  display: DisplaySettings;
}

export function DashboardPage() {
  const { t } = useTranslation();
  const { user, isAdmin, hasPermission, effectiveLogging, totpStatus, refreshProfile } = useAuth();
  const canSetupAdmin =
    isAdmin &&
    hasPermission('admin.providers') &&
    hasPermission('admin.models') &&
    hasPermission('admin.groups');
  const [data, setData] = useState<UsagePayload | null>(null);
  const [adminSummary, setAdminSummary] = useState<AdminSummaryResponse | null>(null);
  const [activeKeyCount, setActiveKeyCount] = useState(0);
  const [usageBlocked, setUsageBlocked] = useState(false);
  const [savingPref, setSavingPref] = useState(false);
  const [totpOpen, setTotpOpen] = useState(false);

  useEffect(() => {
    api
      .myKeys()
      .then((res) => setActiveKeyCount(res.keys.filter((k) => k.status === 'active').length))
      .catch(() => {});
    if (canSetupAdmin) {
      api.adminSummary().then(setAdminSummary).catch(() => {});
    }
  }, [canSetupAdmin]);

  useEffect(() => {
    if (effectiveLogging && !effectiveLogging.self_usage_allowed) {
      setUsageBlocked(true);
      return;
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
  }, [effectiveLogging]);

  const toggleDataSharing = async (checked: boolean) => {
    setSavingPref(true);
    try {
      await api.updateMyPreferences({ data_sharing_enabled: checked, complete_onboarding: true });
      await refreshProfile();
    } finally {
      setSavingPref(false);
    }
  };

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

  const checklistSteps: ChecklistStep[] =
    canSetupAdmin && adminSummary
      ? [
          {
            id: 'providers',
            title: t('checklist.adminStep1Title'),
            desc: t('checklist.adminStep1Desc', {
              providers: adminSummary.provider_count,
              upstreams: adminSummary.upstream_model_count,
            }),
            done: adminSummary.provider_count > 0 && adminSummary.upstream_model_count > 0,
            to: '/admin/providers',
            actionLabel: t('nav.providers'),
          },
          {
            id: 'models',
            title: t('checklist.adminStep2Title'),
            desc: t('checklist.adminStep2Desc', { count: adminSummary.virtual_model_count }),
            done: adminSummary.virtual_model_count > 0,
            to: '/admin/models',
            actionLabel: t('nav.virtualModels'),
          },
          {
            id: 'groups',
            title: t('checklist.adminStep3Title'),
            desc:
              adminSummary.default_user_group_quota_mode === 'unlimited' ||
              adminSummary.default_user_group_quota_limit > 0
                ? t('checklist.adminStep3OpenDesc')
                : t('checklist.adminStep3ZeroDesc'),
            done:
              adminSummary.default_user_group_quota_mode === 'unlimited' ||
              adminSummary.default_user_group_quota_limit > 0,
            to: '/admin/groups',
            actionLabel: t('nav.policyGroups'),
          },
          {
            id: 'keys',
            title: t('checklist.adminStep4Title'),
            desc: t('checklist.adminStep4Desc', { count: activeKeyCount }),
            done: activeKeyCount > 0,
            to: '/keys',
            actionLabel: t('nav.apiKeys'),
          },
        ]
      : [
          {
            id: 'quota',
            title: t('checklist.userStep1Title'),
            desc: isBlockedZero ? t('dashboard.quotaZeroWarning') : t('checklist.userStep1ReadyDesc'),
            done: !isBlockedZero,
          },
          {
            id: 'keys',
            title: t('checklist.userStep2Title'),
            desc: t('checklist.adminStep4Desc', { count: activeKeyCount }),
            done: activeKeyCount > 0,
            to: '/keys',
            actionLabel: t('nav.apiKeys'),
          },
          {
            id: 'connect',
            title: t('checklist.userStep3Title'),
            desc: t('checklist.userStep3Desc'),
            done: activeKeyCount > 0 && (data?.allowed_models?.length ?? 0) > 0,
          },
        ];

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-2xl font-bold">{t('dashboard.title')}</h1>
        {g && <Badge variant="secondary">{g.name}</Badge>}
      </div>

      {isBlockedZero && <Alert variant="warning">{t('dashboard.quotaZeroWarning')}</Alert>}
      {usageBlocked && <Alert variant="warning">{t('dashboard.usageViewDisabled')}</Alert>}

      {(adminSetupNeeded || (!isAdmin && activeKeyCount === 0)) && (
        <QuickStartChecklist
          title={isAdmin ? t('checklist.adminTitle') : t('checklist.userTitle')}
          description={isAdmin ? t('checklist.adminDesc') : t('checklist.userDesc')}
          steps={checklistSteps}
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
            <CardContent className="text-xs text-muted-foreground space-y-0.5">
              <div>
                {formatTokens(data.period_used_tokens)} {t('common.tokens')} ·{' '}
                {formatCost(data.period_used_nano_usd, data.display)}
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

      {totpStatus?.system_enabled && (
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <CardTitle className="flex items-center gap-2">
                  <ShieldCheck className="h-4 w-4 text-primary" />
                  {t('totp.title')}
                </CardTitle>
                <CardDescription>{t('totp.desc')}</CardDescription>
              </div>
              <div className="flex items-center gap-2">
                <Badge variant={totpStatus.user_enabled ? 'success' : 'secondary'}>
                  {totpStatus.user_enabled ? t('common.enabled') : t('common.disabled')}
                </Badge>
                <Button variant="outline" size="sm" onClick={() => setTotpOpen(true)}>
                  {totpStatus.user_enabled ? t('totp.manage') : t('totp.setupButton')}
                </Button>
              </div>
            </div>
          </CardHeader>
        </Card>
      )}

      {effectiveLogging && (
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <CardTitle>{t('dashboard.loggingStatusTitle')}</CardTitle>
                <CardDescription>{t('dashboard.loggingStatusDesc')}</CardDescription>
              </div>
              <Badge variant={effectiveLogging.should_log ? 'warning' : 'secondary'}>
                {effectiveLogging.should_log
                  ? effectiveLogging.reason === 'forced'
                    ? t('dashboard.loggingActiveForced')
                    : t('dashboard.loggingActiveOptIn')
                  : t('dashboard.loggingInactive')}
              </Badge>
            </div>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="flex flex-wrap gap-2 text-xs text-muted-foreground">
              <span>
                {t('legal.summaryRetention')}:{' '}
                <strong className="text-foreground">
                  {effectiveLogging.retention_days > 0
                    ? t('logging.daysCount', { days: effectiveLogging.retention_days })
                    : t('common.unlimited')}
                </strong>
              </span>
              <span>·</span>
              <span>
                {t('legal.summaryMasking')}:{' '}
                <strong className="text-foreground">
                  {effectiveLogging.masking_enabled ? t('common.enabled') : t('common.disabled')}
                </strong>
              </span>
            </div>

            {!effectiveLogging.force_logging && effectiveLogging.user_choice_allowed ? (
              <div className="flex items-center justify-between gap-4 rounded-md border p-3 bg-muted/30">
                <div>
                  <Label className="text-sm font-medium">{t('onboarding.toggleLabel')}</Label>
                  <div className="text-xs text-muted-foreground">{t('onboarding.toggleDesc')}</div>
                </div>
                <Switch
                  checked={effectiveLogging.data_sharing_enabled}
                  disabled={savingPref}
                  onCheckedChange={toggleDataSharing}
                />
              </div>
            ) : (
              <p className="text-xs text-muted-foreground">
                {effectiveLogging.force_logging
                  ? t('dashboard.loggingControlledForced')
                  : t('dashboard.loggingControlledDisabled')}
              </p>
            )}
          </CardContent>
        </Card>
      )}

      <div className="grid gap-4 md:grid-cols-2">
        {data && (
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
        )}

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

      <TotpModal open={totpOpen} onOpenChange={setTotpOpen} />
    </div>
  );
}
