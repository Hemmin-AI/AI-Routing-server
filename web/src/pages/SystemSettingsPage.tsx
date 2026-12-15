import React, { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Mail, RefreshCw } from 'lucide-react';
import { api, APIError, type SystemSettings } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';

const TIMEZONE_PRESETS = ['system', 'UTC', 'Asia/Seoul', 'Asia/Tokyo', 'America/New_York', 'Europe/London'];

const CURRENCY_LABELS: Record<string, string> = {
  USD: 'USD ($)',
  KRW: 'KRW (₩)',
  JPY: 'JPY (¥)',
  EUR: 'EUR (€)',
};

export function SystemSettingsPage() {
  const { t } = useTranslation();
  const { refreshProfile } = useAuth();
  const [savedSettings, setSavedSettings] = useState<SystemSettings | null>(null);
  const [draft, setDraft] = useState<SystemSettings | null>(null);
  const [smtpPassword, setSmtpPassword] = useState('');

  const [savingGeneral, setSavingGeneral] = useState(false);
  const [savingSMTP, setSavingSMTP] = useState(false);
  const [error, setError] = useState('');
  const [savedNotice, setSavedNotice] = useState('');

  const [testEmail, setTestEmail] = useState('');
  const [smtpTestResult, setSmtpTestResult] = useState<{ ok: boolean; msg: string } | null>(null);
  const [smtpTesting, setSmtpTesting] = useState(false);

  useEffect(() => {
    api
      .adminSettings()
      .then((cfg) => {
        setSavedSettings(cfg);
        setDraft(cfg);
      })
      .catch((err) => setError(err instanceof APIError ? err.message : 'Failed to load settings'));
  }, []);

  const generalDirty = useMemo(() => {
    if (!savedSettings || !draft) return false;
    return (
      draft.timezone !== savedSettings.timezone ||
      draft.display_currency !== savedSettings.display_currency ||
      draft.exchange_rate_mode !== savedSettings.exchange_rate_mode ||
      draft.fixed_exchange_rate !== savedSettings.fixed_exchange_rate ||
      draft.byok_enabled !== savedSettings.byok_enabled
    );
  }, [savedSettings, draft]);

  const smtpDirty = useMemo(() => {
    if (!savedSettings || !draft) return false;
    return (
      draft.smtp_enabled !== savedSettings.smtp_enabled ||
      smtpPassword.trim() !== '' ||
      JSON.stringify(draft.smtp_config) !== JSON.stringify(savedSettings.smtp_config)
    );
  }, [savedSettings, draft, smtpPassword]);

  if (!draft || !savedSettings) {
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  const handleSaveGeneral = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!generalDirty) return;
    setSavingGeneral(true);
    setError('');
    setSavedNotice('');
    try {
      const updated = await api.updateAdminSettings({
        display_currency: draft.display_currency,
        exchange_rate_mode: draft.exchange_rate_mode,
        fixed_exchange_rate: draft.fixed_exchange_rate,
        timezone: draft.timezone,
        byok_enabled: draft.byok_enabled,
      });
      setSavedSettings(updated);
      setDraft((prev) =>
        prev
          ? {
              ...prev,
              display_currency: updated.display_currency,
              exchange_rate_mode: updated.exchange_rate_mode,
              fixed_exchange_rate: updated.fixed_exchange_rate,
              auto_exchange_rate: updated.auto_exchange_rate,
              auto_exchange_rate_updated_at: updated.auto_exchange_rate_updated_at,
              auto_exchange_rate_error: updated.auto_exchange_rate_error,
              timezone: updated.timezone,
              byok_enabled: updated.byok_enabled,
            }
          : updated,
      );
      setSavedNotice(t('settings.savedNotice'));
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Save failed');
    } finally {
      setSavingGeneral(false);
    }
  };

  const handleSaveSMTP = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!smtpDirty) return;
    setSavingSMTP(true);
    setError('');
    setSavedNotice('');
    try {
      const payload: Record<string, unknown> = {
        smtp_enabled: draft.smtp_enabled,
        smtp_config: draft.smtp_config,
      };
      if (smtpPassword.trim() !== '') {
        payload.smtp_password = smtpPassword;
      }
      if (!draft.smtp_enabled && savedSettings.email_verification_required) {
        payload.email_verification_required = false;
      }
      const updated = await api.updateAuthConfig(payload);
      setSavedSettings(updated);
      setDraft((prev) =>
        prev
          ? {
              ...prev,
              smtp_enabled: updated.smtp_enabled,
              smtp_config: updated.smtp_config,
              smtp_has_password: updated.smtp_has_password,
              email_verification_required: updated.email_verification_required,
            }
          : updated,
      );
      setSmtpPassword('');
      setSavedNotice(t('settings.smtpSavedNotice'));
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Save SMTP failed');
    } finally {
      setSavingSMTP(false);
    }
  };

  const refreshRate = async () => {
    setError('');
    try {
      const res = await api.refreshExchangeRate();
      setSavedSettings(res.settings);
      setDraft((prev) =>
        prev
          ? {
              ...prev,
              auto_exchange_rate: res.settings.auto_exchange_rate,
              auto_exchange_rate_updated_at: res.settings.auto_exchange_rate_updated_at,
              auto_exchange_rate_error: res.settings.auto_exchange_rate_error,
            }
          : res.settings,
      );
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Refresh failed');
      const latest = await api.adminSettings();
      setSavedSettings(latest);
    }
  };

  const runSMTPTest = async () => {
    if (!testEmail.trim()) return;
    setSmtpTesting(true);
    setSmtpTestResult(null);
    try {
      const res = await api.testSMTP({
        to_email: testEmail.trim(),
        smtp_config: draft.smtp_config,
        smtp_password: smtpPassword.trim() || undefined,
      });
      setSmtpTestResult({
        ok: true,
        msg: t('authSecurity.smtpTestSuccess', { email: res.to_email || testEmail.trim() }),
      });
    } catch (err) {
      setSmtpTestResult({
        ok: false,
        msg: err instanceof APIError ? err.message : 'SMTP test failed',
      });
    } finally {
      setSmtpTesting(false);
    }
  };

  const currencyLabel = CURRENCY_LABELS[draft.display_currency] || draft.display_currency;

  return (
    <div className="space-y-6 max-w-3xl">
      <div>
        <h1 className="text-2xl font-bold">{t('settings.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('settings.subtitle')}</p>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}
      {savedNotice && <Alert variant="success">{savedNotice}</Alert>}
      {draft.exchange_rate_mode === 'auto' && draft.auto_exchange_rate_error && (
        <Alert variant="warning">
          {t('settings.rateWarning')} {draft.auto_exchange_rate_error}
        </Alert>
      )}

      {/* Independent Form 1: Timezone, Billing/Currency & Key/Routing Policy (BYOK) */}
      <form onSubmit={handleSaveGeneral} className="space-y-5">
        <Card>
          <CardHeader>
            <CardTitle>{t('settings.sectionTimezoneTitle')}</CardTitle>
            <CardDescription>{t('settings.sectionTimezoneDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-2">
            <Label>{t('settings.timezone')}</Label>
            <Input
              value={draft.timezone}
              onChange={(e) => setDraft({ ...draft, timezone: e.target.value })}
              placeholder="system, UTC, Asia/Seoul"
            />
            <p className="text-xs text-muted-foreground">{t('settings.timezoneHelp')}</p>
            <div className="flex flex-wrap gap-1.5">
              {TIMEZONE_PRESETS.map((tz) => (
                <Button
                  key={tz}
                  type="button"
                  size="sm"
                  variant={draft.timezone === tz ? 'default' : 'outline'}
                  className="h-7 px-2 text-xs font-mono"
                  onClick={() => setDraft({ ...draft, timezone: tz })}
                >
                  {tz}
                </Button>
              ))}
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>{t('settings.sectionBillingTitle')}</CardTitle>
            <CardDescription>{t('settings.sectionBillingDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div className="space-y-1.5">
                <Label>{t('settings.displayCurrency')}</Label>
                <Select
                  value={draft.display_currency}
                  onChange={(e) => setDraft({ ...draft, display_currency: e.target.value })}
                >
                  <option value="USD">USD ($)</option>
                  <option value="KRW">KRW (₩)</option>
                  <option value="JPY">JPY (¥)</option>
                  <option value="EUR">EUR (€)</option>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label>{t('settings.exchangeMode')}</Label>
                <Select
                  value={draft.exchange_rate_mode}
                  onChange={(e) =>
                    setDraft({ ...draft, exchange_rate_mode: e.target.value as 'fixed' | 'auto' })
                  }
                >
                  <option value="fixed">{t('settings.exchangeModeFixed')}</option>
                  <option value="auto">{t('settings.exchangeModeAuto')}</option>
                </Select>
              </div>
            </div>

            {draft.exchange_rate_mode === 'fixed' ? (
              <div className="space-y-1.5">
                <Label>{t('settings.fixedRateWithCurrency', { currency: currencyLabel })}</Label>
                <Input
                  value={draft.fixed_exchange_rate}
                  onChange={(e) => setDraft({ ...draft, fixed_exchange_rate: e.target.value })}
                  placeholder="1400"
                />
                <p className="text-xs text-muted-foreground">
                  {t('settings.fixedRateHelp', {
                    currency: currencyLabel,
                    rate: draft.fixed_exchange_rate || '1.0',
                  })}
                </p>
              </div>
            ) : (
              <div className="space-y-2">
                <div className="flex flex-wrap items-end gap-2">
                  <div className="flex-1 min-w-[180px] space-y-1.5">
                    <Label>{t('settings.autoRateWithCurrency', { currency: currencyLabel })}</Label>
                    <Input readOnly value={draft.auto_exchange_rate} />
                  </div>
                  <Button type="button" variant="outline" onClick={refreshRate}>
                    <RefreshCw className="h-4 w-4" />
                    {t('settings.refreshNow')}
                  </Button>
                </div>
                <p className="text-xs text-muted-foreground">
                  {t('settings.autoRateHelp')}
                  {draft.auto_exchange_rate_updated_at ? ` (${draft.auto_exchange_rate_updated_at})` : ''}
                </p>
              </div>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>{t('settings.sectionRoutingPolicyTitle')}</CardTitle>
            <CardDescription>{t('settings.sectionRoutingPolicyDesc')}</CardDescription>
          </CardHeader>
          <CardContent>
            <div className="flex items-center justify-between gap-4 border rounded-md p-3">
              <div>
                <Label>{t('authSecurity.byokEnabled')}</Label>
                <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.byokEnabledDesc')}</div>
              </div>
              <Switch
                checked={draft.byok_enabled}
                onCheckedChange={(v) => setDraft({ ...draft, byok_enabled: v })}
              />
            </div>
          </CardContent>
        </Card>

        <div className="flex justify-end">
          <Button type="submit" disabled={!generalDirty || savingGeneral}>
            {savingGeneral ? t('common.loading') : t('settings.saveGeneral')}
          </Button>
        </div>
      </form>

      {/* Independent Form 2: Mail Server (SMTP) */}
      <form onSubmit={handleSaveSMTP} className="space-y-4">
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <CardTitle className="flex items-center gap-2">
                  <Mail className="h-4 w-4 text-primary" />
                  {t('authSecurity.smtpTitle')}
                </CardTitle>
                <CardDescription className="mt-1">{t('authSecurity.smtpDesc')}</CardDescription>
              </div>
              <Badge variant={savedSettings.smtp_enabled ? 'success' : 'secondary'}>
                {savedSettings.smtp_enabled ? t('common.enabled') : t('common.disabled')}
              </Badge>
            </div>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex items-center justify-between gap-4 border rounded-md p-3">
              <div>
                <Label>{t('authSecurity.smtpEnabled')}</Label>
                <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.smtpEnabledDesc')}</div>
              </div>
              <Switch
                checked={draft.smtp_enabled}
                onCheckedChange={(v) => setDraft({ ...draft, smtp_enabled: v })}
              />
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <div className="sm:col-span-2 space-y-1.5">
                <Label>SMTP Host</Label>
                <Input
                  value={draft.smtp_config.host}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      smtp_config: { ...draft.smtp_config, host: e.target.value },
                    })
                  }
                  placeholder="smtp.gmail.com"
                />
              </div>
              <div className="space-y-1.5">
                <Label>Port</Label>
                <Input
                  type="number"
                  value={draft.smtp_config.port}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      smtp_config: { ...draft.smtp_config, port: Number(e.target.value) || 587 },
                    })
                  }
                />
              </div>
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <div className="space-y-1.5">
                <Label>TLS Mode</Label>
                <Select
                  value={draft.smtp_config.tls_mode}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      smtp_config: {
                        ...draft.smtp_config,
                        tls_mode: e.target.value as 'starttls' | 'implicit_tls' | 'none',
                      },
                    })
                  }
                >
                  <option value="starttls">STARTTLS (587)</option>
                  <option value="implicit_tls">Implicit TLS (465)</option>
                  <option value="none">None (Plain)</option>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label>Username</Label>
                <Input
                  value={draft.smtp_config.username}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      smtp_config: { ...draft.smtp_config, username: e.target.value },
                    })
                  }
                />
              </div>
              <div className="space-y-1.5">
                <Label>
                  {t('common.password')}{' '}
                  {savedSettings.smtp_has_password && (
                    <Badge variant="outline" className="ml-1 text-[10px]">
                      {t('authSecurity.secretStored')}
                    </Badge>
                  )}
                </Label>
                <Input
                  type="password"
                  value={smtpPassword}
                  onChange={(e) => setSmtpPassword(e.target.value)}
                  placeholder={savedSettings.smtp_has_password ? '••••••••' : ''}
                />
              </div>
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div className="space-y-1.5">
                <Label>{t('authSecurity.smtpFromAddress')}</Label>
                <Input
                  value={draft.smtp_config.from_address}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      smtp_config: { ...draft.smtp_config, from_address: e.target.value },
                    })
                  }
                  placeholder="noreply@company.com"
                />
              </div>
              <div className="space-y-1.5">
                <Label>{t('authSecurity.smtpFromName')}</Label>
                <Input
                  value={draft.smtp_config.from_name}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      smtp_config: { ...draft.smtp_config, from_name: e.target.value },
                    })
                  }
                  placeholder="AI-Routing-server"
                />
              </div>
            </div>

            <div className="border-t pt-4 space-y-2">
              <Label>{t('authSecurity.smtpTestTitle')}</Label>
              <div className="flex flex-wrap gap-2">
                <Input
                  className="flex-1 min-w-[220px]"
                  type="email"
                  placeholder="admin@company.com"
                  value={testEmail}
                  onChange={(e) => setTestEmail(e.target.value)}
                />
                <Button type="button" variant="outline" disabled={smtpTesting || !testEmail.trim()} onClick={runSMTPTest}>
                  {smtpTesting ? t('common.loading') : t('authSecurity.smtpTestButton')}
                </Button>
              </div>
              {smtpTestResult && (
                <Alert variant={smtpTestResult.ok ? 'success' : 'destructive'}>{smtpTestResult.msg}</Alert>
              )}
            </div>
          </CardContent>
        </Card>

        <div className="flex justify-end">
          <Button type="submit" disabled={!smtpDirty || savingSMTP}>
            {savingSMTP ? t('common.loading') : t('settings.saveSMTP')}
          </Button>
        </div>
      </form>
    </div>
  );
}
