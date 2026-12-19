import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, ChevronDown, ChevronRight, Mail, RefreshCw } from 'lucide-react';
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
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { UnsavedChangesDialog } from '@/components/UnsavedChangesDialog';
import { SystemUpdateCard } from '@/components/SystemUpdateCard';

const TIMEZONE_PRESETS = ['system', 'UTC', 'Asia/Seoul', 'Asia/Tokyo', 'America/New_York', 'Europe/London'];

const CURRENCY_LABELS: Record<string, string> = {
  USD: 'USD ($)',
  KRW: 'KRW (₩)',
  JPY: 'JPY (¥)',
  EUR: 'EUR (€)',
};

type SettingsTab = 'general' | 'currency' | 'smtp' | 'update';

function parseSettingsTab(param: string | null, hash: string): SettingsTab {
  if (hash === '#update') return 'update';
  if (hash === '#smtp') return 'smtp';
  if (hash === '#billing' || hash === '#currency') return 'currency';
  if (hash === '#timezone' || hash === '#general' || hash === '#routing') return 'general';
  if (param === 'currency' || param === 'smtp' || param === 'update') return param;
  return 'general';
}

function buildTimezoneOptions(): string[] {
  const set = new Set<string>(TIMEZONE_PRESETS);
  try {
    const intl = Intl as typeof Intl & { supportedValuesOf?: (key: string) => string[] };
    if (typeof intl.supportedValuesOf === 'function') {
      for (const tz of intl.supportedValuesOf('timeZone')) set.add(tz);
    }
  } catch {
    // ignore unsupported browser API
  }
  return Array.from(set);
}

