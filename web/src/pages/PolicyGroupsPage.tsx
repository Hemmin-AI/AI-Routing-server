import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Pencil, Plus, Sparkles, Trash2 } from 'lucide-react';
import {
  api,
  APIError,
  type PolicyGroup,
  type PolicyGroupTemplate,
  type SystemSettings,
  type VirtualModel,
} from '@/lib/api';
import { formatCost, nanoUSDToUSD, usdToNanoUSD } from '@/lib/currency';
import { useAuth } from '@/context/AuthContext';
import { formatTokens } from '@/lib/utils';
import { formatPermissionLabel, formatResetCycleLabel } from '@/lib/labels';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { UnsavedChangesDialog } from '@/components/UnsavedChangesDialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { EmptyState } from '@/components/EmptyState';

const ALL_PERMISSIONS = [
  'self.keys',
  'self.usage',
  'self.byok',
  'self.playground',
  'admin.settings',
  'admin.update',
  'admin.providers',
  'admin.models',
  'admin.users',
  'admin.groups',
  'admin.billing',
  'admin.logs.metadata',
  'admin.logs.body',
  'admin.logs.scoped.metadata',
  'admin.logs.scoped.body',
  'admin.logs.delete',
  'admin.logs.export',
];

type TriState = 'inherit' | 'true' | 'false';
type GroupStep = 0 | 1 | 2 | 3 | 4;
type QuotaPreset = 'unlimited' | 'limits' | 'none';

function toTri(v: boolean | null | undefined): TriState {
  if (v === true) return 'true';
  if (v === false) return 'false';
  return 'inherit';
}

function fromTri(v: TriState): boolean | null {
  if (v === 'true') return true;
  if (v === 'false') return false;
  return null;
}

function quotaPresetOf(mode: string, limit: number): QuotaPreset {
  if (mode === 'unlimited') return 'unlimited';
  if (limit === 0) return 'none';
  return 'limits';
}

