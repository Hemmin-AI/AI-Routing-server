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
                        <Link to={`/admin/playground?model=${encodeURIComponent(vm.name)}`}>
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
            <DialogTitle>{t('models.addModel')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleSave} className="space-y-3">
            <div>
              <Label>{t('common.name')}</Label>
              <Input required value={name} onChange={(e) => setName(e.target.value)} placeholder="claude-sonnet" />
            </div>
            <div>
              <Label>{t('models.aliases')}</Label>
              <Input
                value={aliasesText}
                onChange={(e) => setAliasesText(e.target.value)}
                placeholder={t('models.aliasesPlaceholder')}
              />
            </div>
            <div>
              <Label>{t('models.unsupportedPolicy')}</Label>
              <Select value={policy} onChange={(e) => setPolicy(e.target.value as 'error' | 'strip')}>
                <option value="error">{t('models.policyError')}</option>
                <option value="strip">{t('models.policyStrip')}</option>
              </Select>
            </div>
            <div className="space-y-2">
              <div className="flex items-center justify-between">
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
              {targets.map((tg, idx) => (
                <div key={idx} className="flex flex-wrap sm:flex-nowrap items-center gap-2">
                  <Select
                    className="flex-1 min-w-[160px]"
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
                    className="w-20"
                    title="Priority (100=1st, 200=Fallback)"
                    value={tg.priority}
                    onChange={(e) => {
                      const next = [...targets];
                      next[idx] = { ...next[idx], priority: Number(e.target.value) || 100 };
                      setTargets(next);
                    }}
                  />
                  <Input
                    type="number"
                    className="w-20"
                    title="Weight"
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
                    onClick={() => setTargets((prev) => prev.filter((_, i) => i !== idx))}
                  >
                    <Trash2 className="h-4 w-4" />
                  </Button>
                </div>
              ))}
            </div>
            <div className="flex items-center gap-2">
              <Switch checked={enabled} onCheckedChange={setEnabled} />
              <Label>{t('common.enabled')}</Label>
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
