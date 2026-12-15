import React, { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Pencil, Plus, Sparkles, Trash2 } from 'lucide-react';
import { api, APIError, type PolicyGroup, type PolicyGroupTemplate, type VirtualModel } from '@/lib/api';
import { formatCost, nanoUSDToUSD, usdToNanoUSD } from '@/lib/currency';
import { useAuth } from '@/context/AuthContext';
import { formatTokens } from '@/lib/utils';
import { formatPermissionLabel, formatResetCycleLabel } from '@/lib/labels';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';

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
type GroupStep = 0 | 1 | 2;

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

export function PolicyGroupsPage() {
  const { t } = useTranslation();
  const { display } = useAuth();
  const [groups, setGroups] = useState<PolicyGroup[]>([]);
  const [templates, setTemplates] = useState<PolicyGroupTemplate[]>([]);
  const [models, setModels] = useState<VirtualModel[]>([]);
  const [error, setError] = useState('');

  const [open, setOpen] = useState(false);
  const [step, setStep] = useState<GroupStep>(0);
  const [editing, setEditing] = useState<PolicyGroup | null>(null);
  const [slug, setSlug] = useState('');
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [quotaMode, setQuotaMode] = useState<'unlimited' | 'tokens' | 'usd'>('tokens');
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
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const openNew = () => {
    setEditing(null);
    setStep(0);
    setSlug('');
    setName('');
    setDescription('');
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
    setLogForceOv('inherit');
    setLogUserChoiceOv('inherit');
    setLogSelfViewOv('inherit');
    setLogSelfDeleteOv('inherit');
    setLogSelfUsageOv('inherit');
    setOpen(true);
  };

  const openFromTemplate = (tpl: PolicyGroupTemplate) => {
    setEditing(null);
    setStep(0);
    setSlug(tpl.slug);
    setName(tpl.name);
    setDescription(tpl.description);
    setQuotaMode(tpl.quota_mode);
    setQuotaInput(String(tpl.quota_limit));
    setResetCycle(tpl.reset_cycle);
    setResetDay(1);
    setResetInterval(30);
    setRpmLimit(0);
    setAllowAllModels(true);
    setAllowedModelIDs([]);
    setPermissions(tpl.permissions);
    setLogViewGroupIDs([]);
    setLogForceOv('inherit');
    setLogUserChoiceOv('inherit');
    setLogSelfViewOv('inherit');
    setLogSelfDeleteOv('inherit');
    setLogSelfUsageOv('inherit');
    setOpen(true);
  };

  const openEdit = (g: PolicyGroup) => {
    setEditing(g);
    setStep(0);
    setSlug(g.slug);
    setName(g.name);
    setDescription(g.description);
    setQuotaMode(g.quota_mode);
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
    const quotaLimit =
      quotaMode === 'unlimited' ? 0 : quotaMode === 'usd' ? Math.max(0, usdToNanoUSD(num)) : Math.max(0, Math.round(num));

    const payload = {
      slug,
      name,
      description,
      quota_mode: quotaMode,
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

  const stepLabels: Array<{ idx: GroupStep; label: string }> = [
    { idx: 0, label: t('groups.stepBasic') },
    { idx: 1, label: t('groups.stepQuotaModels') },
    { idx: 2, label: t('groups.stepLoggingPerms') },
  ];

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl font-bold">{t('groups.title')}</h1>
        <Button onClick={openNew}>
          <Plus className="h-4 w-4" />
          {t('groups.addGroup')}
        </Button>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}

      {templates.length > 0 && (
        <Card className="bg-muted/20">
          <CardHeader className="pb-3">
            <CardTitle className="text-sm flex items-center gap-1.5">
              <Sparkles className="h-4 w-4 text-primary" />
              {t('groups.templatesTitle')}
            </CardTitle>
            <CardDescription className="text-xs">{t('groups.templatesDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap gap-2">
            {templates.map((tpl) => (
              <Button key={tpl.slug} variant="outline" size="sm" onClick={() => openFromTemplate(tpl)}>
                <Plus className="h-3.5 w-3.5" />
                {tpl.name} ({tpl.slug})
              </Button>
            ))}
          </CardContent>
        </Card>
      )}

      <Card>
        <CardHeader>
          <CardTitle>{t('groups.listTitle')}</CardTitle>
        </CardHeader>
        <CardContent>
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
                        ? `${formatTokens(g.quota_limit)} tok`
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
                  <TableCell className="flex gap-1.5">
                    <Button variant="outline" size="sm" onClick={() => openEdit(g)}>
                      <Pencil className="h-3.5 w-3.5" />
                    </Button>
                    {!g.is_system && (
                      <Button
                        variant="destructive"
                        size="sm"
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
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="max-w-xl">
          <DialogHeader>
            <DialogTitle>{editing ? editing.name : t('groups.addGroup')}</DialogTitle>
          </DialogHeader>

          <div className="grid grid-cols-3 gap-1.5 rounded-md bg-muted p-1 mb-4">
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
                <p className="text-xs text-muted-foreground">{t('groups.stepBasicDesc')}</p>
                {!editing && (
                  <div className="space-y-1">
                    <Label>{t('groups.slug')}</Label>
                    <Input required value={slug} onChange={(e) => setSlug(e.target.value)} placeholder="developers" />
                  </div>
                )}
                <div className="space-y-1">
                  <Label>{t('common.name')}</Label>
                  <Input required value={name} onChange={(e) => setName(e.target.value)} placeholder="개발팀" />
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
              <div className="space-y-3">
                <p className="text-xs text-muted-foreground">{t('groups.stepQuotaModelsDesc')}</p>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div className="space-y-1">
                    <Label>{t('groups.quotaMode')}</Label>
                    <Select
                      value={quotaMode}
                      onChange={(e) => setQuotaMode(e.target.value as 'unlimited' | 'tokens' | 'usd')}
                    >
                      <option value="unlimited">{t('common.unlimited')}</option>
                      <option value="tokens">{t('common.tokens')}</option>
                      <option value="usd">USD ($)</option>
                    </Select>
                  </div>
                  {quotaMode !== 'unlimited' && (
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
                  )}
                </div>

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

                <div className="space-y-1">
                  <Label>{t('groups.rpmLimit')}</Label>
                  <Input type="number" min="0" value={rpmLimit} onChange={(e) => setRpmLimit(Number(e.target.value))} />
                </div>

                <div className="flex items-center gap-2 pt-1">
                  <Switch checked={allowAllModels} onCheckedChange={setAllowAllModels} />
                  <Label>{t('groups.allowAllModels')}</Label>
                </div>

                {!allowAllModels && (
                  <div className="space-y-1.5 border rounded p-2.5">
                    <Label className="text-xs">{t('groups.allowedModels')}</Label>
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
                  </div>
                )}
              </div>
            )}

            {step === 2 && (
              <div className="space-y-3">
                <p className="text-xs text-muted-foreground">{t('groups.stepLoggingPermsDesc')}</p>
                <div className="space-y-2 border rounded p-2.5">
                  <Label className="text-xs font-semibold">{t('groups.loggingOverrides')}</Label>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                    {[
                      { label: t('logging.policy1Title'), val: logForceOv, set: setLogForceOv },
                      { label: t('logging.policy2Title'), val: logUserChoiceOv, set: setLogUserChoiceOv },
                      { label: t('logging.policy4Title'), val: logSelfViewOv, set: setLogSelfViewOv },
                      { label: t('logging.policy5Title'), val: logSelfDeleteOv, set: setLogSelfDeleteOv },
                      { label: t('logging.policy6Title'), val: logSelfUsageOv, set: setLogSelfUsageOv },
                    ].map((ov) => (
                      <div key={ov.label} className="space-y-1">
                        <div className="text-[11px] text-muted-foreground">{ov.label}</div>
                        <Select
                          className="h-8 text-xs"
                          value={ov.val}
                          onChange={(e) => ov.set(e.target.value as TriState)}
                        >
                          <option value="inherit">{t('groups.overrideInherit')}</option>
                          <option value="true">{t('common.enabled')}</option>
                          <option value="false">{t('common.disabled')}</option>
                        </Select>
                      </div>
                    ))}
                  </div>
                </div>

                {!editing?.is_admin_group && (
                  <div className="space-y-2 border rounded p-2.5">
                    <Label className="text-xs font-semibold">{t('groups.permissions')}</Label>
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
                {step < 2 ? (
                  <Button type="button" onClick={() => setStep((s) => (s + 1) as GroupStep)}>
                    {t('common.next')}
                  </Button>
                ) : (
                  <Button type="submit">{t('common.save')}</Button>
                )}
              </div>
            </div>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