export function PolicyGroupsPage() {
  const { t } = useTranslation();
  const { display, hasPermission } = useAuth();
  const canReadSettings = hasPermission('admin.settings');
  const [groups, setGroups] = useState<PolicyGroup[]>([]);
  const [templates, setTemplates] = useState<PolicyGroupTemplate[]>([]);
  const [models, setModels] = useState<VirtualModel[]>([]);
  const [systemSettings, setSystemSettings] = useState<SystemSettings | null>(null);
  const [error, setError] = useState('');

  const [open, setOpen] = useState(false);
  const [step, setStep] = useState<GroupStep>(0);
  const [editing, setEditing] = useState<PolicyGroup | null>(null);
  const [slug, setSlug] = useState('');
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [quotaPreset, setQuotaPreset] = useState<QuotaPreset>('none');
  const [quotaMode, setQuotaMode] = useState<'tokens' | 'usd'>('tokens');
  const [quotaTokensInput, setQuotaTokensInput] = useState('1000');
  const [quotaUsdInput, setQuotaUsdInput] = useState('10');
  const [resetCycle, setResetCycle] = useState<'daily' | 'monthly_day' | 'signup_interval' | 'never'>('monthly_day');
  const [resetDayInput, setResetDayInput] = useState('1');
  const [resetIntervalInput, setResetIntervalInput] = useState('30');
  const [rpmUnlimited, setRpmUnlimited] = useState(true);
  const [rpmInput, setRpmInput] = useState('60');
  const [allowAllModels, setAllowAllModels] = useState(true);
  const [allowedModelIDs, setAllowedModelIDs] = useState<string[]>([]);
  const [permissions, setPermissions] = useState<string[]>(['self.keys', 'self.usage', 'self.byok', 'self.playground']);
  const [logViewGroupIDs, setLogViewGroupIDs] = useState<string[]>([]);
  const [logForceOv, setLogForceOv] = useState<TriState>('inherit');
  const [logUserChoiceOv, setLogUserChoiceOv] = useState<TriState>('inherit');
  const [logSelfViewOv, setLogSelfViewOv] = useState<TriState>('inherit');
  const [logSelfDeleteOv, setLogSelfDeleteOv] = useState<TriState>('inherit');
  const [logSelfUsageOv, setLogSelfUsageOv] = useState<TriState>('inherit');
  const [baselineSnapshot, setBaselineSnapshot] = useState('');
  const [confirmDiscardOpen, setConfirmDiscardOpen] = useState(false);

  const quotaInput = quotaMode === 'usd' ? quotaUsdInput : quotaTokensInput;
  const updateQuotaInput = (v: string) => {
    if (quotaMode === 'usd') setQuotaUsdInput(v);
    else setQuotaTokensInput(v);
  };

  const load = useCallback(async () => {
    try {
      const [gRes, mRes, tRes] = await Promise.all([
        api.adminPolicyGroups(),
        api.adminVirtualModels(),
        api.adminPolicyGroupTemplates().catch(() => ({ templates: [] })),
      ]);
      setGroups(gRes.policy_groups);
      setModels(mRes.virtual_models);
      setTemplates(tRes.templates);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to load policy groups');
    }
    if (canReadSettings) {
      api
        .adminSettings()
        .then(setSystemSettings)
        .catch(() => setSystemSettings(null));
    }
  }, [canReadSettings]);

  useEffect(() => {
    load();
  }, [load]);

  const initOverrideStates = () => {
    setLogForceOv('inherit');
    setLogUserChoiceOv('inherit');
    setLogSelfViewOv('inherit');
    setLogSelfDeleteOv('inherit');
    setLogSelfUsageOv('inherit');
  };

  const openNew = () => {
    setEditing(null);
    setStep(0);
    setSlug('');
    setName('');
    setDescription('');
    setQuotaPreset('none');
    setQuotaMode('tokens');
    setQuotaTokensInput('1000');
    setQuotaUsdInput('10');
    setResetCycle('monthly_day');
    setResetDayInput('1');
    setResetIntervalInput('30');
    setRpmUnlimited(true);
    setRpmInput('60');
    setAllowAllModels(true);
    setAllowedModelIDs([]);
    setPermissions(['self.keys', 'self.usage', 'self.byok', 'self.playground']);
    setLogViewGroupIDs([]);
    initOverrideStates();
    setOpen(true);
  };

  const applyTemplate = (tpl: PolicyGroupTemplate) => {
    setEditing(null);
    setSlug(tpl.slug);
    setName(tpl.name);
    setDescription(tpl.description);
    const preset = quotaPresetOf(tpl.quota_mode, tpl.quota_limit);
    setQuotaPreset(preset);
    setQuotaMode(tpl.quota_mode === 'usd' ? 'usd' : 'tokens');
    if (tpl.quota_mode === 'usd') {
      setQuotaUsdInput(String(nanoUSDToUSD(tpl.quota_limit)));
      setQuotaTokensInput('1000');
    } else {
      setQuotaTokensInput(String(tpl.quota_limit));
      setQuotaUsdInput('10');
    }
    setResetCycle(tpl.reset_cycle);
    setResetDayInput('1');
    setResetIntervalInput('30');
    setRpmUnlimited(true);
    setRpmInput('60');
    setAllowAllModels(true);
    setAllowedModelIDs([]);
    setPermissions(tpl.permissions);
    setLogViewGroupIDs([]);
    initOverrideStates();
  };

  const openEdit = (g: PolicyGroup) => {
    setEditing(g);
    setStep(0);
    setSlug(g.slug);
    setName(g.name);
    setDescription(g.description);
    setQuotaPreset(quotaPresetOf(g.quota_mode, g.quota_limit));
    setQuotaMode(g.quota_mode === 'usd' ? 'usd' : 'tokens');
    if (g.quota_mode === 'usd') {
      setQuotaUsdInput(String(nanoUSDToUSD(g.quota_limit)));
      setQuotaTokensInput('1000');
    } else {
      setQuotaTokensInput(String(g.quota_limit));
      setQuotaUsdInput('10');
    }
    setResetCycle(g.reset_cycle);
    setResetDayInput(String(g.reset_day));
    setResetIntervalInput(String(g.reset_interval_days));
    setRpmUnlimited(g.rpm_limit === 0);
    setRpmInput(String(g.rpm_limit > 0 ? g.rpm_limit : 60));
    setAllowAllModels(g.allow_all_models);
    setAllowedModelIDs(g.allowed_model_ids || []);
    setPermissions(g.permissions || []);
    setLogViewGroupIDs(g.log_view_group_ids || []);
    setLogForceOv(toTri(g.log_force_override));
    setLogUserChoiceOv(toTri(g.log_user_choice_override));
    setLogSelfViewOv(toTri(g.log_self_view_override));
    setLogSelfDeleteOv(toTri(g.log_self_delete_override));
    setLogSelfUsageOv(toTri(g.log_self_usage_override));
    setOpen(true);
  };

  const quotaNum = Number(quotaInput);
  const usdFormatValid = /^\d+(\.\d{1,2})?$/.test(quotaInput.trim());
  const quotaInvalid =
    quotaPreset === 'limits' &&
    (!quotaInput.trim() ||
      !Number.isFinite(quotaNum) ||
      (quotaMode === 'tokens'
        ? !Number.isInteger(quotaNum) || quotaNum < 1
        : !usdFormatValid || quotaNum < 0.01));
  const rpmNum = Number(rpmInput);
  const rpmInvalid =
    !rpmUnlimited &&
    (!rpmInput.trim() || !Number.isFinite(rpmNum) || rpmNum < 1 || !Number.isInteger(rpmNum));
  const resetDayNum = Number(resetDayInput);
  const resetDayInvalid =
    resetCycle === 'monthly_day' &&
    (resetDayInput.trim() === '' ||
      !Number.isFinite(resetDayNum) ||
      !Number.isInteger(resetDayNum) ||
      resetDayNum < 1 ||
      resetDayNum > 31);
  const resetIntervalNum = Number(resetIntervalInput);
  const resetIntervalInvalid =
    resetCycle === 'signup_interval' &&
    (resetIntervalInput.trim() === '' ||
      !Number.isFinite(resetIntervalNum) ||
      !Number.isInteger(resetIntervalNum) ||
      resetIntervalNum < 1);

  const formSnapshot = useMemo(
    () =>
      JSON.stringify({
        slug,
        name,
        description,
        quotaPreset,
        quotaMode,
        quotaTokensInput,
        quotaUsdInput,
        resetCycle,
        resetDayInput,
        resetIntervalInput,
        rpmUnlimited,
        rpmInput,
        allowAllModels,
        allowedModelIDs,
        permissions,
        logViewGroupIDs,
        logForceOv,
        logUserChoiceOv,
        logSelfViewOv,
        logSelfDeleteOv,
        logSelfUsageOv,
      }),
    [
      slug,
      name,
      description,
      quotaPreset,
      quotaMode,
      quotaTokensInput,
      quotaUsdInput,
      resetCycle,
      resetDayInput,
      resetIntervalInput,
      rpmUnlimited,
      rpmInput,
      allowAllModels,
      allowedModelIDs,
      permissions,
      logViewGroupIDs,
      logForceOv,
      logUserChoiceOv,
      logSelfViewOv,
      logSelfDeleteOv,
      logSelfUsageOv,
    ],
  );

  useEffect(() => {
    if (open) {
      setBaselineSnapshot(formSnapshot);
      setConfirmDiscardOpen(false);
    } else {
      setBaselineSnapshot('');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const modalDirty = open && baselineSnapshot !== '' && formSnapshot !== baselineSnapshot;

  const requestClose = () => {
    if (modalDirty) setConfirmDiscardOpen(true);
    else setOpen(false);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    if (!name.trim() || (!editing && !slug.trim())) {
      setStep(0);
      setError(t('groups.basicRequiredError'));
      return;
    }

    if (quotaInvalid) {
      setStep(1);
      setError(t('groups.quotaInvalidError'));
      return;
    }
    if (rpmInvalid) {
      setStep(1);
      setError(t('groups.rpmInvalidError'));
      return;
    }
    if (resetDayInvalid) {
      setStep(1);
      setError(t('groups.resetDayInvalidError'));
      return;
    }
    if (resetIntervalInvalid) {
      setStep(1);
      setError(t('groups.resetIntervalInvalidError'));
      return;
    }
    const num = Number(quotaInput) || 0;
    // Preserve the existing unit even when the limit is zero (e.g. USD group with quota_limit 0).
    const effectiveMode = quotaPreset === 'unlimited' ? 'unlimited' : quotaMode;
    const quotaLimit =
      quotaPreset === 'unlimited' || quotaPreset === 'none'
        ? 0
        : quotaMode === 'usd'
          ? Math.max(0, usdToNanoUSD(num))
          : Math.max(0, Math.round(num));

    const payload = {
      slug,
      name,
      description,
      quota_mode: effectiveMode,
      quota_limit: quotaLimit,
      reset_cycle: resetCycle,
      reset_day: resetDayInvalid ? 1 : resetDayNum || 1,
      reset_interval_days: resetIntervalInvalid ? 30 : resetIntervalNum || 30,
      rpm_limit: rpmUnlimited ? 0 : Math.round(rpmNum),
      tpm_limit: 0,
      allow_all_models: allowAllModels,
      allowed_model_ids: allowAllModels ? [] : allowedModelIDs,
      permissions,
      log_view_group_ids: logViewGroupIDs,
      log_force_override: fromTri(logForceOv),
      log_user_choice_override: fromTri(logUserChoiceOv),
      log_self_view_override: fromTri(logSelfViewOv),
      log_self_delete_override: fromTri(logSelfDeleteOv),
      log_self_usage_override: fromTri(logSelfUsageOv),
    };
    try {
      if (editing) {
        await api.updatePolicyGroup(editing.id, payload);
      } else {
        await api.createPolicyGroup(payload);
      }
      setOpen(false);
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save policy group');
    }
  };

  const togglePerm = (p: string) => {
    setPermissions((prev) => (prev.includes(p) ? prev.filter((x) => x !== p) : [...prev, p]));
  };

  const toggleModel = (id: string) => {
    setAllowedModelIDs((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const toggleScopeGroup = (id: string) => {
    setLogViewGroupIDs((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const hasScopedLogPerm =
    permissions.includes('admin.logs.scoped.metadata') || permissions.includes('admin.logs.scoped.body');
  const byokPermissionEnabled = permissions.includes('self.byok');
  const byokGloballyDisabled = Boolean(systemSettings && !systemSettings.byok_enabled);

  const chooseQuotaPreset = (preset: QuotaPreset) => {
    setQuotaPreset(preset);
    if (preset === 'limits') {
      const cur = Number(quotaInput);
      const valid =
        quotaInput.trim() !== '' &&
        Number.isFinite(cur) &&
        (quotaMode === 'tokens'
          ? Number.isInteger(cur) && cur >= 1
          : /^\d+(\.\d{1,2})?$/.test(quotaInput.trim()) && cur >= 0.01);
      if (!valid) updateQuotaInput(quotaMode === 'usd' ? '10' : '1000');
    }
  };

  const changeQuotaMode = (next: 'tokens' | 'usd') => {
    setQuotaMode(next);
  };

  const stepLabels: Array<{ idx: GroupStep; label: string }> = [
    { idx: 0, label: t('groups.stepBasic') },
    { idx: 1, label: t('groups.stepQuota') },
    { idx: 2, label: t('groups.stepModels') },
    { idx: 3, label: t('groups.stepLogging') },
    { idx: 4, label: t('groups.stepPerms') },
  ];

  const loggingOverrides: Array<{
    key: string;
    label: string;
    val: TriState;
    set: (v: TriState) => void;
    sysVal?: boolean;
  }> = [
    { key: 'force', label: t('logging.policy1Title'), val: logForceOv, set: setLogForceOv, sysVal: systemSettings?.log_force_enabled },
    { key: 'choice', label: t('logging.policy2Title'), val: logUserChoiceOv, set: setLogUserChoiceOv, sysVal: systemSettings?.log_user_opt_in_allowed },
    { key: 'view', label: t('logging.policy4Title'), val: logSelfViewOv, set: setLogSelfViewOv, sysVal: systemSettings?.log_self_view_allowed },
    { key: 'delete', label: t('logging.policy5Title'), val: logSelfDeleteOv, set: setLogSelfDeleteOv, sysVal: systemSettings?.log_self_delete_allowed },
    { key: 'usage', label: t('logging.policy6Title'), val: logSelfUsageOv, set: setLogSelfUsageOv, sysVal: systemSettings?.log_self_usage_allowed },
  ];

  const effectiveForce =
    logForceOv === 'inherit' ? Boolean(systemSettings?.log_force_enabled) : logForceOv === 'true';
  const effectiveOptIn =
    logUserChoiceOv === 'inherit' ? Boolean(systemSettings?.log_user_opt_in_allowed) : logUserChoiceOv === 'true';
  const effectiveLoggingSummary = effectiveForce
    ? t('logging.policy1Title')
    : effectiveOptIn
      ? t('logging.policy2Title')
      : t('logging.modeNoneTitle');
  const effectiveByokSummary = !byokPermissionEnabled
    ? t('groups.effectiveByokNoPermission')
    : byokGloballyDisabled
      ? t('groups.effectiveByokGlobalOff')
      : t('groups.effectiveByokAllowed');
  const activeModelCount = models.filter((m) => m.enabled).length;
  const effectiveModelsSummary = allowAllModels
    ? t('groups.effectiveModelsAll', { count: activeModelCount })
    : t('groups.modelCount', { count: allowedModelIDs.length });
  const quotaPreviewNum = Number(quotaInput);
  const effectiveQuotaSummary =
    quotaPreset === 'unlimited'
      ? t('common.unlimited')
      : quotaPreset === 'none'
        ? t('groups.quotaNone')
        : `${quotaMode === 'tokens' ? `${formatTokens(Number.isFinite(quotaPreviewNum) ? quotaPreviewNum : 0)} ${t('common.tokens')}` : formatCost(usdToNanoUSD(Number.isFinite(quotaPreviewNum) ? quotaPreviewNum : 0), display)} · ${formatResetCycleLabel(t, resetCycle, Number(resetDayInput) || 1, Number(resetIntervalInput) || 30)}`;

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-bold">{t('groups.title')}</h1>
          <p className="text-sm text-muted-foreground mt-1">{t('groups.subtitle')}</p>
        </div>
        {groups.length > 0 && (
          <Button onClick={openNew}>
            <Plus className="h-4 w-4" />
            {t('groups.addGroup')}
          </Button>
        )}
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}

      <Card>
        <CardHeader>
          <CardTitle>{t('groups.listTitle')}</CardTitle>
        </CardHeader>
        <CardContent>
          {groups.length === 0 ? (
            <EmptyState
              icon={<Sparkles className="h-9 w-9" />}
              title={t('groups.emptyTitle')}
              description={t('groups.emptyDesc')}
              action={
                <Button onClick={openNew}>
                  <Plus className="h-4 w-4" />
                  {t('groups.addGroup')}
                </Button>
              }
            />
          ) : (
            <>
              <div className="hidden md:block">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('common.name')}</TableHead>
                    <TableHead>{t('groups.quotaMode')}</TableHead>
                    <TableHead>{t('groups.resetCycle')}</TableHead>
                    <TableHead>{t('groups.modelsCol')}</TableHead>
                    <TableHead>{t('groups.logScopeCol')}</TableHead>
                    <TableHead>{t('common.actions')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {groups.map((g) => (
                    <TableRow key={g.id}>
                      <TableCell>
                        <div className="font-medium">{g.name}</div>
                        <div className="text-xs text-muted-foreground">
                          {g.slug} {g.is_system && <Badge variant="secondary">{t('groups.systemProtected')}</Badge>}
                        </div>
                      </TableCell>
                      <TableCell className="text-xs">
                        {g.quota_mode === 'unlimited'
                          ? t('common.unlimited')
                          : g.quota_mode === 'tokens'
                            ? g.quota_limit === 0
                              ? t('groups.quotaNone')
                              : `${formatTokens(g.quota_limit)} tok`
                            : formatCost(g.quota_limit, display)}
                      </TableCell>
                      <TableCell className="text-xs">
                        {formatResetCycleLabel(t, g.reset_cycle, g.reset_day, g.reset_interval_days)}
                      </TableCell>
                      <TableCell className="text-xs">
                        {g.allow_all_models
                          ? t('common.all')
                          : t('groups.modelCount', { count: (g.allowed_model_ids || []).length })}
                      </TableCell>
                      <TableCell className="text-xs">
                        {g.permissions.includes('*') || g.permissions.includes('admin.logs.metadata') ? (
                          <Badge variant="outline">{t('groups.logScopeAll')}</Badge>
                        ) : (g.log_view_group_ids || []).length > 0 ? (
                          <Badge variant="secondary">
                            {t('groups.logScopeGroups', { count: g.log_view_group_ids.length })}
                          </Badge>
                        ) : (
                          <span className="text-muted-foreground">-</span>
                        )}
                      </TableCell>
                      <TableCell>
                        <div className="flex gap-1.5">
                          <Button
                            variant="outline"
                            size="sm"
                            aria-label={t('common.edit')}
                            title={t('common.edit')}
                            onClick={() => openEdit(g)}
                          >
                            <Pencil className="h-3.5 w-3.5" />
                          </Button>
                          {!g.is_system && (
                            <Button
                              variant="destructive"
                              size="sm"
                              aria-label={t('common.delete')}
                              title={t('common.delete')}
                              onClick={async () => {
                                try {
                                  await api.deletePolicyGroup(g.id);
                                  await load();
                                } catch (err) {
                                  setError(err instanceof APIError ? err.message : 'Delete failed');
                                }
                              }}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          )}
                        </div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              </div>
              <div className="md:hidden space-y-2.5">
                {groups.map((g) => (
                  <div key={g.id} className="rounded-lg border p-3 space-y-2">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="font-medium flex flex-wrap items-center gap-1.5">
                          <span className="truncate">{g.name}</span>
                          {g.is_system && <Badge variant="secondary">{t('groups.systemProtected')}</Badge>}
                        </div>
                        <div className="text-xs text-muted-foreground font-mono truncate">{g.slug}</div>
                      </div>
                      <div className="flex gap-1.5 shrink-0">
                        <Button
                          variant="outline"
                          size="sm"
                          aria-label={t('common.edit')}
                          title={t('common.edit')}
                          onClick={() => openEdit(g)}
                        >
                          <Pencil className="h-3.5 w-3.5" />
                        </Button>
                        {!g.is_system && (
                          <Button
                            variant="destructive"
                            size="sm"
                            aria-label={t('common.delete')}
                            title={t('common.delete')}
                            onClick={async () => {
                              try {
                                await api.deletePolicyGroup(g.id);
                                await load();
                              } catch (err) {
                                setError(err instanceof APIError ? err.message : 'Delete failed');
                              }
                            }}
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </Button>
                        )}
                      </div>
                    </div>
                    <dl className="grid grid-cols-2 gap-x-3 gap-y-1.5 text-xs">
                      <div>
                        <dt className="text-muted-foreground">{t('groups.quotaMode')}</dt>
                        <dd className="font-medium mt-0.5">
                          {g.quota_mode === 'unlimited'
                            ? t('common.unlimited')
                            : g.quota_mode === 'tokens'
                              ? g.quota_limit === 0
                                ? t('groups.quotaNone')
                                : `${formatTokens(g.quota_limit)} tok`
                              : formatCost(g.quota_limit, display)}
                        </dd>
                      </div>
                      <div>
                        <dt className="text-muted-foreground">{t('groups.resetCycle')}</dt>
                        <dd className="font-medium mt-0.5">
                          {formatResetCycleLabel(t, g.reset_cycle, g.reset_day, g.reset_interval_days)}
                        </dd>
                      </div>
                      <div>
                        <dt className="text-muted-foreground">{t('groups.modelsCol')}</dt>
                        <dd className="font-medium mt-0.5">
                          {g.allow_all_models
                            ? t('common.all')
                            : t('groups.modelCount', { count: (g.allowed_model_ids || []).length })}
                        </dd>
                      </div>
                      <div>
                        <dt className="text-muted-foreground">{t('groups.logScopeCol')}</dt>
                        <dd className="font-medium mt-0.5">
                          {g.permissions.includes('*') || g.permissions.includes('admin.logs.metadata') ? (
                            <Badge variant="outline">{t('groups.logScopeAll')}</Badge>
                          ) : (g.log_view_group_ids || []).length > 0 ? (
                            <Badge variant="secondary">
                              {t('groups.logScopeGroups', { count: g.log_view_group_ids.length })}
                            </Badge>
                          ) : (
                            <span className="text-muted-foreground">-</span>
                          )}
                        </dd>
                      </div>
                    </dl>
                  </div>
                ))}
              </div>
            </>
          )}
        </CardContent>
      </Card>

      <Dialog open={open} onOpenChange={(next) => (next ? setOpen(true) : requestClose())}>
        <DialogContent className="max-w-2xl max-h-[90vh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{editing ? editing.name : t('groups.addGroup')}</DialogTitle>
          </DialogHeader>

          <div className="grid grid-cols-2 sm:grid-cols-5 gap-1.5 rounded-md bg-muted p-1 mb-4">
            {stepLabels.map((s) => (
              <button
                key={s.idx}
                type="button"
                onClick={() => setStep(s.idx)}
                className={`rounded px-2 py-1.5 text-xs font-medium transition-colors ${
                  step === s.idx
                    ? 'bg-background text-foreground shadow-sm'
                    : 'text-muted-foreground hover:text-foreground'
                }`}
              >
                {s.label}
              </button>
            ))}
          </div>

          <div className="mb-4 rounded-md border bg-muted/20 p-3">
            <div className="mb-2 text-xs font-semibold">{t('groups.effectiveSummaryTitle')}</div>
            <dl className="grid grid-cols-1 gap-x-4 gap-y-1.5 text-[11px] sm:grid-cols-2">
              <div className="flex items-start justify-between gap-2">
                <dt className="text-muted-foreground">{t('groups.effectiveLoggingLabel')}</dt>
                <dd className="text-right font-medium">{effectiveLoggingSummary}</dd>
              </div>
              <div className="flex items-start justify-between gap-2">
                <dt className="text-muted-foreground">{t('groups.effectiveByokLabel')}</dt>
                <dd className="text-right font-medium">{effectiveByokSummary}</dd>
              </div>
              <div className="flex items-start justify-between gap-2">
                <dt className="text-muted-foreground">{t('groups.effectiveModelsLabel')}</dt>
                <dd className="text-right font-medium">{effectiveModelsSummary}</dd>
              </div>
              <div className="flex items-start justify-between gap-2">
                <dt className="text-muted-foreground">{t('groups.effectiveQuotaLabel')}</dt>
                <dd className="text-right font-medium">{effectiveQuotaSummary}</dd>
              </div>
            </dl>
          </div>

          <form onSubmit={handleSave} className="space-y-4">
            {step === 0 && (
              <div className="space-y-3">
                {!editing && templates.length > 0 && (
                  <div className="rounded-md border bg-muted/20 p-2.5 space-y-1.5">
                    <div className="flex items-center gap-1.5 text-xs font-semibold">
                      <Sparkles className="h-3.5 w-3.5 text-primary" />
                      {t('groups.templatesTitle')}
                    </div>
                    <p className="text-[11px] text-muted-foreground">{t('groups.templatesDesc')}</p>
                    <div className="flex flex-wrap gap-1.5 pt-0.5">
                      {templates.map((tpl) => (
                        <Button
                          key={tpl.slug}
                          type="button"
                          variant="outline"
                          size="sm"
                          className="h-7 text-xs"
                          onClick={() => applyTemplate(tpl)}
                        >
                          <Plus className="h-3 w-3" />
                          {tpl.name}
                        </Button>
                      ))}
                    </div>
                  </div>
                )}
                <p className="text-xs text-muted-foreground">{t('groups.stepBasicDesc')}</p>
                {!editing && (
                  <div className="space-y-1">
                    <Label>{t('groups.slug')}</Label>
                    <Input required value={slug} onChange={(e) => setSlug(e.target.value)} placeholder="developers" />
                  </div>
                )}
                <div className="space-y-1">
                  <Label>{t('common.name')}</Label>
                  <Input required value={name} onChange={(e) => setName(e.target.value)} placeholder={t('groups.namePlaceholder')} />
                </div>
                <div className="space-y-1">
                  <Label>{t('common.description')}</Label>
                  <Input
                    value={description}
                    onChange={(e) => setDescription(e.target.value)}
                    placeholder={t('groups.descriptionPlaceholder')}
                  />
                </div>
              </div>
            )}

            {step === 1 && (
              <div className="space-y-4">
                <p className="text-xs text-muted-foreground">{t('groups.stepQuotaDesc')}</p>

                <div className="space-y-1.5">
                  <Label>{t('groups.quotaPresetLabel')}</Label>
                  <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                    {(
                      [
                        { id: 'unlimited', label: t('groups.quotaPresetUnlimited'), desc: t('groups.quotaPresetUnlimitedDesc') },
                        { id: 'limits', label: t('groups.quotaPresetLimits'), desc: t('groups.quotaPresetLimitsDesc') },
                        { id: 'none', label: t('groups.quotaPresetNone'), desc: t('groups.quotaPresetNoneDesc') },
                      ] as Array<{ id: QuotaPreset; label: string; desc: string }>
                    ).map((opt) => (
                      <label
                        key={opt.id}
                        className={`flex items-start gap-2 rounded-md border p-2.5 cursor-pointer transition-colors ${
                          quotaPreset === opt.id ? 'border-primary bg-primary/5' : 'hover:bg-muted/40'
                        }`}
                      >
                        <input
                          type="radio"
                          name="quota-preset"
                          className="mt-0.5"
                          checked={quotaPreset === opt.id}
                          onChange={() => chooseQuotaPreset(opt.id)}
                        />
                        <span>
                          <span className="block text-xs font-medium">{opt.label}</span>
                          <span className="block text-[11px] text-muted-foreground leading-snug">{opt.desc}</span>
                        </span>
                      </label>
                    ))}
                  </div>
                </div>

                {quotaPreset === 'limits' && (
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                    <div className="space-y-1">
                      <Label>{t('groups.quotaUnit')}</Label>
                      <Select value={quotaMode} onChange={(e) => changeQuotaMode(e.target.value as 'tokens' | 'usd')}>
                        <option value="tokens">{t('common.tokens')}</option>
                        <option value="usd">USD ($)</option>
                      </Select>
                    </div>
                    <div className="space-y-1">
                      <Label>{t('groups.quotaLimit')}</Label>
                      <Input
                        id="group-quota-input"
                        type="number"
                        step={quotaMode === 'usd' ? '0.01' : '1'}
                        min={quotaMode === 'usd' ? '0.01' : '1'}
                        value={quotaInput}
                        aria-invalid={quotaPreset === 'limits' && quotaInvalid}
                        onChange={(e) => updateQuotaInput(e.target.value)}
                      />
                      {quotaInvalid && (
                        <p className="text-xs text-destructive">
                          {quotaMode === 'tokens'
                            ? t('groups.quotaInvalidTokensError')
                            : t('groups.quotaInvalidUsdError')}
                        </p>
                      )}
                    </div>
                  </div>
                )}
                {quotaPreset === 'limits' && (
                  <p className="text-[11px] text-muted-foreground">{t('groups.quotaUnitSeparateNote')}</p>
                )}

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div className="space-y-1">
                    <Label>{t('groups.resetCycle')}</Label>
                    <Select
                      value={resetCycle}
                      onChange={(e) =>
                        setResetCycle(e.target.value as 'daily' | 'monthly_day' | 'signup_interval' | 'never')
                      }
                    >
                      <option value="daily">{formatResetCycleLabel(t, 'daily')}</option>
                      <option value="monthly_day">{formatResetCycleLabel(t, 'monthly_day')}</option>
                      <option value="signup_interval">{formatResetCycleLabel(t, 'signup_interval')}</option>
                      <option value="never">{formatResetCycleLabel(t, 'never')}</option>
                    </Select>
                  </div>
                  {resetCycle === 'monthly_day' && (
                    <div className="space-y-1">
                      <Label htmlFor="group-reset-day-input">{t('groups.resetDay')}</Label>
                      <Input
                        id="group-reset-day-input"
                        type="number"
                        min="1"
                        max="31"
                        step="1"
                        value={resetDayInput}
                        aria-invalid={resetDayInvalid}
                        onChange={(e) => setResetDayInput(e.target.value)}
                      />
                      {resetDayInvalid && (
                        <p className="text-xs text-destructive">{t('groups.resetDayInvalidError')}</p>
                      )}
                    </div>
                  )}
                  {resetCycle === 'signup_interval' && (
                    <div className="space-y-1">
                      <Label htmlFor="group-reset-interval-input">{t('groups.resetInterval')}</Label>
                      <Input
                        id="group-reset-interval-input"
                        type="number"
                        min="1"
                        step="1"
                        value={resetIntervalInput}
                        aria-invalid={resetIntervalInvalid}
                        onChange={(e) => setResetIntervalInput(e.target.value)}
                      />
                      {resetIntervalInvalid && (
                        <p className="text-xs text-destructive">{t('groups.resetIntervalInvalidError')}</p>
                      )}
                    </div>
                  )}
                </div>

                <p className="text-[11px] text-muted-foreground">
                  {t('groups.timezoneHint')}{' '}
                  <Link to="/admin/settings" className="underline font-medium">
                    {t('groups.goTimezoneSettings')}
                  </Link>
                </p>

                <div className="space-y-1.5">
                  <Label>{t('groups.rpmLimit')}</Label>
                  <label className="flex items-center gap-2 text-xs cursor-pointer">
                    <input
                      type="checkbox"
                      checked={rpmUnlimited}
                      onChange={(e) => setRpmUnlimited(e.target.checked)}
                    />
                    {t('groups.rpmUnlimited')}
                  </label>
                  {!rpmUnlimited && (
                    <div className="space-y-1 max-w-xs">
                      <div className="flex items-center gap-2">
                        <Input
                          id="group-rpm-input"
                          type="number"
                          min="1"
                          step="1"
                          value={rpmInput}
                          aria-invalid={rpmInvalid}
                          onChange={(e) => setRpmInput(e.target.value)}
                        />
                        <span className="text-xs text-muted-foreground whitespace-nowrap">RPM</span>
                      </div>
                      {rpmInvalid && <p className="text-xs text-destructive">{t('groups.rpmInvalidError')}</p>}
                    </div>
                  )}
                </div>
              </div>
            )}

            {step === 2 && (
              <div className="space-y-3">
                <p className="text-xs text-muted-foreground">{t('groups.stepModelsDesc')}</p>
                <div className="flex items-center gap-2 pt-1">
                  <Switch checked={allowAllModels} onCheckedChange={setAllowAllModels} />
                  <Label>{t('groups.allowAllModels')}</Label>
                </div>

                {!allowAllModels && (
                  <div className="space-y-1.5 border rounded p-2.5">
                    <Label className="text-xs">{t('groups.allowedModels')}</Label>
                    {models.length === 0 ? (
                      <p className="text-xs text-muted-foreground">{t('groups.noModelsHint')}</p>
                    ) : (
                      <div className="flex flex-wrap gap-2">
                        {models.map((m) => (
                          <label key={m.id} className="flex items-center gap-1.5 text-xs cursor-pointer">
                            <input
                              type="checkbox"
                              checked={allowedModelIDs.includes(m.id)}
                              onChange={() => toggleModel(m.id)}
                            />
                            {m.name}
                          </label>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </div>
            )}

            {step === 3 && (
              <div className="space-y-3">
                <p className="text-xs text-muted-foreground">{t('groups.stepLoggingDesc')}</p>
                <div className="space-y-2 border rounded p-2.5">
                  <Label className="text-xs font-semibold">{t('groups.loggingOverrides')}</Label>
                  <p className="text-[11px] text-muted-foreground">{t('groups.overrideEffectiveHint')}</p>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                    {loggingOverrides.map((ov) => {
                      const effective =
                        ov.val === 'inherit' ? (ov.sysVal as boolean | undefined) : ov.val === 'true';
                      const source =
                        ov.val === 'inherit' ? t('groups.overrideSourceSystem') : t('groups.overrideSourceGroup');
                      return (
                        <div key={ov.key} className="space-y-1">
                          <div className="text-[11px] font-medium text-muted-foreground">{ov.label}</div>
                          <Select
                            className="h-8 text-xs"
                            value={ov.val}
                            onChange={(e) => ov.set(e.target.value as TriState)}
                          >
                            <option value="inherit">{t('groups.overrideInherit')}</option>
                            <option value="true">{t('common.enabled')}</option>
                            <option value="false">{t('common.disabled')}</option>
                          </Select>
                          {effective !== undefined ? (
                            <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
                              <span>{t('groups.overrideEffectiveLabel')}:</span>
                              <Badge variant={effective ? 'success' : 'secondary'} className="text-[10px] px-1.5 py-0">
                                {effective ? t('common.enabled') : t('common.disabled')}
                              </Badge>
                              <span>({source})</span>
                            </div>
                          ) : (
                            <div className="text-[11px] text-muted-foreground">
                              {t('groups.overrideEffectiveLabel')}: {source}
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </div>
              </div>
            )}

            {step === 4 && (
              <div className="space-y-3">
                <p className="text-xs text-muted-foreground">{t('groups.stepPermsDesc')}</p>
                {!editing?.is_admin_group && (
                  <div className="space-y-2 border rounded p-2.5">
                    <Label className="text-xs font-semibold">{t('groups.permissions')}</Label>
                    {byokPermissionEnabled && byokGloballyDisabled && (
                      <Alert variant="warning">
                        <div className="flex items-start gap-2 text-xs">
                          <AlertTriangle className="h-4 w-4 shrink-0 mt-0.5" />
                          <div className="space-y-1">
                            <div>{t('groups.byokGlobalDisabledWarning')}</div>
                            {hasPermission('admin.settings') && (
                              <Link to="/admin/routing?tab=byok" className="underline font-medium">
                                {t('groups.goToRoutingPolicy')}
                              </Link>
                            )}
                          </div>
                        </div>
                      </Alert>
                    )}
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                      {ALL_PERMISSIONS.map((p) => (
                        <label key={p} className="flex items-start gap-2 text-xs cursor-pointer">
                          <input
                            type="checkbox"
                            className="mt-0.5"
                            checked={permissions.includes(p)}
                            onChange={() => togglePerm(p)}
                          />
                          <span className="leading-tight">
                            <span className="block font-medium text-foreground">{formatPermissionLabel(t, p)}</span>
                            <span className="block font-mono text-[10px] text-muted-foreground">{p}</span>
                          </span>
                        </label>
                      ))}
                    </div>
                  </div>
                )}

                {!editing?.is_admin_group && hasScopedLogPerm && (
                  <div className="space-y-1.5 border rounded p-2.5 bg-muted/30">
                    <Label className="text-xs font-semibold">{t('groups.scopedTargetGroupsTitle')}</Label>
                    <p className="text-[11px] text-muted-foreground">{t('groups.scopedTargetGroupsDesc')}</p>
                    <div className="flex flex-wrap gap-2 pt-1">
                      {groups.map((targetG) => (
                        <label key={targetG.id} className="flex items-center gap-1.5 text-xs cursor-pointer">
                          <input
                            type="checkbox"
                            checked={logViewGroupIDs.includes(targetG.id)}
                            onChange={() => toggleScopeGroup(targetG.id)}
                          />
                          {targetG.name} ({targetG.slug})
                        </label>
                      ))}
                    </div>
                  </div>
                )}
              </div>
            )}

            <div className="flex flex-wrap items-center justify-between gap-2 border-t pt-3">
              <div className="flex gap-2">
                {step > 0 && (
                  <Button type="button" variant="outline" onClick={() => setStep((s) => (s - 1) as GroupStep)}>
                    {t('common.previous')}
                  </Button>
                )}
              </div>
              <div className="flex gap-2">
                <Button type="button" variant="outline" onClick={requestClose}>
                  {t('common.cancel')}
                </Button>
                {step < 4 && (
                  <Button type="button" variant="outline" onClick={() => setStep((s) => (s + 1) as GroupStep)}>
                    {t('common.next')}
                  </Button>
                )}
                <Button type="submit">{t('common.save')}</Button>
              </div>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={confirmDiscardOpen} onOpenChange={setConfirmDiscardOpen}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{t('groups.discardCloseTitle')}</DialogTitle>
            <DialogDescription>{t('groups.discardCloseDesc')}</DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2 pt-2">
            <Button type="button" variant="outline" onClick={() => setConfirmDiscardOpen(false)}>
              {t('groups.keepEditing')}
            </Button>
            <Button
              type="button"
              variant="destructive"
              onClick={() => {
                setConfirmDiscardOpen(false);
                setOpen(false);
              }}
            >
              {t('groups.discardCloseButton')}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <UnsavedChangesDialog when={modalDirty} />
    </div>
  );
}
