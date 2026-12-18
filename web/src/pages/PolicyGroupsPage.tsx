import React, { useCallback, useEffect, useState } from 'react';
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
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { EmptyState } from '@/components/EmptyState';

const ALL_PERMISSIONS = [
  'self.keys',
  'self.usage',
  'self.byok',
  'admin.settings',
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
  const [quotaInput, setQuotaInput] = useState('0');
  const [resetCycle, setResetCycle] = useState<'daily' | 'monthly_day' | 'signup_interval' | 'never'>('monthly_day');
  const [resetDay, setResetDay] = useState(1);
  const [resetInterval, setResetInterval] = useState(30);
  const [rpmLimit, setRpmLimit] = useState(0);
  const [allowAllModels, setAllowAllModels] = useState(true);
  const [allowedModelIDs, setAllowedModelIDs] = useState<string[]>([]);
  const [permissions, setPermissions] = useState<string[]>(['self.keys', 'self.usage', 'self.byok']);
  const [logViewGroupIDs, setLogViewGroupIDs] = useState<string[]>([]);
  const [logForceOv, setLogForceOv] = useState<TriState>('inherit');
  const [logUserChoiceOv, setLogUserChoiceOv] = useState<TriState>('inherit');
  const [logSelfViewOv, setLogSelfViewOv] = useState<TriState>('inherit');
  const [logSelfDeleteOv, setLogSelfDeleteOv] = useState<TriState>('inherit');
  const [logSelfUsageOv, setLogSelfUsageOv] = useState<TriState>('inherit');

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
    setQuotaInput('0');
    setResetCycle('monthly_day');
    setResetDay(1);
    setResetInterval(30);
    setRpmLimit(0);
    setAllowAllModels(true);
    setAllowedModelIDs([]);
    setPermissions(['self.keys', 'self.usage', 'self.byok']);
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
    setQuotaInput(tpl.quota_mode === 'usd' ? String(nanoUSDToUSD(tpl.quota_limit)) : String(tpl.quota_limit));
    setResetCycle(tpl.reset_cycle);
    setResetDay(1);
    setResetInterval(30);
    setRpmLimit(0);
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
    setQuotaInput(g.quota_mode === 'usd' ? String(nanoUSDToUSD(g.quota_limit)) : String(g.quota_limit));
    setResetCycle(g.reset_cycle);
    setResetDay(g.reset_day);
    setResetInterval(g.reset_interval_days);
    setRpmLimit(g.rpm_limit);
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

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    if (!name.trim() || (!editing && !slug.trim())) {
      setStep(0);
      setError(t('groups.basicRequiredError'));
      return;
    }

    const num = Number(quotaInput) || 0;
    const effectiveMode = quotaPreset === 'unlimited' ? 'unlimited' : quotaPreset === 'none' ? 'tokens' : quotaMode;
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
      reset_day: Number(resetDay) || 1,
      reset_interval_days: Number(resetInterval) || 30,
      rpm_limit: Number(rpmLimit) || 0,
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

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-bold">{t('groups.title')}</h1>
          <p className="text-sm text-muted-foreground mt-1">{t('groups.subtitle')}</p>
        </div>
        <Button onClick={openNew}>
          <Plus className="h-4 w-4" />
          {t('groups.addGroup')}
        </Button>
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
          )}
        </CardContent>
      </Card>

      <Dialog open={open} onOpenChange={setOpen}>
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
                          onChange={() => setQuotaPreset(opt.id)}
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
                      <Select value={quotaMode} onChange={(e) => setQuotaMode(e.target.value as 'tokens' | 'usd')}>
                        <option value="tokens">{t('common.tokens')}</option>
                        <option value="usd">USD ($)</option>
                      </Select>
                    </div>
                    <div className="space-y-1">
                      <Label>{t('groups.quotaLimit')}</Label>
                      <Input
                        type="number"
                        step={quotaMode === 'usd' ? '0.01' : '1'}
                        min="0"
                        value={quotaInput}
                        onChange={(e) => setQuotaInput(e.target.value)}
                      />
                    </div>
                  </div>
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
                      <Label>{t('groups.resetDay')}</Label>
                      <Input
                        type="number"
                        min="1"
                        max="31"
                        value={resetDay}
                        onChange={(e) => setResetDay(Number(e.target.value))}
                      />
                    </div>
                  )}
                  {resetCycle === 'signup_interval' && (
                    <div className="space-y-1">
                      <Label>{t('groups.resetInterval')}</Label>
                      <Input
                        type="number"
                        min="1"
                        value={resetInterval}
                        onChange={(e) => setResetInterval(Number(e.target.value))}
                      />
                    </div>
                  )}
                </div>

                <div className="space-y-1.5">
                  <Label>{t('groups.rpmLimit')}</Label>
                  <div className="flex items-center gap-2">
                    <label className="flex items-center gap-2 text-xs cursor-pointer">
                      <input
                        type="checkbox"
                        checked={rpmLimit === 0}
                        onChange={(e) => setRpmLimit(e.target.checked ? 0 : rpmLimit || 60)}
                      />
                      {t('groups.rpmUnlimited')}
                    </label>
                  </div>
                  {rpmLimit > 0 && (
                    <div className="flex items-center gap-2 max-w-xs">
                      <Input
                        type="number"
                        min="1"
                        value={rpmLimit}
                        onChange={(e) => setRpmLimit(Number(e.target.value))}
                      />
                      <span className="text-xs text-muted-foreground whitespace-nowrap">RPM</span>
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
                              <Link to="/admin/routing" className="underline font-medium">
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
                <Button type="button" variant="outline" onClick={() => setOpen(false)}>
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
    </div>
  );
}
