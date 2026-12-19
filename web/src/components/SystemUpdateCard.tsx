import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { CheckCircle2, Circle, RefreshCw, RotateCcw, ShieldAlert, UploadCloud } from 'lucide-react';
import { api, APIError, type SystemUpdateStatus } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatDateTime } from '@/lib/utils';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { MarkdownView } from '@/components/MarkdownView';

const ACTIVE_STATES = new Set([
  'downloading',
  'stopping',
  'backing_up',
  'installing',
  'starting',
  'rolling_back',
]);

const PROGRESS_STATES = ['downloading', 'stopping', 'backing_up', 'installing', 'starting', 'completed'] as const;

export function SystemUpdateCard() {
  const { t } = useTranslation();
  const { hasPermission } = useAuth();
  const [data, setData] = useState<SystemUpdateStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [checking, setChecking] = useState(false);
  const [applying, setApplying] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [confirmOpen, setConfirmOpen] = useState(false);

  const canApply = hasPermission('admin.update');
  const updaterState = data?.updater.state.state || 'idle';
  const isActive = Boolean(data?.updater.state.running) || ACTIVE_STATES.has(updaterState);

  const load = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const res = await api.adminSystemUpdate();
      setData(res);
      if (!silent) setError('');
    } catch (err) {
      if (!silent) {
        setError(err instanceof APIError ? err.message : t('systemUpdate.errorLoad'));
      }
    } finally {
      if (!silent) setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!isActive) return;
    const timer = window.setInterval(() => {
      void load(true);
    }, 3000);
    return () => window.clearInterval(timer);
  }, [isActive, load]);

  const progressIndex = useMemo(() => {
    const idx = PROGRESS_STATES.indexOf(updaterState as (typeof PROGRESS_STATES)[number]);
    return idx >= 0 ? idx : -1;
  }, [updaterState]);

  const handleCheck = async () => {
    setChecking(true);
    setError('');
    setNotice('');
    try {
      const res = await api.checkSystemUpdate();
      setData(res);
      if (!res.update.error) setNotice(t('systemUpdate.checkedNotice'));
    } catch (err) {
      setError(err instanceof APIError ? err.message : t('systemUpdate.errorCheck'));
    } finally {
      setChecking(false);
    }
  };

  const handleApply = async () => {
    if (!data) return;
    setApplying(true);
    setError('');
    setNotice('');
    try {
      const target = data.update.latest_version || 'latest';
      const res = await api.applySystemUpdate({ version: target, confirm: true });
      setData(res);
      setConfirmOpen(false);
      setNotice(t('systemUpdate.updateRequested'));
    } catch (err) {
      setError(err instanceof APIError ? err.message : t('systemUpdate.errorApply'));
      setConfirmOpen(false);
    } finally {
      setApplying(false);
    }
  };

  if (!data) {
    if (error) {
      return (
        <Card>
          <CardHeader>
            <CardTitle>{t('systemUpdate.title')}</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <Alert variant="destructive">{error}</Alert>
            <Button variant="outline" onClick={() => void load()} disabled={loading}>
              {loading ? t('common.loading') : t('common.retry')}
            </Button>
          </CardContent>
        </Card>
      );
    }
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  const update = data.update;
  const updater = data.updater;
  const state = updater.state;
  const progressSteps: Array<{ key: string; label: string }> = [
    { key: 'downloading', label: t('systemUpdate.stepDownloading') },
    { key: 'stopping', label: t('systemUpdate.stepStopping') },
    { key: 'backing_up', label: t('systemUpdate.stepBackup') },
    { key: 'installing', label: t('systemUpdate.stepInstalling') },
    { key: 'starting', label: t('systemUpdate.stepStarting') },
    { key: 'completed', label: t('systemUpdate.stepHealth') },
  ];

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle className="flex items-center gap-2">
                <UploadCloud className="h-4 w-4 text-primary" />
                {t('systemUpdate.title')}
              </CardTitle>
              <CardDescription className="mt-1">{t('systemUpdate.subtitle')}</CardDescription>
            </div>
            <Badge variant={update.update_available ? 'warning' : update.latest_version ? 'success' : 'secondary'}>
              {update.update_available
                ? t('systemUpdate.updateAvailable')
                : update.latest_version
                  ? t('systemUpdate.upToDate')
                  : t('systemUpdate.notChecked')}
            </Badge>
          </div>
        </CardHeader>
        <CardContent className="space-y-4">
          {error && <Alert variant="destructive">{error}</Alert>}
          {notice && <Alert variant="success">{notice}</Alert>}
          {!update.enabled && <Alert variant="warning">{t('systemUpdate.checkerDisabled')}</Alert>}
          {update.error && <Alert variant="warning">{update.error}</Alert>}

          <div className="grid gap-3 sm:grid-cols-2">
            <div className="rounded-md border p-3">
              <div className="text-xs text-muted-foreground">{t('systemUpdate.currentVersion')}</div>
              <div className="mt-1 font-mono text-lg font-semibold">{data.version.version}</div>
              <div className="mt-1 text-xs text-muted-foreground">
                {t('systemUpdate.commit')}: <span className="font-mono">{data.version.commit}</span>
              </div>
              <div className="text-xs text-muted-foreground">
                {t('systemUpdate.buildDate')}: {data.version.build_date}
              </div>
            </div>
            <div className="rounded-md border p-3">
              <div className="text-xs text-muted-foreground">{t('systemUpdate.latestVersion')}</div>
              <div className="mt-1 font-mono text-lg font-semibold">{update.latest_version || '-'}</div>
              <div className="mt-1 text-xs text-muted-foreground">
                {t('systemUpdate.lastChecked')}: {update.checked_at ? formatDateTime(update.checked_at) : '-'}
              </div>
              <div className="text-xs text-muted-foreground">
                {t('systemUpdate.repository')}: <span className="font-mono">{update.repo}</span>
              </div>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Button variant="outline" onClick={() => void handleCheck()} disabled={checking || !update.enabled}>
              <RefreshCw className={`h-4 w-4 ${checking ? 'animate-spin' : ''}`} />
              {checking ? t('systemUpdate.checking') : t('systemUpdate.checkNow')}
            </Button>
            {update.release_url && (
              <Button variant="ghost" asChild={false} onClick={() => window.open(update.release_url, '_blank', 'noopener,noreferrer')}>
                {t('systemUpdate.viewRelease')}
              </Button>
            )}
            {update.update_available && updater.available && canApply && (
              <Button onClick={() => setConfirmOpen(true)} disabled={isActive || applying}>
                <UploadCloud className="h-4 w-4" />
                {isActive ? t('systemUpdate.updateInProgress') : t('systemUpdate.applyUpdate')}
              </Button>
            )}
          </div>

          {!updater.available && (
            <Alert>
              <div className="font-medium">{t('systemUpdate.updaterUnavailableTitle')}</div>
              <div className="mt-1 text-xs">{t('systemUpdate.updaterUnavailableDesc')}</div>
            </Alert>
          )}

          {updater.available && (
            <div className="rounded-md border p-3 space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="text-sm font-medium">{t('systemUpdate.updaterStatus')}</div>
                <Badge
                  variant={
                    state.state === 'completed'
                      ? 'success'
                      : state.state === 'failed'
                        ? 'destructive'
                        : state.state === 'rolled_back'
                          ? 'warning'
                          : isActive
                            ? 'default'
                            : 'secondary'
                  }
                >
                  {t(`systemUpdate.state_${state.state}`, { defaultValue: state.state })}
                </Badge>
              </div>
              {state.target_version && (
                <div className="text-xs text-muted-foreground">
                  {t('systemUpdate.targetVersion')}: <span className="font-mono">{state.target_version}</span>
                </div>
              )}
              {state.message && <div className="text-sm">{state.message}</div>}
              {state.backup_path && (
                <div className="text-xs text-muted-foreground">
                  {t('systemUpdate.backupPath')}: <span className="font-mono break-all">{state.backup_path}</span>
                </div>
              )}
              {state.updated_at && (
                <div className="text-xs text-muted-foreground">
                  {t('systemUpdate.updatedAt')}: {formatDateTime(state.updated_at)}
                </div>
              )}

              {isActive && progressIndex >= 0 && (
                <div className="space-y-1.5 pt-1">
                  {progressSteps.map((step, idx) => {
                    const done = idx < progressIndex;
                    const current = idx === progressIndex;
                    return (
                      <div key={step.key} className="flex items-center gap-2 text-sm">
                        {done ? (
                          <CheckCircle2 className="h-4 w-4 text-emerald-600" />
                        ) : (
                          <Circle className={`h-4 w-4 ${current ? 'text-primary animate-pulse' : 'text-muted-foreground'}`} />
                        )}
                        <span className={done || current ? 'text-foreground' : 'text-muted-foreground'}>{step.label}</span>
                      </div>
                    );
                  })}
                </div>
              )}

              {state.state === 'completed' && <Alert variant="success">{t('systemUpdate.completedNotice')}</Alert>}
              {state.state === 'rolled_back' && (
                <Alert variant="warning">
                  <div className="flex items-start gap-2">
                    <RotateCcw className="h-4 w-4 mt-0.5" />
                    <div>
                      <div className="font-medium">{t('systemUpdate.rolledBackTitle')}</div>
                      <div className="mt-1 text-xs">{state.error || t('systemUpdate.rolledBackNotice')}</div>
                    </div>
                  </div>
                </Alert>
              )}
              {state.state === 'failed' && (
                <Alert variant="destructive">
                  <div className="flex items-start gap-2">
                    <ShieldAlert className="h-4 w-4 mt-0.5" />
                    <div>
                      <div className="font-medium">{t('systemUpdate.failedTitle')}</div>
                      <div className="mt-1 text-xs">{state.error || t('systemUpdate.failedNotice')}</div>
                    </div>
                  </div>
                </Alert>
              )}
            </div>
          )}

          {update.release_notes && (
            <div className="rounded-md border p-3">
              <div className="mb-2 text-sm font-medium">{t('systemUpdate.releaseNotes')}</div>
              <div className="max-h-64 overflow-y-auto text-sm">
                <MarkdownView content={update.release_notes} />
              </div>
            </div>
          )}

          {!updater.available && (
            <div className="rounded-md border p-3 text-xs text-muted-foreground space-y-1">
              <div className="font-medium text-foreground">{t('systemUpdate.manualUpdateTitle')}</div>
              <div>{t('systemUpdate.manualUpdateDesc')}</div>
              <pre className="mt-2 overflow-x-auto rounded bg-muted p-2 font-mono">
                curl -fsSL https://github.com/Hemmin-AI/AI-Routing-server/releases/latest/download/install.sh | sh
              </pre>
            </div>
          )}
        </CardContent>
      </Card>

      <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('systemUpdate.confirmTitle')}</DialogTitle>
            <DialogDescription>
              {t('systemUpdate.confirmDesc', { version: update.latest_version || 'latest' })}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-sm">
            <Alert variant="warning">{t('systemUpdate.confirmBackupNote')}</Alert>
            <Alert variant="destructive">{t('systemUpdate.confirmNoDbRestore')}</Alert>
            <div className="flex justify-end gap-2 pt-2">
              <Button variant="outline" onClick={() => setConfirmOpen(false)} disabled={applying}>
                {t('common.cancel')}
              </Button>
              <Button onClick={() => void handleApply()} disabled={applying}>
                {applying ? t('systemUpdate.applying') : t('systemUpdate.confirmButton')}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
