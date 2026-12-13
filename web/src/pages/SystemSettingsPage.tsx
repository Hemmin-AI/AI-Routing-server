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

export function SystemSettingsPage() {
  const { t } = useTranslation();
  const { refreshProfile } = useAuth();
  const [settings, setSettings] = useState<SystemSettings | null>(null);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    api.adminSettings().then(setSettings).catch(() => {});
  }, []);

  if (!settings) {
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setSaved(false);
    try {
      const updated = await api.updateAdminSettings({
        self_signup_enabled: settings.self_signup_enabled,
        display_currency: settings.display_currency,
        exchange_rate_mode: settings.exchange_rate_mode,
        fixed_exchange_rate: settings.fixed_exchange_rate,
        timezone: settings.timezone,
        anthropic_1m_beta_header: settings.anthropic_1m_beta_header,
      });
      setSettings(updated);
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

  return (
    <div className="space-y-6 max-w-2xl">
      <div>
        <h1 className="text-2xl font-bold">{t('settings.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('settings.subtitle')}</p>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}
      {saved && <Alert variant="success">{t('common.save')} OK</Alert>}
      {settings.exchange_rate_mode === 'auto' && settings.auto_exchange_rate_error && (
        <Alert variant="warning">
          {t('settings.rateWarning')} {settings.auto_exchange_rate_error}
        </Alert>
      )}

      <Card>
        <CardHeader>
          <CardTitle>{t('settings.title')}</CardTitle>
          <CardDescription>{t('settings.subtitle')}</CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={handleSave} className="space-y-4">
            <div className="flex items-center justify-between border rounded p-3">
              <div>
                <Label>{t('settings.selfSignup')}</Label>
                <div className="text-xs text-muted-foreground">{t('settings.selfSignupDesc')}</div>
              </div>
              <Switch
                checked={settings.self_signup_enabled}
                onCheckedChange={(v) => setSettings({ ...settings, self_signup_enabled: v })}
              />
            </div>

            <div>
              <Label>{t('settings.timezone')}</Label>
              <Input
                value={settings.timezone}
                onChange={(e) => setSettings({ ...settings, timezone: e.target.value })}
                placeholder="system, UTC, Asia/Seoul"
              />
            </div>

            <div className="grid grid-cols-2 gap-3">
              <div>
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
              <div>
                <Label>{t('settings.exchangeMode')}</Label>
                <Select
                  value={settings.exchange_rate_mode}
                  onChange={(e) => setSettings({ ...settings, exchange_rate_mode: e.target.value as 'fixed' | 'auto' })}
                >
                  <option value="fixed">fixed</option>
                  <option value="auto">auto</option>
                </Select>
              </div>
            </div>

            {settings.exchange_rate_mode === 'fixed' ? (
              <div>
                <Label>{t('settings.fixedRate')}</Label>
                <Input
                  value={settings.fixed_exchange_rate}
                  onChange={(e) => setSettings({ ...settings, fixed_exchange_rate: e.target.value })}
                />
              </div>
            ) : (
              <div className="flex items-end gap-2">
                <div className="flex-1">
                  <Label>{t('settings.autoRate')}</Label>
                  <Input readOnly value={settings.auto_exchange_rate} />
                </div>
                <Button type="button" variant="outline" onClick={refreshRate}>
                  <RefreshCw className="h-4 w-4" />
                  {t('settings.refreshNow')}
                </Button>
              </div>
            )}

            <div>
              <Label>{t('settings.anthropicBeta')}</Label>
              <Input
                value={settings.anthropic_1m_beta_header}
                onChange={(e) => setSettings({ ...settings, anthropic_1m_beta_header: e.target.value })}
              />
            </div>

            <Button type="submit">{t('common.save')}</Button>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}
