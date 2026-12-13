import React, { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Check, Copy, Plus, Trash2 } from 'lucide-react';
import { api, APIError, type APIKey } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost, usdToNanoUSD } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';

export function ApiKeysPage() {
  const { t } = useTranslation();
  const { display } = useAuth();
  const [keys, setKeys] = useState<APIKey[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState('');
  const [forcedModel, setForcedModel] = useState('');
  const [subMode, setSubMode] = useState<'none' | 'tokens' | 'usd'>('none');
  const [subValueStr, setSubValueStr] = useState('0');
  const [rawCreatedKey, setRawCreatedKey] = useState('');
  const [copied, setCopied] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.myKeys();
      setKeys(res.keys);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to load keys');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    let val = 0;
    if (subMode === 'tokens') val = Math.max(0, Math.round(Number(subValueStr) || 0));
    if (subMode === 'usd') val = Math.max(0, usdToNanoUSD(Number(subValueStr) || 0));

    try {
      const res = await api.createMyKey({
        name,
        forced_model: forcedModel.trim(),
        sub_limit_mode: subMode,
        sub_limit_value: val,
      });
      setCreateOpen(false);
      setName('');
      setForcedModel('');
      setSubMode('none');
      setSubValueStr('0');
      setRawCreatedKey(res.raw_key);
      setCopied(false);
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to create key');
    }
  };

  const handleRevoke = async (id: string) => {
    try {
      await api.revokeMyKey(id);
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to revoke key');
    }
  };

  const copyRawKey = async () => {
    await navigator.clipboard.writeText(rawCreatedKey);
    setCopied(true);
  };

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold">{t('keys.title')}</h1>
          <p className="text-sm text-muted-foreground mt-1">{t('keys.desc')}</p>
        </div>
        <Button onClick={() => setCreateOpen(true)}>
          <Plus className="h-4 w-4" />
          {t('keys.issue')}
        </Button>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}

      <Card>
        <CardHeader>
          <CardTitle>{t('keys.title')}</CardTitle>
          <CardDescription>{keys.length} keys</CardDescription>
        </CardHeader>
        <CardContent>
          {loading ? (
            <div className="text-sm text-muted-foreground">{t('common.loading')}</div>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('keys.keyName')}</TableHead>
                  <TableHead>{t('keys.prefix')}</TableHead>
                  <TableHead>{t('keys.forcedModel')}</TableHead>
                  <TableHead>{t('common.status')}</TableHead>
                  <TableHead>{t('keys.subLimitMode')}</TableHead>
                  <TableHead>{t('keys.usage')}</TableHead>
                  <TableHead>{t('common.lastUsed')}</TableHead>
                  <TableHead>{t('common.actions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {keys.map((k) => (
                  <TableRow key={k.id}>
                    <TableCell className="font-medium">{k.name}</TableCell>
                    <TableCell className="font-mono text-xs">{k.key_prefix}…</TableCell>
                    <TableCell className="text-xs">
                      {k.forced_model ? (
                        <Badge variant="outline" className="font-mono">
                          {k.forced_model}
                        </Badge>
                      ) : (
                        <span className="text-muted-foreground">{t('common.none')}</span>
                      )}
                    </TableCell>
                    <TableCell>
                      <Badge variant={k.status === 'active' ? 'success' : 'secondary'}>
                        {k.status === 'active' ? t('common.active') : t('common.revoked')}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-xs">
                      {k.sub_limit_mode === 'none'
                        ? t('common.none')
                        : k.sub_limit_mode === 'tokens'
                          ? `${formatTokens(k.sub_limit_value)} tok`
                          : formatCost(k.sub_limit_value, display)}
                    </TableCell>
                    <TableCell className="text-xs">
                      {formatTokens(k.used_tokens)} tok · {formatCost(k.used_nano_usd, display)}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {formatDateTime(k.last_used_at)}
                    </TableCell>
                    <TableCell>
                      {k.status === 'active' && (
                        <Button variant="destructive" size="sm" onClick={() => handleRevoke(k.id)}>
                          <Trash2 className="h-3.5 w-3.5" />
                          {t('common.revoke')}
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('keys.issue')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleCreate} className="space-y-4">
            <div className="space-y-1.5">
              <Label>{t('keys.keyName')}</Label>
              <Input
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={t('keys.keyNamePlaceholder')}
              />
            </div>
            <div className="space-y-1.5">
              <Label>{t('keys.forcedModel')}</Label>
              <Input
                value={forcedModel}
                onChange={(e) => setForcedModel(e.target.value)}
                placeholder={t('keys.forcedModelPlaceholder')}
              />
              <p className="text-xs text-muted-foreground">{t('keys.forcedModelDesc')}</p>
            </div>
            <div className="space-y-1.5">
              <Label>{t('keys.subLimitMode')}</Label>
              <Select value={subMode} onChange={(e) => setSubMode(e.target.value as 'none' | 'tokens' | 'usd')}>
                <option value="none">{t('common.none')}</option>
                <option value="tokens">{t('common.tokens')}</option>
                <option value="usd">USD ($)</option>
              </Select>
            </div>
            {subMode !== 'none' && (
              <div className="space-y-1.5">
                <Label>{t('keys.subLimitValue')}</Label>
                <Input
                  type="number"
                  step={subMode === 'usd' ? '0.01' : '1'}
                  min="0"
                  value={subValueStr}
                  onChange={(e) => setSubValueStr(e.target.value)}
                />
              </div>
            )}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button type="submit">{t('common.create')}</Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={Boolean(rawCreatedKey)} onOpenChange={(o) => !o && setRawCreatedKey('')}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('keys.createdTitle')}</DialogTitle>
          </DialogHeader>
          <Alert variant="warning">{t('keys.createdNotice')}</Alert>
          <div className="mt-3 flex items-center gap-2">
            <Input readOnly value={rawCreatedKey} className="font-mono text-xs" />
            <Button type="button" variant="outline" onClick={copyRawKey}>
              {copied ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
              {copied ? t('common.copied') : t('common.copy')}
            </Button>
          </div>
          <div className="mt-4 flex justify-end">
            <Button onClick={() => setRawCreatedKey('')}>{t('common.close')}</Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
