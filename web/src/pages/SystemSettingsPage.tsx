import React, { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { RefreshCw } from 'lucide-react';
import { api, APIError, type SystemSettings } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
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
  const [settings, setSettings] = useState<SystemSettings | null>(null);
  const [cidrsText, setCidrsText] = useState('');
  const [error, setError] = useState('');
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    api
      .adminSettings()
      .then((cfg) => {
        setSettings(cfg);
        setCidrsText((cfg.admin_allowed_cidrs || []).join('\n'));
      })
      .catch(() => {});
  }, []);

  if (!settings) {
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setSaved(false);
    try {
      const parsedCIDRs = cidrsText
        .split(/[\n,;\s]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      const updated = await api.updateAdminSettings({
        self_signup_enabled: settings.self_signup_enabled,
        display_currency: settings.display_currency,
        exchange_rate_mode: settings.exchange_rate_mode,
        fixed_exchange_rate: settings.fixed_exchange_rate,
        timezone: settings.timezone,
        anthropic_1m_beta_header: settings.anthropic_1m_beta_header,
        admin_network_mode: settings.admin_network_mode,
        admin_separate_addr: settings.admin_separate_addr,
        admin_allowed_cidrs: parsedCIDRs,
      });
      setSettings(updated);
      setCidrsText((updated.admin_allowed_cidrs || []).join('\n'));
      setSaved(true);
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Save failed');
    }
  };

  const refreshRate = async () => {
    setError('');
    try {
      const res = await api.refreshExchangeRate();
      setSettings(res.settings);
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Refresh failed');
      const latest = await api.adminSettings();
      setSettings(latest);
    }
  };

  const currencyLabel = CURRENCY_LABELS[settings.display_currency] || settings.display_currency;

  return (
    <div className="space-y-6 max-w-3xl">
      <div>
        <h1 className="text-2xl font-bold">{t('settings.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('settings.subtitle')}</p>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}
      {saved && <Alert variant="success">{t('settings.savedNotice')}</Alert>}
      {settings.exchange_rate_mode === 'auto' && settings.auto_exchange_rate_error && (
        <Alert variant="warning">
          {t('settings.rateWarning')} {settings.auto_exchange_rate_error}
        </Alert>
      )}

      <form onSubmit={handleSave} className="space-y-5">
        <Card>
          <CardHeader>
            <CardTitle>{t('settings.sectionGeneralTitle')}</CardTitle>
            <CardDescription>{t('settings.sectionGeneralDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex items-center justify-between gap-4 border rounded-md p-3">
              <div>
                <Label>{t('settings.selfSignup')}</Label>
                <div className="text-xs text-muted-foreground mt-0.5">{t('settings.selfSignupDesc')}</div>
              </div>
              <Switch
                checked={settings.self_signup_enabled}
                onCheckedChange={(v) => setSettings({ ...settings, self_signup_enabled: v })}
              />
            </div>

            <div className="space-y-2">
              <Label>{t('settings.timezone')}</Label>
              <Input
                value={settings.timezone}
                onChange={(e) => setSettings({ ...settings, timezone: e.target.value })}
                placeholder="system, UTC, Asia/Seoul"
              />
              <p className="text-xs text-muted-foreground">{t('settings.timezoneHelp')}</p>
              <div className="flex flex-wrap gap-1.5">
                {TIMEZONE_PRESETS.map((tz) => (
                  <Button
                    key={tz}
                    type="button"
                    size="sm"
                    variant={settings.timezone === tz ? 'default' : 'outline'}
                    className="h-7 px-2 text-xs font-mono"
                    onClick={() => setSettings({ ...settings, timezone: tz })}
                  >
                    {tz}
                  </Button>
                ))}
              </div>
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
                  value={settings.display_currency}
                  onChange={(e) => setSettings({ ...settings, display_currency: e.target.value })}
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
                  value={settings.exchange_rate_mode}
                  onChange={(e) =>
                    setSettings({ ...settings, exchange_rate_mode: e.target.value as 'fixed' | 'auto' })
                  }
                >
                  <option value="fixed">{t('settings.exchangeModeFixed')}</option>
                  <option value="auto">{t('settings.exchangeModeAuto')}</option>
                </Select>
              </div>
            </div>

            {settings.exchange_rate_mode === 'fixed' ? (
              <div className="space-y-1.5">
                <Label>{t('settings.fixedRateWithCurrency', { currency: currencyLabel })}</Label>
                <Input
                  value={settings.fixed_exchange_rate}
                  onChange={(e) => setSettings({ ...settings, fixed_exchange_rate: e.target.value })}
                  placeholder="1400"
                />
                <p className="text-xs text-muted-foreground">
                  {t('settings.fixedRateHelp', {
                    currency: currencyLabel,
                    rate: settings.fixed_exchange_rate || '1.0',
                  })}
                </p>
              </div>
            ) : (
              <div className="space-y-2">
                <div className="flex flex-wrap items-end gap-2">
                  <div className="flex-1 min-w-[180px] space-y-1.5">
                    <Label>{t('settings.autoRateWithCurrency', { currency: currencyLabel })}</Label>
                    <Input readOnly value={settings.auto_exchange_rate} />
                  </div>
                  <Button type="button" variant="outline" onClick={refreshRate}>
                    <RefreshCw className="h-4 w-4" />
                    {t('settings.refreshNow')}
                  </Button>
                </div>
                <p className="text-xs text-muted-foreground">
                  {t('settings.autoRateHelp')}
                  {settings.auto_exchange_rate_updated_at
                    ? ` (${settings.auto_exchange_rate_updated_at})`
                    : ''}
                </p>
              </div>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>{t('settings.sectionProviderTitle')}</CardTitle>
            <CardDescription>{t('settings.sectionProviderDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-2">
            <Label>{t('settings.anthropicBeta')}</Label>
            <div className="flex flex-wrap gap-2">
              <Input
                className="flex-1 min-w-[220px] font-mono text-xs"
                value={settings.anthropic_1m_beta_header}
                onChange={(e) => setSettings({ ...settings, anthropic_1m_beta_header: e.target.value })}
                placeholder="context-1m-2025-08-07"
              />
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setSettings({ ...settings, anthropic_1m_beta_header: 'context-1m-2025-08-07' })}
              >
                {t('settings.resetDefault')}
              </Button>
            </div>
            <p className="text-xs text-muted-foreground">{t('settings.anthropicBetaHelp')}</p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>{t('settings.sectionNetworkTitle')}</CardTitle>
            <CardDescription>{t('settings.sectionNetworkDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="space-y-1.5">
              <Label>{t('settings.networkModeLabel')}</Label>
              <Select
                value={settings.admin_network_mode}
                onChange={(e) =>
                  setSettings({
                    ...settings,
                    admin_network_mode: e.target.value as 'same_port' | 'internal_only' | 'separate_port',
                  })
                }
              >
                <option value="same_port">{t('settings.networkModeSamePort')}</option>
                <option value="internal_only">{t('settings.networkModeInternalOnly')}</option>
                <option value="separate_port">{t('settings.networkModeSeparatePort')}</option>
              </Select>
            </div>

            {settings.admin_network_mode === 'internal_only' && (
              <div className="space-y-2">
                <Label>{t('settings.networkCIDRsLabel')}</Label>
                <textarea
                  className="w-full min-h-[96px] rounded-md border border-input bg-background px-3 py-2 text-xs font-mono"
                  value={cidrsText}
                  onChange={(e) => setCidrsText(e.target.value)}
                  placeholder={'127.0.0.1/32\n::1/128\n10.0.0.0/8\n192.168.0.0/16'}
                />
                <Alert variant="warning">{t('settings.networkInternalWarning')}</Alert>
              </div>
            )}

            {settings.admin_network_mode === 'separate_port' && (
              <div className="space-y-2">
                <Label>{t('settings.networkSeparateAddrLabel')}</Label>
                <Input
                  className="font-mono text-xs"
                  value={settings.admin_separate_addr}
                  onChange={(e) => setSettings({ ...settings, admin_separate_addr: e.target.value })}
                  placeholder="127.0.0.1:9090"
                />
                <p className="text-xs text-muted-foreground">{t('settings.networkSeparateAddrHelp')}</p>
              </div>
            )}
          </CardContent>
        </Card>

        <div className="flex justify-end">
          <Button type="submit">{t('common.save')}</Button>
        </div>
      </form>
    </div>
  );
}