export function SystemSettingsPage() {
  const { t } = useTranslation();
  const location = useLocation();
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();
  const { refreshProfile } = useAuth();
  const [savedSettings, setSavedSettings] = useState<SystemSettings | null>(null);
  const [draft, setDraft] = useState<SystemSettings | null>(null);
  const [smtpPassword, setSmtpPassword] = useState('');
  const [showSmtpConfig, setShowSmtpConfig] = useState(false);
  const [confirmDisableSMTPOpen, setConfirmDisableSMTPOpen] = useState(false);

  const [savingTimezone, setSavingTimezone] = useState(false);
  const [savingBilling, setSavingBilling] = useState(false);
  const [savingSMTP, setSavingSMTP] = useState(false);
  const [loadingSettings, setLoadingSettings] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [error, setError] = useState('');
  const [savedNotice, setSavedNotice] = useState('');

  const [testEmail, setTestEmail] = useState('');
  const [smtpTestResult, setSmtpTestResult] = useState<{ ok: boolean; msg: string } | null>(null);
  const [smtpTesting, setSmtpTesting] = useState(false);

  const tab = parseSettingsTab(searchParams.get('tab'), location.hash);
  const timezoneOptions = useMemo(buildTimezoneOptions, []);

  const loadSettings = useCallback(async () => {
    setLoadingSettings(true);
    setLoadError('');
    try {
      const cfg = await api.adminSettings();
      setSavedSettings(cfg);
      setDraft(cfg);
    } catch (err) {
      setLoadError(err instanceof APIError ? err.message : 'Failed to load settings');
    } finally {
      setLoadingSettings(false);
    }
  }, []);

  useEffect(() => {
    void loadSettings();
  }, [loadSettings]);

  const timezoneDirty = useMemo(() => {
    if (!savedSettings || !draft) return false;
    return draft.timezone !== savedSettings.timezone;
  }, [savedSettings, draft]);

  const billingDirty = useMemo(() => {
    if (!savedSettings || !draft) return false;
    return (
      draft.display_currency !== savedSettings.display_currency ||
      draft.exchange_rate_mode !== savedSettings.exchange_rate_mode ||
      draft.fixed_exchange_rate !== savedSettings.fixed_exchange_rate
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

  const applyTab = (next: SettingsTab) => {
    setError('');
    setSavedNotice('');
    navigate(
      {
        pathname: '/admin/settings',
        search: next === 'general' ? '' : `?tab=${next}`,
      },
      { replace: true },
    );
  };

  if (!draft || !savedSettings) {
    if (loadError) {
      return (
        <div className="space-y-4">
          <h1 className="text-2xl font-bold">{t('settings.title')}</h1>
          <Alert variant="destructive">{loadError}</Alert>
          <Button variant="outline" onClick={() => void loadSettings()} disabled={loadingSettings}>
            {loadingSettings ? t('common.loading') : t('common.retry')}
          </Button>
        </div>
      );
    }
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  const isUSD = draft.display_currency === 'USD';
  const willDisableEmailVerification = !draft.smtp_enabled && savedSettings.email_verification_required;
  const smtpConfigVisible = draft.smtp_enabled || showSmtpConfig;

  const handleSaveTimezone = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!timezoneDirty) return;
    setSavingTimezone(true);
    setError('');
    setSavedNotice('');
    try {
      const updated = await api.updateAdminSettings({ timezone: draft.timezone });
      setSavedSettings(updated);
      setDraft((prev) => (prev ? { ...prev, timezone: updated.timezone } : updated));
      setSavedNotice(t('settings.savedNotice'));
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Save failed');
    } finally {
      setSavingTimezone(false);
    }
  };

  const handleSaveBilling = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!billingDirty) return;
    setSavingBilling(true);
    setError('');
    setSavedNotice('');
    try {
      const updated = await api.updateAdminSettings({
        display_currency: draft.display_currency,
        exchange_rate_mode: draft.exchange_rate_mode,
        fixed_exchange_rate: draft.fixed_exchange_rate,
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
            }
          : updated,
      );
      setSavedNotice(t('settings.savedNotice'));
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Save failed');
    } finally {
      setSavingBilling(false);
    }
  };

  const performSaveSMTP = async () => {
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
      setConfirmDisableSMTPOpen(false);
      setSavedNotice(t('settings.smtpSavedNotice'));
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Save SMTP failed');
    } finally {
      setSavingSMTP(false);
    }
  };

  const handleSaveSMTP = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!smtpDirty) return;
    if (willDisableEmailVerification) {
      setConfirmDisableSMTPOpen(true);
      return;
    }
    await performSaveSMTP();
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

  const tabs: Array<{ id: SettingsTab; label: string; dirty: boolean }> = [
    { id: 'general', label: t('settings.tabGeneral'), dirty: timezoneDirty },
    { id: 'currency', label: t('settings.tabCurrency'), dirty: billingDirty },
    { id: 'smtp', label: t('settings.tabSMTP'), dirty: smtpDirty },
    { id: 'update', label: t('settings.tabUpdate'), dirty: false },
  ];

  return (
    <div className="space-y-5 max-w-3xl">
      <div>
        <h1 className="text-2xl font-bold">{t('settings.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('settings.subtitle')}</p>
      </div>

      <div className="flex flex-wrap gap-2" role="tablist" aria-label={t('settings.title')}>
        {tabs.map((item) => (
          <Button
            key={item.id}
            type="button"
            role="tab"
            aria-selected={tab === item.id}
            variant={tab === item.id ? 'default' : 'outline'}
            size="sm"
            onClick={() => applyTab(item.id)}
          >
            {item.label}
            {item.dirty && <span className="ml-1 h-1.5 w-1.5 rounded-full bg-amber-500" aria-hidden="true" />}
          </Button>
        ))}
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}
      {savedNotice && <Alert variant="success">{savedNotice}</Alert>}

      {tab === 'update' && <SystemUpdateCard />}

      {tab === 'general' && (
        <form onSubmit={handleSaveTimezone} className="space-y-4">
          <Card id="timezone" className="scroll-mt-6">
            <CardHeader>
              <CardTitle>{t('settings.sectionTimezoneTitle')}</CardTitle>
              <CardDescription>{t('settings.sectionTimezoneDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-2">
              <Label htmlFor="settings-timezone">{t('settings.timezone')}</Label>
              <Input
                id="settings-timezone"
                list="settings-timezone-options"
                value={draft.timezone}
                onChange={(e) => setDraft({ ...draft, timezone: e.target.value })}
                placeholder={t('settings.timezonePlaceholder')}
              />
              <datalist id="settings-timezone-options">
                {timezoneOptions.map((tz) => (
                  <option key={tz} value={tz} />
                ))}
              </datalist>
              <p className="text-xs text-muted-foreground">{t('settings.timezoneHelp')}</p>
              <div className="flex flex-wrap gap-1.5 pt-1">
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
          <div className="flex justify-end">
            <Button type="submit" disabled={!timezoneDirty || savingTimezone}>
              {savingTimezone ? t('common.loading') : t('settings.saveGeneral')}
            </Button>
          </div>
        </form>
      )}

      {tab === 'currency' && (
        <form onSubmit={handleSaveBilling} className="space-y-4">
          {!isUSD && draft.exchange_rate_mode === 'auto' && draft.auto_exchange_rate_error && (
            <Alert variant="warning">
              {t('settings.rateWarning')} {draft.auto_exchange_rate_error}
            </Alert>
          )}
          <Card id="billing" className="scroll-mt-6">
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
                {!isUSD && (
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
                )}
              </div>

              {isUSD ? (
                <p className="text-xs text-muted-foreground">{t('settings.usdBaseCurrencyNote')}</p>
              ) : draft.exchange_rate_mode === 'fixed' ? (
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
          <div className="flex justify-end">
            <Button type="submit" disabled={!billingDirty || savingBilling}>
              {savingBilling ? t('common.loading') : t('settings.saveBilling')}
            </Button>
          </div>
        </form>
      )}

      {tab === 'smtp' && (
        <form onSubmit={handleSaveSMTP} className="space-y-4">
          <Card id="smtp" className="scroll-mt-6">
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

              {willDisableEmailVerification && (
                <Alert variant="warning">{t('settings.smtpDisableEmailVerifWarning')}</Alert>
              )}

              {!draft.smtp_enabled && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  aria-expanded={smtpConfigVisible}
                  onClick={() => setShowSmtpConfig((v) => !v)}
                >
                  {smtpConfigVisible ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
                  {smtpConfigVisible ? t('settings.smtpHideConfig') : t('settings.smtpShowConfig')}
                </Button>
              )}

              {smtpConfigVisible && (
                <>
                  <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                    <div className="sm:col-span-2 space-y-1.5">
                      <Label>{t('settings.smtpHost')}</Label>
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
                      <Label>{t('settings.smtpPort')}</Label>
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
                      <Label>{t('settings.smtpTlsMode')}</Label>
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
                        <option value="starttls">{t('settings.tlsStarttls')}</option>
                        <option value="implicit_tls">{t('settings.tlsImplicit')}</option>
                        <option value="none">{t('settings.tlsNone')}</option>
                      </Select>
                    </div>
                    <div className="space-y-1.5">
                      <Label>{t('settings.smtpUsername')}</Label>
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
                      <Button
                        type="button"
                        variant="outline"
                        disabled={smtpTesting || !testEmail.trim()}
                        onClick={runSMTPTest}
                      >
                        {smtpTesting ? t('common.loading') : t('authSecurity.smtpTestButton')}
                      </Button>
                    </div>
                    {smtpTestResult && (
                      <Alert variant={smtpTestResult.ok ? 'success' : 'destructive'}>{smtpTestResult.msg}</Alert>
                    )}
                  </div>
                </>
              )}
            </CardContent>
          </Card>

          <div className="flex justify-end">
            <Button type="submit" disabled={!smtpDirty || savingSMTP}>
              {savingSMTP ? t('common.loading') : t('settings.saveSMTP')}
            </Button>
          </div>
        </form>
      )}

      <Dialog open={confirmDisableSMTPOpen} onOpenChange={setConfirmDisableSMTPOpen}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <AlertTriangle className="h-5 w-5 text-amber-500" />
              {t('settings.smtpDisableConfirmTitle')}
            </DialogTitle>
            <DialogDescription>{t('settings.smtpDisableConfirmDesc')}</DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2 pt-2">
            <Button
              type="button"
              variant="outline"
              disabled={savingSMTP}
              onClick={() => setConfirmDisableSMTPOpen(false)}
            >
              {t('common.cancel')}
            </Button>
            <Button type="button" variant="destructive" disabled={savingSMTP} onClick={performSaveSMTP}>
              {savingSMTP ? t('common.loading') : t('settings.smtpDisableConfirmButton')}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <UnsavedChangesDialog when={timezoneDirty || billingDirty || smtpDirty} />
    </div>
  );
}
