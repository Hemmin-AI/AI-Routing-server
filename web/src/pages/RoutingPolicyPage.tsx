import React, { useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { KeyRound, ShieldAlert } from 'lucide-react';
import { api, APIError, type SystemSettings } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/switch';
import { Alert } from '@/components/ui/alert';
import { UnsavedChangesDialog } from '@/components/UnsavedChangesDialog';

export function RoutingPolicyPage() {
  const { t } = useTranslation();
  const { hasPermission, refreshProfile } = useAuth();
  const [saved, setSaved] = useState<SystemSettings | null>(null);
  const [byokEnabled, setByokEnabled] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  useEffect(() => {
    api
      .adminSettings()
      .then((cfg) => {
        setSaved(cfg);
        setByokEnabled(cfg.byok_enabled);
      })
      .catch((err) => setError(err instanceof APIError ? err.message : 'Failed to load settings'));
  }, []);

  const dirty = useMemo(() => Boolean(saved) && byokEnabled !== saved?.byok_enabled, [saved, byokEnabled]);

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!dirty) return;
    setSaving(true);
    setError('');
    setNotice('');
    try {
      const updated = await api.updateAdminSettings({ byok_enabled: byokEnabled });
      setSaved(updated);
      setByokEnabled(updated.byok_enabled);
      setNotice(t('routingPolicy.savedNotice'));
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Save failed');
    } finally {
      setSaving(false);
    }
  };

  if (!saved) {
    if (error) return <Alert variant="destructive">{error}</Alert>;
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  return (
    <div className="space-y-6 max-w-3xl">
      <div>
        <h1 className="text-2xl font-bold">{t('routingPolicy.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('routingPolicy.subtitle')}</p>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}
      {notice && <Alert variant="success">{notice}</Alert>}

      <form onSubmit={handleSave} className="space-y-4">
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-center justify-between gap-3">
              <CardTitle className="flex items-center gap-2">
                <KeyRound className="h-4 w-4 text-primary" />
                {t('routingPolicy.byokCardTitle')}
              </CardTitle>
              <div className="flex items-center gap-2">
                <Badge variant={byokEnabled ? 'success' : 'secondary'}>
                  {byokEnabled ? t('common.enabled') : t('common.disabled')}
                </Badge>
                <Switch
                  checked={byokEnabled}
                  onCheckedChange={setByokEnabled}
                  aria-label={t('routingPolicy.byokCardTitle')}
                />
              </div>
            </div>
            <CardDescription>{t('routingPolicy.byokCardDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            {!byokEnabled && (
              <Alert variant="warning">
                <div className="flex items-start gap-2 text-xs">
                  <ShieldAlert className="h-4 w-4 shrink-0 mt-0.5" />
                  <div className="space-y-1">
                    <div>{t('routingPolicy.byokDisabledImpact')}</div>
                    {hasPermission('admin.groups') && (
                      <Link to="/admin/groups" className="underline font-medium">
                        {t('routingPolicy.goToPolicyGroups')}
                      </Link>
                    )}
                  </div>
                </div>
              </Alert>
            )}

            <p className="text-xs text-muted-foreground">{t('routingPolicy.byokGroupNote')}</p>
          </CardContent>
        </Card>

        <div className="flex justify-end">
          <Button type="submit" disabled={!dirty || saving}>
            {saving ? t('common.loading') : t('common.save')}
          </Button>
        </div>
      </form>

      <UnsavedChangesDialog when={dirty} />
    </div>
  );
}
