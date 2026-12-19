import React, { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Bot, MessageSquare, Pencil, Plus, Trash2 } from 'lucide-react';
import { api, APIError, type UpstreamModel, type VirtualModel, type VirtualModelTarget } from '@/lib/api';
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

export function VirtualModelsPage() {
  const { t } = useTranslation();
  const [models, setModels] = useState<VirtualModel[]>([]);
  const [upstreams, setUpstreams] = useState<UpstreamModel[]>([]);
  const [error, setError] = useState('');

  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<VirtualModel | null>(null);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [aliasesText, setAliasesText] = useState('');
  const [policy, setPolicy] = useState<'error' | 'strip'>('error');
  const [enabled, setEnabled] = useState(true);
  const [targets, setTargets] = useState<VirtualModelTarget[]>([]);

  const load = useCallback(async () => {
    try {
      const [vRes, uRes] = await Promise.all([api.adminVirtualModels(), api.adminUpstreamModels()]);
      setModels(vRes.virtual_models);
      setUpstreams(uRes.upstream_models);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to load virtual models');
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const openNew = () => {
    setEditing(null);
    setName('');
    setDescription('');
    setAliasesText('');
    setPolicy('error');
    setEnabled(true);
    setTargets(
      upstreams[0]
        ? [{ upstream_model_id: upstreams[0].id, priority: 100, weight: 100, enabled: true }]
        : [],
    );
    setOpen(true);
  };

  const openEdit = (vm: VirtualModel) => {
    setEditing(vm);
    setName(vm.name);
    setDescription(vm.description);
    setAliasesText((vm.aliases || []).join(', '));
    setPolicy(vm.unsupported_feature_policy);
    setEnabled(vm.enabled);
    setTargets(vm.targets || []);
    setOpen(true);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    const aliases = aliasesText
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    const payload = {
      name,
      description,
      aliases,
      unsupported_feature_policy: policy,
      enabled,
      targets,
    };
    try {
      if (editing) {
        await api.updateVirtualModel(editing.id, payload);
      } else {
        await api.createVirtualModel(payload);
      }
      setOpen(false);
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save virtual model');
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-xl sm:text-2xl font-bold break-keep">{t('models.title')}</h1>
        {models.length > 0 && (
          <Button onClick={openNew}>
            <Plus className="h-4 w-4" />
            {t('models.addModel')}
          </Button>
        )}
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}

      <Card>
        <CardHeader>
          <CardTitle>{t('models.listTitle')}</CardTitle>
        </CardHeader>
        <CardContent>
          {models.length === 0 ? (
            <EmptyState
              icon={<Bot className="h-9 w-9" />}
              title={t('models.emptyTitle')}
              description={t('models.emptyDesc')}
              action={
                <Button onClick={openNew}>
                  <Plus className="h-4 w-4" />
                  {t('models.addModel')}
                </Button>
              }
            />
          ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('common.name')}</TableHead>
                <TableHead>{t('models.aliasesCol')}</TableHead>
                <TableHead>{t('models.targetsCol')}</TableHead>
                <TableHead>{t('common.status')}</TableHead>
                <TableHead>{t('common.actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {models.map((vm) => (
                <TableRow key={vm.id}>
                  <TableCell className="font-mono font-medium">{vm.name}</TableCell>
                  <TableCell className="text-xs">
                    {(vm.aliases || []).map((a) => (
                      <Badge key={a} variant="outline" className="mr-1">
                        {a}
                      </Badge>
                    ))}
                  </TableCell>
                  <TableCell className="text-xs">
                    {(vm.targets || []).map((tg, idx) => (
                      <div key={idx}>
                        #{tg.priority} (w:{tg.weight}): {tg.provider_name} / {tg.upstream_model_code}
                      </div>
                    ))}
                  </TableCell>
                  <TableCell>
                    <Badge variant={vm.enabled ? 'success' : 'secondary'}>
                      {vm.enabled ? t('common.enabled') : t('common.disabled')}
                    </Badge>
                  </TableCell>
                  <TableCell className="flex gap-1.5">
                    {vm.enabled && (
                      <Button
                        asChild
                        variant="outline"
                        size="sm"
                        aria-label={t('playground.openForModel')}
                        title={t('playground.openForModel')}
                      >
                        <Link to={`/playground?model=${encodeURIComponent(vm.name)}`}>
                          <MessageSquare className="h-3.5 w-3.5" />
                        </Link>
                      </Button>
                    )}
                    <Button
                      variant="outline"
                      size="sm"
                      aria-label={t('common.edit')}
                      title={t('common.edit')}
                      onClick={() => openEdit(vm)}
                    >
                      <Pencil className="h-3.5 w-3.5" />
                    </Button>
                    <Button
                      variant="destructive"
                      size="sm"
                      aria-label={t('common.delete')}
                      title={t('common.delete')}
                      onClick={async () => {
                        await api.deleteVirtualModel(vm.id);
                        await load();
                      }}
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          )}
        </CardContent>
      </Card>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{editing ? t('models.editModel') : t('models.addModel')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleSave} className="space-y-3">
            <div>
              <Label htmlFor="vm-name">{t('common.name')}</Label>
              <Input id="vm-name" required value={name} onChange={(e) => setName(e.target.value)} placeholder="claude-sonnet" />
            </div>
            <div>
              <Label htmlFor="vm-description">{t('common.description')}</Label>
              <Input
                id="vm-description"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </div>
            <div>
              <Label htmlFor="vm-aliases">{t('models.aliases')}</Label>
              <Input
                id="vm-aliases"
                value={aliasesText}
                onChange={(e) => setAliasesText(e.target.value)}
                placeholder={t('models.aliasesPlaceholder')}
              />
            </div>
            <div>
              <Label htmlFor="vm-policy">{t('models.unsupportedPolicy')}</Label>
              <Select id="vm-policy" value={policy} onChange={(e) => setPolicy(e.target.value as 'error' | 'strip')}>
                <option value="error">{t('models.policyError')}</option>
                <option value="strip">{t('models.policyStrip')}</option>
              </Select>
            </div>
            <div className="space-y-2">
              <div className="flex items-center justify-between gap-2">
                <Label>{t('models.targets')}</Label>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={upstreams.length === 0}
                  onClick={() =>
                    setTargets((prev) => [
                      ...prev,
                      { upstream_model_id: upstreams[0].id, priority: (prev.length + 1) * 100, weight: 100, enabled: true },
                    ])
                  }
                >
                  + {t('models.addTarget')}
                </Button>
              </div>
              <p className="text-xs text-muted-foreground">{t('models.fallbackHelp')}</p>
              {targets.length > 0 && (
                <div className="hidden sm:grid sm:grid-cols-[minmax(0,1fr)_92px_92px_36px] gap-2 px-1 text-[11px] font-medium text-muted-foreground">
                  <span>{t('models.targetUpstream')}</span>
                  <span>{t('models.targetPriority')}</span>
                  <span>{t('models.targetWeight')}</span>
                  <span />
                </div>
              )}
              {targets.map((tg, idx) => (
                <div
                  key={idx}
                  className="grid grid-cols-1 sm:grid-cols-[minmax(0,1fr)_92px_92px_36px] items-center gap-2 rounded-md border p-2 sm:border-0 sm:p-0"
                >
                  <Select
                    aria-label={t('models.targetUpstream')}
                    value={tg.upstream_model_id}
                    onChange={(e) => {
                      const next = [...targets];
                      next[idx] = { ...next[idx], upstream_model_id: e.target.value };
                      setTargets(next);
                    }}
                  >
                    {upstreams.map((u) => (
                      <option key={u.id} value={u.id}>
                        {u.provider_name} / {u.upstream_model_id}
                      </option>
                    ))}
                  </Select>
                  <Input
                    type="number"
                    aria-label={t('models.targetPriority')}
                    placeholder={t('models.targetPriority')}
                    value={tg.priority}
                    onChange={(e) => {
                      const next = [...targets];
                      next[idx] = { ...next[idx], priority: Number(e.target.value) || 100 };
                      setTargets(next);
                    }}
                  />
                  <Input
                    type="number"
                    aria-label={t('models.targetWeight')}
                    placeholder={t('models.targetWeight')}
                    min="1"
                    value={tg.weight}
                    onChange={(e) => {
                      const next = [...targets];
                      next[idx] = { ...next[idx], weight: Math.max(1, Number(e.target.value) || 100) };
                      setTargets(next);
                    }}
                  />
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={t('common.delete')}
                    title={t('common.delete')}
                    onClick={() => setTargets((prev) => prev.filter((_, i) => i !== idx))}
                  >
                    <Trash2 className="h-4 w-4" />
                  </Button>
                </div>
              ))}
              {targets.length > 0 && (() => {
                const priorities = Array.from(new Set(targets.map((tg) => tg.priority))).sort((a, b) => a - b);
                const labelFor = (id: string) => {
                  const up = upstreams.find((u) => u.id === id);
                  return up ? `${up.provider_name} / ${up.upstream_model_id}` : id;
                };
                return (
                  <div className="space-y-2 rounded-md border bg-muted/20 p-3">
                    <div className="text-xs font-medium">{t('models.trafficPreviewTitle')}</div>
                    {priorities.map((priority, pIdx) => {
                      const group = targets.filter((tg) => tg.priority === priority);
                      const totalWeight = group.reduce((sum, tg) => sum + Math.max(1, tg.weight), 0);
                      return (
                        <div key={priority} className="space-y-1.5">
                          <div className="text-[11px] text-muted-foreground">
                            {pIdx === 0
                              ? t('models.primaryTargetLabel', { priority })
                              : t('models.fallbackTargetLabel', { n: pIdx + 1, priority })}
                          </div>
                          {group.map((tg, gIdx) => {
                            const pct = totalWeight > 0 ? Math.round((Math.max(1, tg.weight) / totalWeight) * 100) : 0;
                            return (
                              <div key={gIdx} className="space-y-0.5">
                                <div className="flex items-center justify-between gap-2 text-[11px]">
                                  <span className="truncate font-mono">{labelFor(tg.upstream_model_id)}</span>
                                  <span className="shrink-0 font-medium">{pct}%</span>
                                </div>
                                <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted" aria-hidden="true">
                                  <div className="h-full rounded-full bg-primary" style={{ width: `${Math.max(2, pct)}%` }} />
                                </div>
                              </div>
                            );
                          })}
                          {pIdx < priorities.length - 1 && (
                            <div className="pt-0.5 text-center text-[10px] text-muted-foreground">
                              ↓ {t('models.fallbackArrow')}
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                );
              })()}
            </div>
            <div className="flex items-center gap-2">
              <Switch id="vm-enabled" checked={enabled} onCheckedChange={setEnabled} />
              <Label htmlFor="vm-enabled">{t('common.enabled')}</Label>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <Button type="button" variant="outline" onClick={() => setOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button type="submit">{t('common.save')}</Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
