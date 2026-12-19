import React, { useEffect, useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { KeyRound, Link2, Route, ShieldAlert, SlidersHorizontal } from 'lucide-react';
import { api, APIError, type SystemSettings } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Alert } from '@/components/ui/alert';
import { UnsavedChangesDialog } from '@/components/UnsavedChangesDialog';

type RoutingTab = 'general' | 'byok' | 'compat';

function parseRoutingTab(raw: string | null): RoutingTab {
  if (raw === 'byok' || raw === 'compat') return raw;
  return 'general';
}

export function RoutingPolicyPage() {
  const { t } = useTranslation();
  const { hasPermission, refreshProfile } = useAuth();
  const [searchParams, setSearchParams] = useSearchParams();
  const tab = parseRoutingTab(searchParams.get('tab'));
  const applyTab = (next: RoutingTab) => {
    setSearchParams(next === 'general' ? {} : { tab: next }, { replace: true });
  };
  const [saved, setSaved] = useState<SystemSettings | null>(null);
  const [byokEnabled, setByokEnabled] = useState(false);
  const [anthropicBeta, setAnthropicBeta] = useState('context-1m-2025-08-07');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  useEffect(() => {
    api
      .adminSettings()
      .then((cfg) => {
        setSaved(cfg);
        setByokEnabled(cfg.byok_enabled);
        setAnthropicBeta(cfg.anthropic_1m_beta_header);
      })
      .catch((err) => setError(err instanceof APIError ? err.message : 'Failed to load settings'));
  }, []);

  const byokDirty = Boolean(saved) && byokEnabled !== saved?.byok_enabled;
  const compatDirty = Boolean(saved) && anthropicBeta.trim() !== (saved?.anthropic_1m_beta_header || '').trim();
  const dirty = byokDirty || compatDirty;
  const currentDirty = tab === 'byok' ? byokDirty : tab === 'compat' ? compatDirty : false;

  const tabs: Array<{ id: RoutingTab; label: string; icon: React.ComponentType<{ className?: string }> }> = useMemo(
    () => [
      { id: 'general', label: t('routingPolicy.tabGeneral'), icon: Route },
      { id: 'byok', label: t('routingPolicy.tabByok'), icon: KeyRound },
      { id: 'compat', label: t('routingPolicy.tabCompat'), icon: Link2 },
    ],
    [t],
  );

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!currentDirty) return;
    setSaving(true);
    setError('');
    setNotice('');
    try {
      const payload: Partial<SystemSettings> = {};
      if (tab === 'byok') payload.byok_enabled = byokEnabled;
      if (tab === 'compat') payload.anthropic_1m_beta_header = anthropicBeta.trim();
      const updated = await api.updateAdminSettings(payload);
      setSaved(updated);
      setByokEnabled(updated.byok_enabled);
      setAnthropicBeta(updated.anthropic_1m_beta_header);
      setNotice(tab === 'compat' ? t('providers.compatSavedNotice') : t('routingPolicy.savedNotice'));
      if (tab === 'byok') await refreshProfile();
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

      <div className="flex flex-wrap gap-2" role="tablist" aria-label={t('routingPolicy.title')}>
        {tabs.map((item) => {
          const Icon = item.icon;
          return (
            <Button
              key={item.id}
              type="button"
              role="tab"
              aria-selected={tab === item.id}
              variant={tab === item.id ? 'default' : 'outline'}
              size="sm"
              onClick={() => applyTab(item.id)}
            >
              <Icon className="h-3.5 w-3.5" />
              {item.label}
              {((item.id === 'byok' && byokDirty) || (item.id === 'compat' && compatDirty)) && (
                <span className="ml-1 h-1.5 w-1.5 rounded-full bg-amber-500" aria-hidden="true" />
              )}
            </Button>
          );
        })}
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}
      {notice && <Alert variant="success">{notice}</Alert>}

      <form onSubmit={handleSave} className="space-y-4">
        {tab === 'general' && (
          <>
            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <SlidersHorizontal className="h-4 w-4 text-primary" />
                  {t('routingPolicy.generalTitle')}
                </CardTitle>
                <CardDescription>{t('routingPolicy.generalDesc')}</CardDescription>
              </CardHeader>
              <CardContent className="space-y-3 text-xs text-muted-foreground">
                <div className="rounded-md border p-3 space-y-1">
                  <div className="font-medium text-foreground">{t('routingPolicy.priorityTitle')}</div>
                  <p>{t('routingPolicy.priorityDesc')}</p>
                </div>
                <div className="rounded-md border p-3 space-y-1">
                  <div className="font-medium text-foreground">{t('routingPolicy.fallbackTitle')}</div>
                  <p>{t('routingPolicy.fallbackDesc')}</p>
                </div>
                <div className="rounded-md border bg-muted/20 p-3 space-y-1">
                  <div className="font-medium text-foreground">{t('routingPolicy.futurePolicyTitle')}</div>
                  <p>{t('routingPolicy.futurePolicyDesc')}</p>
                </div>
                <div>
                  <Button asChild variant="outline" size="sm">
                    <Link to="/admin/models">{t('routingPolicy.goVirtualModels')}</Link>
                  </Button>
                </div>
              </CardContent>
            </Card>
          </>
        )}

        {tab === 'byok' && (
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
        )}

        {tab === 'compat' && (
          <>
            <Card>
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <Link2 className="h-4 w-4 text-primary" />
                  {t('routingPolicy.compatTitle')}
                </CardTitle>
                <CardDescription>{t('settings.sectionProviderDesc')}</CardDescription>
              </CardHeader>
              <CardContent className="space-y-3">
                <div className="space-y-1.5">
                  <Label htmlFor="routing-anthropic-beta">{t('settings.anthropicBeta')}</Label>
                  <div className="flex flex-wrap gap-2">
                    <Input
                      id="routing-anthropic-beta"
                      className="flex-1 min-w-[220px] font-mono text-xs"
                      value={anthropicBeta}
                      onChange={(e) => setAnthropicBeta(e.target.value)}
                      placeholder="context-1m-2025-08-07"
                    />
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => setAnthropicBeta('context-1m-2025-08-07')}
                    >
                      {t('settings.resetDefault')}
                    </Button>
                  </div>
                  <p className="text-xs text-muted-foreground">{t('settings.anthropicBetaHelp')}</p>
                </div>
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle className="text-base">{t('routingPolicy.unsupportedTitle')}</CardTitle>
                <CardDescription>{t('routingPolicy.unsupportedDesc')}</CardDescription>
              </CardHeader>
              <CardContent className="space-y-3 text-xs text-muted-foreground">
                <p>{t('routingPolicy.unsupportedHelp')}</p>
                <Button asChild variant="outline" size="sm">
                  <Link to="/admin/models">{t('routingPolicy.goVirtualModels')}</Link>
                </Button>
              </CardContent>
            </Card>
          </>
        )}

        {tab !== 'general' && (
          <div className="flex justify-end">
            <Button type="submit" disabled={!currentDirty || saving}>
              {saving ? t('common.loading') : t('common.save')}
            </Button>
          </div>
        )}
      </form>

      <UnsavedChangesDialog when={dirty} />
    </div>
  );
}
