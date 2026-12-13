import React, { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Coins, KeyRound } from 'lucide-react';
import { api, APIError, type APIKey, type BalanceLedgerEntry, type PolicyGroup, type User } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost, usdToNanoUSD } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';

export function UsersPage() {
  const { t } = useTranslation();
  const { display } = useAuth();
  const [users, setUsers] = useState<User[]>([]);
  const [groups, setGroups] = useState<PolicyGroup[]>([]);
  const [error, setError] = useState('');

  const [topupUser, setTopupUser] = useState<User | null>(null);
  const [deltaTokens, setDeltaTokens] = useState('0');
  const [deltaUSD, setDeltaUSD] = useState('0');
  const [memo, setMemo] = useState('');
  const [ledger, setLedger] = useState<BalanceLedgerEntry[]>([]);

  const [keysUser, setKeysUser] = useState<User | null>(null);
  const [userKeys, setUserKeys] = useState<APIKey[]>([]);

  const load = useCallback(async () => {
    try {
      const [uRes, gRes] = await Promise.all([api.adminUsers(), api.adminPolicyGroups()]);
      setUsers(uRes.users);
      setGroups(gRes.policy_groups);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to load users');
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const changeGroup = async (u: User, groupID: string) => {
    setError('');
    try {
      await api.updateAdminUser(u.id, { policy_group_id: groupID, is_active: u.is_active });
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Update failed');
    }
  };

  const toggleActive = async (u: User) => {
    setError('');
    try {
      await api.updateAdminUser(u.id, { policy_group_id: u.policy_group_id, is_active: !u.is_active });
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Update failed');
    }
  };

  const openTopup = async (u: User) => {
    setTopupUser(u);
    setDeltaTokens('0');
    setDeltaUSD('0');
    setMemo('');
    try {
      const res = await api.userLedger(u.id);
      setLedger(res.ledger);
    } catch {
      setLedger([]);
    }
  };

  const submitTopup = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!topupUser) return;
    setError('');
    try {
      await api.topUpUser(topupUser.id, {
        delta_tokens: Math.round(Number(deltaTokens) || 0),
        delta_nano_usd: usdToNanoUSD(Number(deltaUSD) || 0),
        memo,
      });
      setTopupUser(null);
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Top-up failed');
    }
  };

  const openKeys = async (u: User) => {
    setKeysUser(u);
    const res = await api.adminUserKeys(u.id);
    setUserKeys(res.keys);
  };

  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-bold">{t('users.title')}</h1>

      {error && <Alert variant="destructive">{error}</Alert>}

      <Card>
        <CardHeader>
          <CardTitle>{t('users.title')}</CardTitle>
        </CardHeader>
        <CardContent>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('common.email')}</TableHead>
                <TableHead>{t('users.group')}</TableHead>
                <TableHead>{t('dashboard.topupBalance')}</TableHead>
                <TableHead>{t('users.accountState')}</TableHead>
                <TableHead>{t('common.actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {users.map((u) => (
                <TableRow key={u.id}>
                  <TableCell>
                    <div className="font-medium">{u.display_name}</div>
                    <div className="text-xs text-muted-foreground">{u.email}</div>
                  </TableCell>
                  <TableCell>
                    <Select
                      className="w-44"
                      value={u.policy_group_id}
                      onChange={(e) => changeGroup(u, e.target.value)}
                    >
                      {groups.map((g) => (
                        <option key={g.id} value={g.id}>
                          {g.name}
                        </option>
                      ))}
                    </Select>
                  </TableCell>
                  <TableCell className="text-xs">
                    <div>{formatCost(u.topup_nano_usd || 0, display)}</div>
                    <div className="text-muted-foreground">{formatTokens(u.topup_tokens)} tok</div>
                  </TableCell>
                  <TableCell>
                    <Button variant="ghost" size="sm" onClick={() => toggleActive(u)}>
                      <Badge variant={u.is_active ? 'success' : 'destructive'}>
                        {u.is_active ? t('common.active') : t('common.disabled')}
                      </Badge>
                    </Button>
                  </TableCell>
                  <TableCell className="flex gap-1.5">
                    <Button variant="outline" size="sm" onClick={() => openTopup(u)}>
                      <Coins className="h-3.5 w-3.5" />
                      {t('users.topup')}
                    </Button>
                    <Button variant="outline" size="sm" onClick={() => openKeys(u)}>
                      <KeyRound className="h-3.5 w-3.5" />
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      <Dialog open={Boolean(topupUser)} onOpenChange={(o) => !o && setTopupUser(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {t('users.topup')} — {topupUser?.email}
            </DialogTitle>
          </DialogHeader>
          <form onSubmit={submitTopup} className="space-y-3">
            <div className="grid grid-cols-2 gap-3">
              <div>
                <Label>{t('users.deltaTokens')}</Label>
                <Input type="number" value={deltaTokens} onChange={(e) => setDeltaTokens(e.target.value)} />
              </div>
              <div>
                <Label>{t('users.deltaUsd')}</Label>
                <Input type="number" step="0.01" value={deltaUSD} onChange={(e) => setDeltaUSD(e.target.value)} />
              </div>
            </div>
            <div>
              <Label>{t('common.memo')}</Label>
              <Input value={memo} onChange={(e) => setMemo(e.target.value)} placeholder="Monthly team credit" />
            </div>
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => setTopupUser(null)}>
                {t('common.cancel')}
              </Button>
              <Button type="submit">{t('common.save')}</Button>
            </div>
          </form>

          {ledger.length > 0 && (
            <div className="mt-4 border-t pt-3">
              <div className="text-xs font-semibold mb-2">{t('users.ledger')}</div>
              <div className="space-y-1.5 max-h-40 overflow-y-auto text-xs">
                {ledger.map((l) => (
                  <div key={l.id} className="flex justify-between border-b pb-1">
                    <span>
                      {l.delta_tokens !== 0 ? `${l.delta_tokens > 0 ? '+' : ''}${formatTokens(l.delta_tokens)} tok ` : ''}
                      {l.delta_nano_usd !== 0 ? `${l.delta_nano_usd > 0 ? '+' : ''}${formatCost(l.delta_nano_usd, display)}` : ''}
                      {l.memo ? ` (${l.memo})` : ''}
                    </span>
                    <span className="text-muted-foreground">{formatDateTime(l.created_at)}</span>
                  </div>
                ))}
              </div>
            </div>
          )}
        </DialogContent>
      </Dialog>

      <Dialog open={Boolean(keysUser)} onOpenChange={(o) => !o && setKeysUser(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {t('users.keys')} — {keysUser?.email}
            </DialogTitle>
          </DialogHeader>
          <div className="space-y-2 text-xs">
            {userKeys.map((k) => (
              <div key={k.id} className="flex items-center justify-between border rounded p-2">
                <div>
                  <div className="font-medium">{k.name}</div>
                  <div className="font-mono text-muted-foreground">{k.key_prefix}…</div>
                </div>
                {k.status === 'active' ? (
                  <Button
                    variant="destructive"
                    size="sm"
                    onClick={async () => {
                      if (!keysUser) return;
                      await api.adminRevokeUserKey(keysUser.id, k.id);
                      const res = await api.adminUserKeys(keysUser.id);
                      setUserKeys(res.keys);
                    }}
                  >
                    {t('common.revoke')}
                  </Button>
                ) : (
                  <Badge variant="secondary">{t('common.revoked')}</Badge>
                )}
              </div>
            ))}
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
