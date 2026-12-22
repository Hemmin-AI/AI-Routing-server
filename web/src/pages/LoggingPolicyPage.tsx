import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Play, Plus, RefreshCw, Trash2 } from 'lucide-react';
import {
  api,
  APIError,
  type LogPurgeMode,
  type LogPurgePreview,
  type MaskingPresets,
  type MaskingRule,
  type RetentionPreview,
  type SystemSettings,
} from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { localDayEndISO, localDayStartISO } from '@/lib/utils';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { UnsavedChangesDialog } from '@/components/UnsavedChangesDialog';

const PRESET_KEYS: Array<keyof MaskingPresets> = [
  'llm_api_keys',
  'cloud_keys',
  'bearer_jwt',
  'password_assignment',
  'email',
  'phone',
];

type LoggingTab = 'policy' | 'retention' | 'masking';

function parseLoggingTab(raw: string | null): LoggingTab {
  if (raw === 'retention' || raw === 'masking') return raw;
  return 'policy';
}

export function LoggingPolicyPage() {
  const { t } = useTranslation();
  const [searchParams, setSearchParams] = useSearchParams();
  const tab = parseLoggingTab(searchParams.get('tab'));
  const applyTab = (next: LoggingTab) => {
    setSearchParams(next === 'policy' ? {} : { tab: next }, { replace: true });
  };
  const { refreshProfile, hasPermission } = useAuth();
  const canPurgeLogs = hasPermission('admin.logs.delete');
  const [savedSettings, setSavedSettings] = useState<SystemSettings | null>(null);
  const [settings, setSettings] = useState<SystemSettings | null>(null);
  const [retentionSelect, setRetentionSelect] = useState('0');
  const [customRetentionDays, setCustomRetentionDays] = useState('30');
  const [preview, setPreview] = useState<RetentionPreview | null>(null);
  const [savedPreview, setSavedPreview] = useState<RetentionPreview | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState('');
  const [previewDays, setPreviewDays] = useState<number | null>(null);
  const previewReqId = useRef(0);
  const savedDaysRef = useRef(0);
  const [confirmRetentionOpen, setConfirmRetentionOpen] = useState(false);
  const [runningRetention, setRunningRetention] = useState(false);
  const [retentionSummary, setRetentionSummary] = useState('');
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [savingPolicy, setSavingPolicy] = useState(false);
  const [savingRetention, setSavingRetention] = useState(false);
  const [savingMasking, setSavingMasking] = useState(false);

  // Manual purge of conversation bodies / request logs
  const [purgeMode, setPurgeMode] = useState<LogPurgeMode>('bodies');
  const [purgeFrom, setPurgeFrom] = useState('');
  const [purgeTo, setPurgeTo] = useState('');
  const [purgeReason, setPurgeReason] = useState('');
  const [purgePreview, setPurgePreview] = useState<LogPurgePreview | null>(null);
  const [purgePreviewLoading, setPurgePreviewLoading] = useState(false);
  const [purgePreviewError, setPurgePreviewError] = useState('');
  const [purgeConfirmOpen, setPurgeConfirmOpen] = useState(false);
  const [purging, setPurging] = useState(false);
  const [purgeError, setPurgeError] = useState('');
  const [purgeSummary, setPurgeSummary] = useState('');
  const purgeReqId = useRef(0);

  // Sample masking tester
  const [sampleText, setSampleText] = useState(
    'Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abc1234567890\nOPENAI_KEY=sk-proj-1234567890abcdefghij1234\npassword="MyPassword123!"\nemail=alice@example.com\nphone=010-1234-5678',
  );
  const [testResult, setTestResult] = useState<{
    masked_text: string;
    match_count: number;
    matched_rules: string[];
  } | null>(null);

  const customDaysNum = Number(customRetentionDays);
  const customRetentionValid =
    retentionSelect !== 'custom' ||
    (customRetentionDays.trim() !== '' && Number.isInteger(customDaysNum) && customDaysNum >= 1);
  const retentionInvalid = retentionSelect === 'custom' && !customRetentionValid;
  const effectiveRetentionDays = retentionInvalid
    ? savedSettings?.log_retention_days || 0
    : retentionSelect === 'custom'
      ? customDaysNum
      : Number(retentionSelect) || 0;

  const loadPreview = useCallback(async (days: number) => {
    const reqId = ++previewReqId.current;
    setPreviewLoading(true);
    setPreviewError('');
    setPreview(null);
    setPreviewDays(null);
    try {
      const p = await api.retentionPreview(days);
      if (reqId !== previewReqId.current) return;
      setPreview(p);
      setPreviewDays(days);
      if (days === savedDaysRef.current) setSavedPreview(p);
    } catch (err) {
      if (reqId !== previewReqId.current) return;
      setPreview(null);
      setPreviewDays(null);
      setPreviewError(err instanceof APIError ? err.message : 'Failed to load retention preview');
    } finally {
      if (reqId === previewReqId.current) setPreviewLoading(false);
    }
  }, []);

  useEffect(() => {
    api
      .adminSettings()
      .then((s) => {
        setSavedSettings(s);
        setSettings(s);
        const days = s.log_retention_days || 0;
        savedDaysRef.current = days;
        if ([0, 30, 90, 365].includes(days)) {
          setRetentionSelect(String(days));
        } else {
          setRetentionSelect('custom');
          setCustomRetentionDays(String(days));
        }
      })
      .catch((err) => setError(err instanceof APIError ? err.message : 'Failed to load settings'));
  }, []);

  const hasSettings = Boolean(settings);
  useEffect(() => {
    if (!hasSettings) return;
    loadPreview(effectiveRetentionDays);
  }, [effectiveRetentionDays, hasSettings, loadPreview]);

  const buildPurgeParams = useCallback(() => {
    const params = new URLSearchParams();
    params.set('mode', purgeMode);
    const from = localDayStartISO(purgeFrom);
    const to = localDayEndISO(purgeTo);
    if (from) params.set('from', from);
    if (to) params.set('to', to);
    return params;
  }, [purgeMode, purgeFrom, purgeTo]);

  const loadPurgePreview = useCallback(async () => {
    const reqId = ++purgeReqId.current;
    setPurgePreviewLoading(true);
    setPurgePreviewError('');
    setPurgePreview(null);
    try {
      const p = await api.purgeLogsPreview(buildPurgeParams());
      if (reqId !== purgeReqId.current) return;
      setPurgePreview(p);
    } catch (err) {
      if (reqId !== purgeReqId.current) return;
      setPurgePreview(null);
      setPurgePreviewError(err instanceof APIError ? err.message : 'Failed to load purge preview');
    } finally {
      if (reqId === purgeReqId.current) setPurgePreviewLoading(false);
    }
  }, [buildPurgeParams]);

  useEffect(() => {
    if (tab !== 'retention' || !canPurgeLogs) return;
    void loadPurgePreview();
  }, [tab, canPurgeLogs, loadPurgePreview]);

  const policyDirty = useMemo(() => {
    if (!savedSettings || !settings) return false;
    return (
      settings.log_force_enabled !== savedSettings.log_force_enabled ||
      settings.log_user_opt_in_allowed !== savedSettings.log_user_opt_in_allowed ||
      settings.log_self_view_allowed !== savedSettings.log_self_view_allowed ||
      settings.log_self_delete_allowed !== savedSettings.log_self_delete_allowed ||
      settings.log_self_usage_allowed !== savedSettings.log_self_usage_allowed
    );
  }, [savedSettings, settings]);

  const retentionDirty = useMemo(() => {
    if (!savedSettings) return false;
    return retentionInvalid || effectiveRetentionDays !== (savedSettings.log_retention_days || 0);
  }, [savedSettings, effectiveRetentionDays, retentionInvalid]);

  const maskingDirty = useMemo(() => {
    if (!savedSettings || !settings) return false;
    return (
      settings.masking_enabled !== savedSettings.masking_enabled ||
      JSON.stringify(settings.masking_presets) !== JSON.stringify(savedSettings.masking_presets) ||
      JSON.stringify(settings.masking_custom_rules || []) !==
        JSON.stringify(savedSettings.masking_custom_rules || [])
    );
  }, [savedSettings, settings]);

  const anyDirty = policyDirty || retentionDirty || maskingDirty;

  if (!settings || !savedSettings) {
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  const retentionUnsaved = retentionDirty;
  const savedRetentionDays = savedSettings.log_retention_days || 0;
  const retentionDaysLabel = (days: number) =>
    days > 0 ? t('logging.daysCount', { days }) : t('common.unlimited');
  const retentionShortening =
    retentionDirty &&
    !retentionInvalid &&
    effectiveRetentionDays > 0 &&
    (savedRetentionDays === 0 || effectiveRetentionDays < savedRetentionDays);
  const previewFresh =
    !previewLoading && !previewError && preview !== null && previewDays === effectiveRetentionDays;
  const previewTargetCount = previewFresh && preview ? preview.expired_bodies + preview.expired_states : 0;
  const canRunRetention = !retentionInvalid && previewFresh && previewTargetCount > 0 && !runningRetention;
  const deletionIncrease = Boolean(
    retentionShortening &&
      previewFresh &&
      preview &&
      savedPreview &&
      preview.expired_bodies > savedPreview.expired_bodies,
  );

  const renderShortenWarning = () => (
    <Alert variant="warning">
      <div className="space-y-2 text-xs">
        <div className="font-medium">{t('logging.retentionShortenTitle')}</div>
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
          <dt className="text-muted-foreground">{t('logging.retentionSavedLabel')}</dt>
          <dd className="font-medium text-foreground">{retentionDaysLabel(savedRetentionDays)}</dd>
          <dt className="text-muted-foreground">{t('logging.retentionNextLabel')}</dt>
          <dd className="font-medium text-foreground">{retentionDaysLabel(effectiveRetentionDays)}</dd>
          <dt className="text-muted-foreground">{t('logging.retentionTargetsLabel')}</dt>
          <dd className="font-medium text-foreground">
            {previewFresh && preview
              ? t('logging.previewExpiredBodies', { count: preview.expired_bodies })
              : t('common.loading')}
          </dd>
        </dl>
        {deletionIncrease && preview && savedPreview && (
          <div className="font-medium">
            {t('logging.retentionDeletionIncreaseWarning', {
              before: savedPreview.expired_bodies,
              after: preview.expired_bodies,
            })}
          </div>
        )}
      </div>
    </Alert>
  );

  const handleSavePolicy = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!policyDirty) return;
    setSavingPolicy(true);
    setError('');
    setNotice('');
    try {
      const updated = await api.updateAdminSettings({
        log_force_enabled: settings.log_force_enabled,
        log_user_opt_in_allowed: settings.log_user_opt_in_allowed,
        log_self_view_allowed: settings.log_self_view_allowed,
        log_self_delete_allowed: settings.log_self_delete_allowed,
        log_self_usage_allowed: settings.log_self_usage_allowed,
      });
      setSavedSettings(updated);
      setSettings((prev) =>
        prev
          ? {
              ...prev,
              log_force_enabled: updated.log_force_enabled,
              log_user_opt_in_allowed: updated.log_user_opt_in_allowed,
              log_self_view_allowed: updated.log_self_view_allowed,
              log_self_delete_allowed: updated.log_self_delete_allowed,
              log_self_usage_allowed: updated.log_self_usage_allowed,
            }
          : updated,
      );
      setNotice(t('logging.policySavedNotice'));
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save logging policy');
    } finally {
      setSavingPolicy(false);
    }
  };

  const handleSaveRetention = async (e: React.FormEvent) => {
    e.preventDefault();
    if (retentionInvalid) {
      setError(t('logging.retentionInvalidError'));
      return;
    }
    if (!retentionDirty) return;
    setSavingRetention(true);
    setError('');
    setNotice('');
    try {
      const updated = await api.updateAdminSettings({
        log_retention_days: effectiveRetentionDays,
      });
      setSavedSettings(updated);
      setSettings((prev) => (prev ? { ...prev, log_retention_days: updated.log_retention_days } : updated));
      savedDaysRef.current = updated.log_retention_days;
      if (previewFresh && preview && previewDays === updated.log_retention_days) {
        setSavedPreview(preview);
      } else {
        loadPreview(updated.log_retention_days);
      }
      setNotice(t('logging.retentionSavedNotice'));
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save retention settings');
    } finally {
      setSavingRetention(false);
    }
  };

  const handleSaveMasking = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!maskingDirty) return;
    setSavingMasking(true);
    setError('');
    setNotice('');
    try {
      const updated = await api.updateAdminSettings({
        masking_enabled: settings.masking_enabled,
        masking_presets: settings.masking_presets,
        masking_custom_rules: settings.masking_custom_rules,
      });
      setSavedSettings(updated);
      setSettings((prev) =>
        prev
          ? {
              ...prev,
              masking_enabled: updated.masking_enabled,
              masking_presets: updated.masking_presets,
              masking_custom_rules: updated.masking_custom_rules,
            }
          : updated,
      );
      setNotice(t('logging.maskingSavedNotice'));
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save masking settings');
    } finally {
      setSavingMasking(false);
    }
  };

  const handleConfirmRunRetention = async (saveFirst: boolean) => {
    if (retentionInvalid) {
      setError(t('logging.retentionInvalidError'));
      return;
    }
    if (!previewFresh || previewTargetCount === 0) {
      setError(
        previewError
          ? t('logging.retentionPreviewFailed', { error: previewError })
          : t('logging.retentionNoTargets'),
      );
      return;
    }
    setError('');
    setNotice('');
    setRetentionSummary('');
    setRunningRetention(true);
    try {
      if (saveFirst && retentionUnsaved) {
        const updated = await api.updateAdminSettings({
          log_retention_days: effectiveRetentionDays,
        });
        setSavedSettings(updated);
        setSettings((prev) => (prev ? { ...prev, log_retention_days: updated.log_retention_days } : updated));
        savedDaysRef.current = updated.log_retention_days;
        await refreshProfile();
      }
      const res = await api.runRetention();
      setConfirmRetentionOpen(false);
      setRetentionSummary(
        t('logging.retentionRunResult', {
          bodies: res.expired_bodies,
          states: res.expired_states,
        }),
      );
      await loadPreview(saveFirst ? effectiveRetentionDays : settings.log_retention_days);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Retention run failed');
    } finally {
      setRunningRetention(false);
    }
  };

  const purgePreviewReady = Boolean(purgePreview && !purgePreviewLoading && !purgePreviewError);
  const purgeTargetCount = purgePreviewReady && purgePreview
    ? purgeMode === 'logs'
      ? purgePreview.request_logs
      : purgePreview.bodies
    : 0;
  const canRunPurge = canPurgeLogs && !purging && purgePreviewReady && purgeTargetCount > 0;

  const handleConfirmPurge = async () => {
    if (!purgePreview || purgeTargetCount === 0) return;
    setPurging(true);
    setPurgeError('');
    setPurgeSummary('');
    try {
      const res = await api.purgeLogs({
        mode: purgeMode,
        from: localDayStartISO(purgeFrom),
        to: localDayEndISO(purgeTo),
        reason: purgeReason.trim() || undefined,
      });
      setPurgeConfirmOpen(false);
      setPurgeReason('');
      setPurgeSummary(
        t('logging.purgeRunResult', {
          logs: res.deleted_request_logs,
          bodies: res.deleted_bodies,
          states: res.deleted_response_states,
        }),
      );
      await loadPurgePreview();
    } catch (err) {
      setPurgeError(
        t('logging.purgeFailed', {
          error: err instanceof APIError ? err.message : 'unknown error',
        }),
      );
    } finally {
      setPurging(false);
    }
  };

  const handleTestMasking = async () => {
    setError('');
    try {
      const res = await api.testMasking({
        masking_presets: settings.masking_presets,
        masking_custom_rules: settings.masking_custom_rules,
        sample_text: sampleText,
      });
      setTestResult(res);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Masking test failed');
    }
  };

  const addCustomRule = () => {
    const next: MaskingRule = {
      id: `rule_${Date.now()}`,
      name: '',
      pattern: '',
      replacement: '[REDACTED]',
      enabled: true,
    };
    setSettings({
      ...settings,
      masking_custom_rules: [...(settings.masking_custom_rules || []), next],
    });
  };

  const updateCustomRule = (idx: number, patch: Partial<MaskingRule>) => {
    const next = [...(settings.masking_custom_rules || [])];
    next[idx] = { ...next[idx], ...patch };
    setSettings({ ...settings, masking_custom_rules: next });
  };

  const removeCustomRule = (idx: number) => {
    setSettings({
      ...settings,
      masking_custom_rules: (settings.masking_custom_rules || []).filter((_, i) => i !== idx),
    });
  };

  const tabs: Array<{ id: LoggingTab; label: string; dirty: boolean }> = [
    { id: 'policy', label: t('logging.tabPolicy'), dirty: policyDirty },
    { id: 'retention', label: t('logging.tabRetention'), dirty: retentionDirty },
    { id: 'masking', label: t('logging.tabMasking'), dirty: maskingDirty },
  ];

  const pageHeading =
    tab === 'retention' ? t('nav.retentionDelete') : tab === 'masking' ? t('nav.maskingPolicy') : t('logging.title');
  const loggingMode = settings.log_force_enabled
    ? 'force'
    : settings.log_user_opt_in_allowed
      ? 'optin'
      : 'none';

  return (
    <div className="space-y-6 max-w-4xl">
      <div>
        <h1 className="text-2xl font-bold">{pageHeading}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('logging.subtitle')}</p>
      </div>

      <div className="flex flex-wrap gap-2" role="tablist" aria-label={t('logging.title')}>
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
      {notice && <Alert variant="success">{notice}</Alert>}

      {tab === 'policy' && (
        <form onSubmit={handleSavePolicy} className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle>{t('logging.policyCardTitle')}</CardTitle>
              <CardDescription>{t('logging.policyCardDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="space-y-2">
                <Label className="text-xs font-semibold">{t('logging.modeTitle')}</Label>
                <div className="grid gap-2 sm:grid-cols-3">
                  {[
                    {
                      id: 'force' as const,
                      title: t('logging.policy1Title'),
                      desc: t('logging.policy1Desc'),
                    },
                    {
                      id: 'optin' as const,
                      title: t('logging.policy2Title'),
                      desc: t('logging.policy2Desc'),
                    },
                    {
                      id: 'none' as const,
                      title: t('logging.modeNoneTitle'),
                      desc: t('logging.modeNoneDesc'),
                    },
                  ].map((option) => (
                    <label
                      key={option.id}
                      className={`flex cursor-pointer items-start gap-2 rounded-md border p-3 transition-colors ${
                        loggingMode === option.id ? 'border-primary bg-primary/5' : 'hover:bg-muted/40'
                      }`}
                    >
                      <input
                        type="radio"
                        name="logging-mode"
                        className="mt-0.5"
                        checked={loggingMode === option.id}
                        onChange={() => {
                          if (option.id === 'force') {
                            setSettings({ ...settings, log_force_enabled: true });
                          } else if (option.id === 'optin') {
                            setSettings({ ...settings, log_force_enabled: false, log_user_opt_in_allowed: true });
                          } else {
                            setSettings({ ...settings, log_force_enabled: false, log_user_opt_in_allowed: false });
                          }
                        }}
                      />
                      <span>
                        <span className="block text-xs font-medium">{option.title}</span>
                        <span className="block text-[11px] text-muted-foreground leading-snug">{option.desc}</span>
                      </span>
                    </label>
                  ))}
                </div>
                {settings.log_force_enabled && settings.log_user_opt_in_allowed && (
                  <p className="text-[11px] text-muted-foreground">{t('logging.optInIgnoredByForce')}</p>
                )}
              </div>

              <div className="space-y-3 border-t pt-3">
                {[
                  {
                    key: 'log_self_view_allowed' as const,
                    title: t('logging.policy4Title'),
                    desc: t('logging.policy4Desc'),
                  },
                  {
                    key: 'log_self_delete_allowed' as const,
                    title: t('logging.policy5Title'),
                    desc: t('logging.policy5Desc'),
                  },
                  {
                    key: 'log_self_usage_allowed' as const,
                    title: t('logging.policy6Title'),
                    desc: t('logging.policy6Desc'),
                  },
                ].map((item) => (
                  <div key={item.key} className="flex items-center justify-between gap-4 border rounded-md p-3">
                    <div>
                      <Label>{item.title}</Label>
                      <div className="text-xs text-muted-foreground mt-0.5">{item.desc}</div>
                    </div>
                    <Switch
                      checked={settings[item.key]}
                      onCheckedChange={(v) => setSettings({ ...settings, [item.key]: v })}
                    />
                  </div>
                ))}
              </div>
            </CardContent>
          </Card>
          <div className="flex justify-end">
            <Button type="submit" disabled={!policyDirty || savingPolicy}>
              {savingPolicy ? t('common.loading') : t('logging.savePolicy')}
            </Button>
          </div>
        </form>
      )}

      {tab === 'retention' && (
        <div className="space-y-4">
          <form onSubmit={handleSaveRetention} className="space-y-4">
            <Card>
              <CardHeader>
                <CardTitle>{t('logging.retentionTitle')}</CardTitle>
                <CardDescription>{t('logging.retentionDesc')}</CardDescription>
              </CardHeader>
              <CardContent className="space-y-4">
                <div className="flex flex-wrap items-end gap-3">
                  <div className="w-56">
                    <Label>{t('logging.retentionPeriod')}</Label>
                    <Select value={retentionSelect} onChange={(e) => setRetentionSelect(e.target.value)}>
                      <option value="0">{t('common.unlimited')}</option>
                      <option value="30">{t('logging.daysCount', { days: 30 })}</option>
                      <option value="90">{t('logging.daysCount', { days: 90 })}</option>
                      <option value="365">{t('logging.daysCount', { days: 365 })}</option>
                      <option value="custom">{t('logging.customDays')}</option>
                    </Select>
                  </div>
                  {retentionSelect === 'custom' && (
                    <div className="w-40 space-y-1">
                      <Label htmlFor="logging-custom-days">{t('logging.daysInput')}</Label>
                      <Input
                        id="logging-custom-days"
                        type="number"
                        min="1"
                        step="1"
                        value={customRetentionDays}
                        aria-invalid={retentionInvalid}
                        onChange={(e) => setCustomRetentionDays(e.target.value)}
                      />
                      {retentionInvalid && (
                        <p className="text-xs text-destructive">{t('logging.retentionInvalidError')}</p>
                      )}
                    </div>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-2 rounded-md border bg-muted/40 px-3 py-2 text-xs">
                  <span className="font-medium text-foreground">{t('logging.retentionPreviewLabel')}</span>
                  {previewError ? (
                    <span className="text-destructive">
                      {t('logging.retentionPreviewFailed', { error: previewError })}
                    </span>
                  ) : previewFresh && preview ? (
                    <>
                      <Badge variant="outline">
                        {t('logging.previewActiveBodies', { count: preview.active_bodies })}
                      </Badge>
                      <Badge variant={preview.expired_bodies > 0 ? 'warning' : 'secondary'}>
                        {t('logging.previewExpiredBodies', { count: preview.expired_bodies })}
                      </Badge>
                      <Badge variant="secondary">
                        {t('logging.previewExpiredStates', { count: preview.expired_states })}
                      </Badge>
                    </>
                  ) : (
                    <span className="text-muted-foreground">{t('common.loading')}</span>
                  )}
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="h-6 px-2 text-xs ml-auto"
                    disabled={previewLoading || retentionInvalid}
                    onClick={() => loadPreview(effectiveRetentionDays)}
                  >
                    <RefreshCw className="h-3 w-3" />
                    {t('common.refresh')}
                  </Button>
                </div>
                {previewError && (
                  <Alert variant="destructive">
                    {t('logging.retentionPreviewFailed', { error: previewError })}
                  </Alert>
                )}

                {retentionUnsaved && (
                  <p className="text-xs text-amber-600 dark:text-amber-400">
                    {t('logging.retentionUnsavedHint', {
                      saved:
                        savedSettings.log_retention_days > 0
                          ? t('logging.daysCount', { days: savedSettings.log_retention_days })
                          : t('common.unlimited'),
                    })}
                  </p>
                )}

                {retentionShortening && renderShortenWarning()}

                {retentionSummary && <Alert variant="success">{retentionSummary}</Alert>}
              </CardContent>
            </Card>
            <div className="flex justify-end">
              <Button type="submit" disabled={!retentionDirty || savingRetention || retentionInvalid}>
                {savingRetention ? t('common.loading') : t('logging.saveRetention')}
              </Button>
            </div>
          </form>

          <Card className="border-destructive/50">
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-destructive">
                <AlertTriangle className="h-4 w-4" />
                {t('logging.dangerZoneTitle')}
              </CardTitle>
              <CardDescription>{t('logging.dangerZoneDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-3 rounded-md border border-destructive/30 bg-destructive/5 p-3">
                <div className="text-xs space-y-1">
                  <div className="font-medium text-foreground">{t('logging.runRetentionNow')}</div>
                  <div className="text-muted-foreground">
                    {previewError
                      ? t('logging.retentionPreviewFailed', { error: previewError })
                      : previewFresh && preview
                        ? previewTargetCount > 0
                          ? t('logging.dangerZoneTargets', {
                              bodies: preview.expired_bodies,
                              states: preview.expired_states,
                            })
                          : t('logging.retentionNoTargets')
                        : t('common.loading')}
                  </div>
                </div>
                <Button
                  type="button"
                  variant="destructive"
                  size="sm"
                  disabled={!canRunRetention}
                  onClick={() => {
                    if (!canRunRetention) return;
                    loadPreview(effectiveRetentionDays);
                    setConfirmRetentionOpen(true);
                  }}
                >
                  <Play className="h-3.5 w-3.5" />
                  {t('logging.runRetentionNow')}
                </Button>
              </div>
            </CardContent>
          </Card>

          {canPurgeLogs && (
            <Card className="border-destructive/50">
              <CardHeader>
                <CardTitle className="flex items-center gap-2 text-destructive">
                  <Trash2 className="h-4 w-4" />
                  {t('logging.purgeTitle')}
                </CardTitle>
                <CardDescription>{t('logging.purgeDesc')}</CardDescription>
              </CardHeader>
              <CardContent className="space-y-4">
                <div className="grid gap-3 sm:grid-cols-2">
                  <div className="sm:col-span-2">
                    <Label>{t('logging.purgeModeLabel')}</Label>
                    <Select
                      value={purgeMode}
                      onChange={(e) => {
                        setPurgeMode(e.target.value as LogPurgeMode);
                        setPurgeSummary('');
                        setPurgeError('');
                      }}
                    >
                      <option value="bodies">{t('logging.purgeModeBodies')}</option>
                      <option value="logs">{t('logging.purgeModeLogs')}</option>
                    </Select>
                  </div>
                  <div>
                    <Label htmlFor="purge-from">{t('logging.purgeFromLabel')}</Label>
                    <Input
                      id="purge-from"
                      type="date"
                      value={purgeFrom}
                      onChange={(e) => {
                        setPurgeFrom(e.target.value);
                        setPurgeSummary('');
                        setPurgeError('');
                      }}
                    />
                  </div>
                  <div>
                    <Label htmlFor="purge-to">{t('logging.purgeToLabel')}</Label>
                    <Input
                      id="purge-to"
                      type="date"
                      value={purgeTo}
                      onChange={(e) => {
                        setPurgeTo(e.target.value);
                        setPurgeSummary('');
                        setPurgeError('');
                      }}
                    />
                  </div>
                </div>
                <p className="text-xs text-muted-foreground">{t('logging.purgeDateHint')}</p>

                <Alert variant="warning">
                  {purgeMode === 'logs'
                    ? t('logging.purgeLogsModeWarning')
                    : t('logging.purgeBodiesModeWarning')}
                </Alert>

                <div className="flex flex-wrap items-center gap-2 rounded-md border bg-muted/40 px-3 py-2 text-xs">
                  <span className="font-medium text-foreground">{t('logging.purgePreviewLabel')}</span>
                  {purgePreviewError ? (
                    <span className="text-destructive">
                      {t('logging.purgePreviewFailed', { error: purgePreviewError })}
                    </span>
                  ) : purgePreviewReady && purgePreview ? (
                    <>
                      <Badge variant={purgeMode === 'logs' && purgePreview.request_logs > 0 ? 'warning' : 'outline'}>
                        {t('logging.purgePreviewLogs', { count: purgePreview.request_logs })}
                      </Badge>
                      <Badge variant={purgePreview.bodies > 0 ? 'warning' : 'secondary'}>
                        {t('logging.purgePreviewBodies', { count: purgePreview.bodies })}
                      </Badge>
                      <Badge variant="secondary">
                        {t('logging.purgePreviewStates', { count: purgePreview.response_states })}
                      </Badge>
                      {purgeTargetCount === 0 && (
                        <span className="text-muted-foreground">{t('logging.purgeNoTargets')}</span>
                      )}
                    </>
                  ) : (
                    <span className="text-muted-foreground">{t('common.loading')}</span>
                  )}
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="h-6 px-2 text-xs ml-auto"
                    disabled={purgePreviewLoading}
                    onClick={() => void loadPurgePreview()}
                  >
                    <RefreshCw className="h-3 w-3" />
                    {t('common.refresh')}
                  </Button>
                </div>

                {purgeSummary && <Alert variant="success">{purgeSummary}</Alert>}
                {purgeError && !purgeConfirmOpen && <Alert variant="destructive">{purgeError}</Alert>}

                <div className="flex justify-end">
                  <Button
                    type="button"
                    variant="destructive"
                    disabled={!canRunPurge}
                    onClick={() => {
                      setPurgeError('');
                      setPurgeConfirmOpen(true);
                    }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    {t('logging.purgeOpenButton')}
                  </Button>
                </div>
              </CardContent>
            </Card>
          )}
        </div>
      )}

      {tab === 'masking' && (
        <form onSubmit={handleSaveMasking} className="space-y-4">
          <Card>
            <CardHeader>
              <div className="flex items-center justify-between gap-4">
                <div>
                  <CardTitle>{t('logging.maskingTitle')}</CardTitle>
                  <CardDescription>{t('logging.maskingDesc')}</CardDescription>
                </div>
                <Switch
                  checked={settings.masking_enabled}
                  onCheckedChange={(v) => setSettings({ ...settings, masking_enabled: v })}
                />
              </div>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="grid gap-2 sm:grid-cols-2">
                {PRESET_KEYS.map((pk) => (
                  <div key={pk} className="flex items-center justify-between gap-2 border rounded-md p-2.5 text-sm">
                    <Label className="text-xs font-medium">{t(`logging.preset_${pk}`)}</Label>
                    <Switch
                      checked={settings.masking_presets[pk]}
                      onCheckedChange={(v) =>
                        setSettings({
                          ...settings,
                          masking_presets: { ...settings.masking_presets, [pk]: v },
                        })
                      }
                    />
                  </div>
                ))}
              </div>

              <div className="space-y-2 border-t pt-4">
                <div className="flex items-center justify-between">
                  <Label>{t('logging.customRulesTitle')}</Label>
                  <Button type="button" variant="outline" size="sm" onClick={addCustomRule}>
                    <Plus className="h-3.5 w-3.5" />
                    {t('logging.addCustomRule')}
                  </Button>
                </div>
                {(settings.masking_custom_rules || []).map((rule, idx) => (
                  <div
                    key={rule.id || idx}
                    className="grid grid-cols-1 sm:grid-cols-12 gap-2 items-center border rounded p-2"
                  >
                    <Input
                      className="sm:col-span-3 text-xs"
                      placeholder={t('common.name')}
                      value={rule.name}
                      onChange={(e) => updateCustomRule(idx, { name: e.target.value })}
                    />
                    <Input
                      className="sm:col-span-4 font-mono text-xs"
                      placeholder="CORP-[0-9]{6}"
                      value={rule.pattern}
                      onChange={(e) => updateCustomRule(idx, { pattern: e.target.value })}
                    />
                    <Input
                      className="sm:col-span-3 font-mono text-xs"
                      placeholder="[REDACTED]"
                      value={rule.replacement}
                      onChange={(e) => updateCustomRule(idx, { replacement: e.target.value })}
                    />
                    <div className="sm:col-span-2 flex items-center justify-end gap-1.5">
                      <Switch
                        checked={rule.enabled}
                        onCheckedChange={(v) => updateCustomRule(idx, { enabled: v })}
                      />
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon"
                        aria-label={t('common.delete')}
                        title={t('common.delete')}
                        onClick={() => removeCustomRule(idx)}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </div>
                  </div>
                ))}
              </div>

              <div className="space-y-2 border-t pt-4">
                <Label>{t('logging.testerTitle')}</Label>
                <textarea
                  className="w-full min-h-[96px] rounded-md border border-input bg-background px-3 py-2 text-xs font-mono"
                  value={sampleText}
                  onChange={(e) => setSampleText(e.target.value)}
                />
                <Button type="button" variant="outline" size="sm" onClick={handleTestMasking}>
                  {t('logging.runMaskingTest')}
                </Button>
                {testResult && (
                  <div className="rounded-md border bg-muted/40 p-3 space-y-2">
                    <div className="flex flex-wrap items-center gap-2 text-xs">
                      <Badge variant="secondary">
                        {t('logging.matchCount', { count: testResult.match_count })}
                      </Badge>
                      {(testResult.matched_rules || []).map((rn) => (
                        <Badge key={rn} variant="outline">
                          {rn}
                        </Badge>
                      ))}
                    </div>
                    <pre className="text-xs font-mono whitespace-pre-wrap break-all">{testResult.masked_text}</pre>
                  </div>
                )}
              </div>
            </CardContent>
          </Card>
          <div className="flex justify-end">
            <Button type="submit" disabled={!maskingDirty || savingMasking}>
              {savingMasking ? t('common.loading') : t('logging.saveMasking')}
            </Button>
          </div>
        </form>
      )}

      <UnsavedChangesDialog when={anyDirty} />

      <Dialog open={confirmRetentionOpen} onOpenChange={setConfirmRetentionOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <AlertTriangle className="h-5 w-5 text-amber-500" />
              {t('logging.retentionConfirmTitle')}
            </DialogTitle>
          </DialogHeader>
          <div className="space-y-3 text-sm">
            <p className="text-muted-foreground">{t('logging.retentionConfirmDesc')}</p>

            <div className="rounded-md border bg-muted/40 p-3 space-y-1.5 text-xs">
              <div>
                {t('logging.retentionPeriod')}:{' '}
                <strong className="text-foreground">
                  {effectiveRetentionDays > 0
                    ? t('logging.daysCount', { days: effectiveRetentionDays })
                    : t('common.unlimited')}
                </strong>
              </div>
              <div>
                {t('logging.confirmTargetBodies')}:{' '}
                <strong className="text-foreground">
                  {previewFresh && preview ? preview.expired_bodies : '…'}
                </strong>
              </div>
              <div>
                {t('logging.confirmTargetStates')}:{' '}
                <strong className="text-foreground">
                  {previewFresh && preview ? preview.expired_states : '…'}
                </strong>
              </div>
            </div>

            {previewError && (
              <Alert variant="destructive">
                {t('logging.retentionPreviewFailed', { error: previewError })}
              </Alert>
            )}
            {!previewError && (!previewFresh || previewLoading) && (
              <p className="text-xs text-muted-foreground">{t('common.loading')}</p>
            )}
            {!previewError && previewFresh && previewTargetCount === 0 && (
              <Alert variant="warning">{t('logging.retentionNoTargets')}</Alert>
            )}

            {retentionUnsaved && (
              <Alert variant="warning">{t('logging.retentionConfirmUnsavedWarning')}</Alert>
            )}
            {retentionShortening && renderShortenWarning()}

            <div className="flex flex-wrap justify-end gap-2 pt-2">
              <Button type="button" variant="outline" onClick={() => setConfirmRetentionOpen(false)}>
                {t('common.cancel')}
              </Button>
              {retentionUnsaved ? (
                <Button
                  type="button"
                  variant="destructive"
                  disabled={!canRunRetention}
                  onClick={() => handleConfirmRunRetention(true)}
                >
                  {runningRetention ? t('common.loading') : t('logging.saveAndRunRetention')}
                </Button>
              ) : (
                <Button
                  type="button"
                  variant="destructive"
                  disabled={!canRunRetention}
                  onClick={() => handleConfirmRunRetention(false)}
                >
                  {runningRetention ? t('common.loading') : t('logging.confirmRunRetention')}
                </Button>
              )}
            </div>
          </div>
        </DialogContent>
      </Dialog>

      <Dialog open={purgeConfirmOpen} onOpenChange={setPurgeConfirmOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <AlertTriangle className="h-5 w-5 text-destructive" />
              {t('logging.purgeConfirmTitle')}
            </DialogTitle>
          </DialogHeader>
          <div className="space-y-3 text-sm">
            <p className="text-muted-foreground">
              {purgeMode === 'logs'
                ? t('logging.purgeLogsModeWarning')
                : t('logging.purgeBodiesModeWarning')}
            </p>

            <div className="rounded-md border bg-muted/40 p-3 space-y-1.5 text-xs">
              <div>
                {t('logging.purgeModeLabel')}:{' '}
                <strong className="text-foreground">
                  {purgeMode === 'logs' ? t('logging.purgeModeLogs') : t('logging.purgeModeBodies')}
                </strong>
              </div>
              <div>
                {t('logging.purgeConfirmRange')}:{' '}
                <strong className="text-foreground">
                  {purgeFrom || purgeTo
                    ? `${purgeFrom || '…'} ~ ${purgeTo || '…'}`
                    : t('logging.purgeConfirmAllRange')}
                </strong>
              </div>
              <div>
                {purgePreview && purgeMode === 'logs'
                  ? t('logging.purgeDeleteModeTargets', {
                      logs: purgePreview.request_logs,
                      bodies: purgePreview.bodies,
                    })
                  : t('logging.purgeBodyModeTargets', { bodies: purgePreview?.bodies ?? 0 })}
              </div>
              {purgePreview && purgePreview.response_states > 0 && (
                <div>
                  {t('logging.purgePreviewStates', { count: purgePreview.response_states })}
                </div>
              )}
            </div>

            <div className="space-y-1">
              <Label htmlFor="purge-reason">{t('logging.purgeReasonLabel')}</Label>
              <Input
                id="purge-reason"
                value={purgeReason}
                onChange={(e) => setPurgeReason(e.target.value)}
                placeholder={t('logging.purgeReasonPlaceholder')}
              />
            </div>

            {purgeError && <Alert variant="destructive">{purgeError}</Alert>}

            <div className="flex flex-wrap justify-end gap-2 pt-2">
              <Button
                type="button"
                variant="outline"
                onClick={() => setPurgeConfirmOpen(false)}
                disabled={purging}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="button"
                variant="destructive"
                disabled={!canRunPurge}
                onClick={() => void handleConfirmPurge()}
              >
                {purging ? t('common.loading') : t('logging.purgeConfirmButton')}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
