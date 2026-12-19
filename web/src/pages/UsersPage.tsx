import React, { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Check, Coins, Copy, KeyRound, Plus, Search, ShieldOff, Ticket, Trash2, Users, X } from 'lucide-react';
import {
  api,
  APIError,
  type APIKey,
  type BalanceLedgerEntry,
  type InviteLink,
  type PolicyGroup,
  type User,
} from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost, usdToNanoUSD } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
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
import { EmptyState } from '@/components/EmptyState';

export function UsersPage({ initialTab = 'users' }: { initialTab?: 'users' | 'invites' } = {}) {
  const { t } = useTranslation();
  const { display, hasPermission } = useAuth();
  const canManageUsers = hasPermission('admin.users');
  const canManageBilling = hasPermission('admin.billing');
  const [tab, setTab] = useState<'users' | 'invites'>(initialTab);
  useEffect(() => {
    setTab(initialTab);
  }, [initialTab]);
  const [users, setUsers] = useState<User[]>([]);
  const [groups, setGroups] = useState<PolicyGroup[]>([]);
  const [invites, setInvites] = useState<InviteLink[]>([]);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [userSearch, setUserSearch] = useState('');
  const [groupFilter, setGroupFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState('');

  const [detailUser, setDetailUser] = useState<User | null>(null);
  const [detailLedger, setDetailLedger] = useState<BalanceLedgerEntry[]>([]);
  const [detailKeys, setDetailKeys] = useState<APIKey[]>([]);
  const [detailLoading, setDetailLoading] = useState(false);
  const detailReqRef = useRef(0);

  const [topupUser, setTopupUser] = useState<User | null>(null);
  const [deltaTokens, setDeltaTokens] = useState('0');
  const [deltaUSD, setDeltaUSD] = useState('0');
  const [memo, setMemo] = useState('');
  const [ledger, setLedger] = useState<BalanceLedgerEntry[]>([]);

  const [keysUser, setKeysUser] = useState<User | null>(null);
  const [userKeys, setUserKeys] = useState<APIKey[]>([]);
  const topupReqRef = useRef(0);
  const keysReqRef = useRef(0);
  const topupBusyRef = useRef(false);
  const topupIdemKeyRef = useRef('');
  const [topupSubmitting, setTopupSubmitting] = useState(false);

  const newIdempotencyKey = () => {
    try {
      if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
        return crypto.randomUUID();
      }
    } catch {
      // fall through
    }
    return `topup_${Date.now()}_${Math.random().toString(36).slice(2, 10)}`;
  };

  // Invite creation modal
  const [inviteOpen, setInviteOpen] = useState(false);
  const [invGroupID, setInvGroupID] = useState('');
  const [invTokens, setInvTokens] = useState('0');
  const [invUSD, setInvUSD] = useState('0');
  const [invEmail, setInvEmail] = useState('');
  const [invMemo, setInvMemo] = useState('');
  const [invMaxUses, setInvMaxUses] = useState('1');
  const [invExpireHours, setInvExpireHours] = useState('168');
  const [invSendEmail, setInvSendEmail] = useState(false);
  const [copiedCode, setCopiedCode] = useState('');
  const [createdInvite, setCreatedInvite] = useState<InviteLink | null>(null);

  const load = useCallback(async () => {
    try {
      const [uRes, gRes, iRes] = await Promise.all([
        api.adminUsers(),
        api.adminPolicyGroups(),
        api.adminInvites().catch(() => ({ invites: [] })),
      ]);
      setUsers(uRes.users);
      setGroups(gRes.policy_groups);
      setInvites(iRes.invites);
      const def = gRes.policy_groups.find((g) => g.is_default_group) || gRes.policy_groups[0];
      if (def) setInvGroupID((prev) => prev || def.id);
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

  const handleReset2FA = async (u: User) => {
    setError('');
    setNotice('');
    try {
      await api.resetUser2FA(u.id);
      setNotice(t('users.reset2faDone', { email: u.email }));
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Reset 2FA failed');
    }
  };

  const openTopup = async (u: User) => {
    const reqId = ++topupReqRef.current;
    topupBusyRef.current = false;
    setTopupSubmitting(false);
    topupIdemKeyRef.current = newIdempotencyKey();
    setTopupUser(u);
    setDeltaTokens('0');
    setDeltaUSD('0');
    setMemo('');
    setLedger([]);
    try {
      const res = await api.userLedger(u.id);
      if (topupReqRef.current !== reqId) return;
      setLedger(res.ledger);
    } catch {
      if (topupReqRef.current === reqId) setLedger([]);
    }
  };

  const submitTopup = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!topupUser || topupBusyRef.current) return;
    topupBusyRef.current = true;
    setTopupSubmitting(true);
    setError('');
    const targetID = topupUser.id;
    if (!topupIdemKeyRef.current) {
      topupIdemKeyRef.current = newIdempotencyKey();
    }
    try {
      await api.topUpUser(
        targetID,
        {
          delta_tokens: Math.round(Number(deltaTokens) || 0),
          delta_nano_usd: usdToNanoUSD(Number(deltaUSD) || 0),
          memo,
          idempotency_key: topupIdemKeyRef.current,
        },
        topupIdemKeyRef.current,
      );
      topupIdemKeyRef.current = '';
      setTopupUser(null);
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Top-up failed');
    } finally {
      topupBusyRef.current = false;
      setTopupSubmitting(false);
    }
  };

  const openKeys = async (u: User) => {
    const reqId = ++keysReqRef.current;
    setKeysUser(u);
    setUserKeys([]);
    try {
      const res = await api.adminUserKeys(u.id);
      if (keysReqRef.current !== reqId) return;
      setUserKeys(res.keys);
    } catch {
      if (keysReqRef.current === reqId) setUserKeys([]);
    }
  };

  const openUserDetail = async (u: User) => {
    const reqId = ++detailReqRef.current;
    setDetailUser(u);
    setDetailLedger([]);
    setDetailKeys([]);
    setDetailLoading(true);
    try {
      const [ledgerRes, keysRes] = await Promise.all([
        api.userLedger(u.id).catch(() => ({ ledger: [] })),
        canManageUsers ? api.adminUserKeys(u.id).catch(() => ({ keys: [] })) : Promise.resolve({ keys: [] }),
      ]);
      if (detailReqRef.current !== reqId) return;
      setDetailLedger(ledgerRes.ledger || []);
      setDetailKeys(keysRes.keys || []);
    } finally {
      if (detailReqRef.current === reqId) setDetailLoading(false);
    }
  };

  const closeUserDetail = () => {
    detailReqRef.current += 1;
    setDetailUser(null);
  };

  const selectedDetailUser = detailUser ? users.find((u) => u.id === detailUser.id) || detailUser : null;
  const filteredUsers = users.filter((u) => {
    if (groupFilter && u.policy_group_id !== groupFilter) return false;
    if (statusFilter === 'active' && !u.is_active) return false;
    if (statusFilter === 'disabled' && u.is_active) return false;
    const q = userSearch.trim().toLowerCase();
    if (!q) return true;
    return (
      u.email.toLowerCase().includes(q) ||
      (u.display_name || '').toLowerCase().includes(q)
    );
  });

  const handleCreateInvite = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setNotice('');
    try {
      const res = await api.createInvite({
        policy_group_id: invGroupID,
        initial_topup_tokens: canManageBilling ? Math.max(0, Math.round(Number(invTokens) || 0)) : 0,
        initial_topup_nano_usd: canManageBilling ? Math.max(0, usdToNanoUSD(Number(invUSD) || 0)) : 0,
        invited_email: invEmail.trim(),
        memo: invMemo.trim(),
        max_uses: Math.max(0, Math.round(Number(invMaxUses) || 0)),
        expires_in_hours: Math.max(0, Math.round(Number(invExpireHours) || 0)),
        send_email: invSendEmail,
      });
      setInviteOpen(false);
      setInvEmail('');
      setInvMemo('');
      setInvTokens('0');
      setInvUSD('0');
      setInvSendEmail(false);
      if (res.invite?.code) {
        setCreatedInvite(res.invite);
      }
      if (res.email_error) {
        setNotice(t('invites.createdWithEmailWarn', { error: res.email_error }));
      } else if (res.email_sent) {
        setNotice(t('invites.createdEmailSent'));
      } else {
        setNotice(t('invites.createdNotice'));
      }
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to create invite');
    }
  };

  const inviteURL = (code: string) => `${window.location.origin}/?invite=${encodeURIComponent(code)}`;

  const copyInviteURL = async (code: string) => {
    if (!code) return;
    const url = inviteURL(code);
    await navigator.clipboard.writeText(url);
    setCopiedCode(code);
    setTimeout(() => setCopiedCode(''), 2000);
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl font-bold">{t('users.title')}</h1>
        <div className="flex gap-2">
          <Button variant={tab === 'users' ? 'default' : 'outline'} size="sm" onClick={() => setTab('users')}>
            <Users className="h-4 w-4" />
            {t('users.accountsTab')}
          </Button>
          {canManageUsers && (
            <Button variant={tab === 'invites' ? 'default' : 'outline'} size="sm" onClick={() => setTab('invites')}>
              <Ticket className="h-4 w-4" />
              {t('invites.tabTitle')} ({invites.length})
            </Button>
          )}
        </div>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}
      {notice && <Alert variant="success">{notice}</Alert>}

      {tab === 'users' ? (
        <Card>
          <CardHeader>
            <CardTitle>{t('users.accountsTab')}</CardTitle>
          </CardHeader>
          <CardContent>
            {users.length === 0 ? (
              <EmptyState
                icon={<Users className="h-9 w-9" />}
                title={t('users.emptyTitle')}
                description={t('users.emptyDesc')}
              />
            ) : (
            <>
            <div className="mb-3 flex flex-wrap items-center gap-2">
              <div className="relative min-w-[200px] flex-1">
                <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
                <Input
                  className="pl-8"
                  aria-label={t('users.searchPlaceholder')}
                  placeholder={t('users.searchPlaceholder')}
                  value={userSearch}
                  onChange={(e) => setUserSearch(e.target.value)}
                />
              </div>
              <Select className="w-44" aria-label={t('users.group')} value={groupFilter} onChange={(e) => setGroupFilter(e.target.value)}>
                <option value="">{t('common.all')} ({t('users.group')})</option>
                {groups.map((g) => (
                  <option key={g.id} value={g.id}>{g.name}</option>
                ))}
              </Select>
              <Select className="w-32" aria-label={t('common.status')} value={statusFilter} onChange={(e) => setStatusFilter(e.target.value)}>
                <option value="">{t('common.all')}</option>
                <option value="active">{t('common.active')}</option>
                <option value="disabled">{t('common.disabled')}</option>
              </Select>
              <span className="text-xs text-muted-foreground">
                {filteredUsers.length} / {users.length}
              </span>
            </div>
            {filteredUsers.length === 0 ? (
              <EmptyState
                icon={<Users className="h-9 w-9" />}
                title={t('users.noSearchResults')}
                description={t('users.noSearchResultsDesc')}
                action={
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      setUserSearch('');
                      setGroupFilter('');
                      setStatusFilter('');
                    }}
                  >
                    {t('common.reset')}
                  </Button>
                }
              />
            ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('common.email')}</TableHead>
                  <TableHead>{t('users.group')}</TableHead>
                  <TableHead>{t('dashboard.topupBalance')}</TableHead>
                  <TableHead>{t('users.securityCol')}</TableHead>
                  <TableHead>{t('users.accountState')}</TableHead>
                  <TableHead>{t('common.actions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filteredUsers.map((u) => (
                  <TableRow key={u.id} className="cursor-pointer" onClick={() => void openUserDetail(u)}>
                    <TableCell>
                      <div className="font-medium">{u.display_name}</div>
                      <div className="text-xs text-muted-foreground">{u.email}</div>
                    </TableCell>
                    <TableCell onClick={(e) => e.stopPropagation()}>
                      <Select
                        className="w-44"
                        aria-label={t('users.group')}
                        disabled={!canManageUsers}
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
                    <TableCell className="text-xs">
                      <div className="flex flex-wrap items-center gap-1">
                        {u.totp_enabled ? (
                          <Badge variant="success">{t('users.totpActiveBadge')}</Badge>
                        ) : (
                          <Badge variant="outline">{t('account.totpNotRegistered')}</Badge>
                        )}
                        {u.external_idp && <Badge variant="secondary">{u.external_idp.toUpperCase()}</Badge>}
                      </div>
                    </TableCell>
                    <TableCell onClick={(e) => e.stopPropagation()}>
                      <Button variant="ghost" size="sm" disabled={!canManageUsers} onClick={() => toggleActive(u)}>
                        <Badge variant={u.is_active ? 'success' : 'destructive'} className="whitespace-nowrap">
                          {u.is_active ? t('common.active') : t('common.disabled')}
                        </Badge>
                      </Button>
                    </TableCell>
                    <TableCell className="flex flex-wrap gap-1.5" onClick={(e) => e.stopPropagation()}>
                      {canManageBilling && (
                        <Button variant="outline" size="sm" onClick={() => openTopup(u)}>
                          <Coins className="h-3.5 w-3.5" />
                          {t('users.topup')}
                        </Button>
                      )}
                      {canManageUsers && (
                        <Button
                          variant="outline"
                          size="sm"
                          onClick={() => openKeys(u)}
                          title={t('users.keys')}
                          aria-label={t('users.keys')}
                        >
                          <KeyRound className="h-3.5 w-3.5" />
                        </Button>
                      )}
                      {canManageUsers && u.totp_enabled && (
                        <Button
                          variant="outline"
                          size="sm"
                          onClick={() => handleReset2FA(u)}
                          title={t('users.reset2fa')}
                          aria-label={t('users.reset2fa')}
                        >
                          <ShieldOff className="h-3.5 w-3.5" />
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            )}
            </>
            )}
          </CardContent>
        </Card>
      ) : (
        <Card>
          <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-3">
            <div>
              <CardTitle>{t('invites.title')}</CardTitle>
              <CardDescription>{t('invites.desc')}</CardDescription>
            </div>
            {invites.length > 0 && (
              <Button onClick={() => setInviteOpen(true)}>
                <Plus className="h-4 w-4" />
                {t('invites.create')}
              </Button>
            )}
          </CardHeader>
          <CardContent>
            {createdInvite?.code && (
              <Alert variant="success" className="mb-4">
                <div className="w-full space-y-2">
                  <div className="font-medium">{t('invites.createdLinkTitle')}</div>
                  <div className="text-xs text-muted-foreground">{t('invites.createdLinkDesc')}</div>
                  <div className="flex flex-wrap items-center gap-2">
                    <Input
                      readOnly
                      value={inviteURL(createdInvite.code)}
                      className="min-w-0 flex-1 font-mono text-xs"
                      onFocus={(e) => e.currentTarget.select()}
                    />
                    <Button type="button" variant="outline" size="sm" onClick={() => copyInviteURL(createdInvite.code)}>
                      {copiedCode === createdInvite.code ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                      {copiedCode === createdInvite.code ? t('common.copied') : t('invites.copyLink')}
                    </Button>
                  </div>
                  <div className="break-all font-mono text-[11px] text-muted-foreground">
                    {inviteURL(createdInvite.code)}
                  </div>
                </div>
              </Alert>
            )}
            {invites.length === 0 ? (
              <EmptyState
                icon={<Ticket className="h-9 w-9" />}
                title={t('invites.emptyTitle')}
                description={t('invites.empty')}
                action={
                  <Button onClick={() => setInviteOpen(true)}>
                    <Plus className="h-4 w-4" />
                    {t('invites.create')}
                  </Button>
                }
              />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('invites.codeCol')}</TableHead>
                    <TableHead>{t('users.group')}</TableHead>
                    <TableHead>{t('invites.initialCreditCol')}</TableHead>
                    <TableHead>{t('invites.usageCol')}</TableHead>
                    <TableHead>{t('invites.expiresCol')}</TableHead>
                    <TableHead>{t('common.actions')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {invites.map((inv) => {
                    const revoked = Boolean(inv.revoked_at);
                    const exhausted = inv.max_uses > 0 && inv.used_count >= inv.max_uses;
                    return (
                      <TableRow key={inv.id}>
                        <TableCell className="text-xs">
                          <div className="font-mono font-medium">
                            {inv.code || <span className="text-muted-foreground">{t('invites.codeHidden')}</span>}
                          </div>
                          {inv.invited_email && <div className="text-muted-foreground">{inv.invited_email}</div>}
                          {inv.memo && <div className="text-muted-foreground">{inv.memo}</div>}
                        </TableCell>
                        <TableCell className="text-xs">{inv.policy_group_name || '-'}</TableCell>
                        <TableCell className="text-xs">
                          {formatTokens(inv.initial_topup_tokens)} tok · {formatCost(inv.initial_topup_nano_usd, display)}
                        </TableCell>
                        <TableCell className="text-xs">
                          {inv.used_count} / {inv.max_uses === 0 ? t('common.unlimited') : inv.max_uses}
                          {revoked && <Badge variant="destructive" className="ml-1.5">{t('common.revoked')}</Badge>}
                          {!revoked && exhausted && <Badge variant="secondary" className="ml-1.5">{t('invites.usedUp')}</Badge>}
                        </TableCell>
                        <TableCell className="text-xs text-muted-foreground">
                          {inv.expires_at ? formatDateTime(inv.expires_at) : t('common.unlimited')}
                        </TableCell>
                        <TableCell className="flex gap-1.5">
                          {!revoked && !exhausted && inv.code && (
                            <Button variant="outline" size="sm" onClick={() => copyInviteURL(inv.code)}>
                              {copiedCode === inv.code ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                              {copiedCode === inv.code ? t('common.copied') : t('invites.copyLink')}
                            </Button>
                          )}
                          {!revoked && (
                            <Button
                              variant="destructive"
                              size="sm"
                              aria-label={t('common.delete')}
                              title={t('common.delete')}
                              onClick={async () => {
                                await api.revokeInvite(inv.id);
                                await load();
                              }}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          )}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            )}
          </CardContent>
        </Card>
      )}

      {selectedDetailUser && (
        <div className="fixed inset-0 z-50 flex justify-end">
          <div className="fixed inset-0 bg-black/50 backdrop-blur-sm" onClick={closeUserDetail} />
          <aside
            role="dialog"
            aria-modal="true"
            aria-label={t('users.detailTitle')}
            className="relative z-10 flex h-full w-full max-w-md flex-col border-l bg-card shadow-xl"
          >
            <div className="flex items-start justify-between gap-3 border-b p-4">
              <div className="min-w-0">
                <div className="font-semibold truncate">{selectedDetailUser.display_name}</div>
                <div className="text-xs text-muted-foreground truncate">{selectedDetailUser.email}</div>
                <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                  <Badge variant={selectedDetailUser.is_active ? 'success' : 'destructive'}>
                    {selectedDetailUser.is_active ? t('common.active') : t('common.disabled')}
                  </Badge>
                  {selectedDetailUser.totp_enabled ? (
                    <Badge variant="success">{t('users.totpActiveBadge')}</Badge>
                  ) : (
                    <Badge variant="outline">{t('account.totpNotRegistered')}</Badge>
                  )}
                </div>
              </div>
              <Button variant="ghost" size="icon" aria-label={t('common.close')} onClick={closeUserDetail}>
                <X className="h-4 w-4" />
              </Button>
            </div>
            <div className="flex-1 space-y-4 overflow-y-auto p-4 text-sm">
              <div className="space-y-1.5">
                <Label htmlFor="detail-user-group">{t('users.group')}</Label>
                <Select
                  id="detail-user-group"
                  disabled={!canManageUsers}
                  value={selectedDetailUser.policy_group_id}
                  onChange={(e) => void changeGroup(selectedDetailUser, e.target.value)}
                >
                  {groups.map((g) => (
                    <option key={g.id} value={g.id}>{g.name}</option>
                  ))}
                </Select>
              </div>
              <div className="grid grid-cols-2 gap-3 text-xs">
                <div className="rounded-md border p-3">
                  <div className="text-muted-foreground">{t('dashboard.topupBalance')}</div>
                  <div className="mt-1 font-medium">{formatCost(selectedDetailUser.topup_nano_usd || 0, display)}</div>
                  <div className="text-muted-foreground">{formatTokens(selectedDetailUser.topup_tokens)} tok</div>
                </div>
                <div className="rounded-md border p-3">
                  <div className="text-muted-foreground">{t('account.authMethod')}</div>
                  <div className="mt-1 font-medium">
                    {selectedDetailUser.external_idp
                      ? `${selectedDetailUser.external_idp.toUpperCase()} SSO`
                      : t('account.authMethodPassword')}
                  </div>
                </div>
              </div>
              <div className="flex flex-wrap gap-2">
                {canManageUsers && (
                  <Button variant="outline" size="sm" onClick={() => void toggleActive(selectedDetailUser)}>
                    {selectedDetailUser.is_active ? t('users.disableAccount') : t('users.enableAccount')}
                  </Button>
                )}
                {canManageBilling && (
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      const target = selectedDetailUser;
                      closeUserDetail();
                      void openTopup(target);
                    }}
                  >
                    <Coins className="h-3.5 w-3.5" />
                    {t('users.topup')}
                  </Button>
                )}
                {canManageUsers && (
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      const target = selectedDetailUser;
                      closeUserDetail();
                      void openKeys(target);
                    }}
                  >
                    <KeyRound className="h-3.5 w-3.5" />
                    {t('users.keys')}
                  </Button>
                )}
                {canManageUsers && selectedDetailUser.totp_enabled && (
                  <Button variant="outline" size="sm" onClick={() => void handleReset2FA(selectedDetailUser)}>
                    <ShieldOff className="h-3.5 w-3.5" />
                    {t('users.reset2fa')}
                  </Button>
                )}
              </div>
              {detailLoading ? (
                <div className="text-xs text-muted-foreground">{t('common.loading')}</div>
              ) : (
                <>
                  <div className="space-y-1.5">
                    <div className="text-xs font-semibold">{t('users.ledger')}</div>
                    {detailLedger.length === 0 ? (
                      <p className="text-xs text-muted-foreground">{t('users.noLedger')}</p>
                    ) : (
                      <div className="max-h-44 space-y-1 overflow-y-auto text-xs">
                        {detailLedger.slice(0, 20).map((l) => (
                          <div key={l.id} className="flex items-center justify-between gap-2 border-b pb-1">
                            <span className="min-w-0 truncate">
                              {l.delta_tokens !== 0
                                ? `${l.delta_tokens > 0 ? '+' : ''}${formatTokens(l.delta_tokens)} tok `
                                : ''}
                              {l.delta_nano_usd !== 0
                                ? `${l.delta_nano_usd > 0 ? '+' : ''}${formatCost(l.delta_nano_usd, display)}`
                                : ''}
                              {l.memo ? ` (${l.memo})` : ''}
                            </span>
                            <span className="shrink-0 text-muted-foreground">{formatDateTime(l.created_at)}</span>
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                  <div className="space-y-1.5">
                    <div className="text-xs font-semibold">{t('users.keys')}</div>
                    {detailKeys.length === 0 ? (
                      <p className="text-xs text-muted-foreground">{t('users.noKeys')}</p>
                    ) : (
                      <div className="space-y-1 text-xs">
                        {detailKeys.map((k) => (
                          <div key={k.id} className="flex items-center justify-between gap-2 rounded border px-2 py-1.5">
                            <div className="min-w-0">
                              <div className="truncate font-medium">{k.name}</div>
                              <div className="font-mono text-muted-foreground">{k.key_prefix}…</div>
                            </div>
                            <Badge variant={k.status === 'active' ? 'success' : 'secondary'}>
                              {k.status === 'active' ? t('common.active') : t('common.revoked')}
                            </Badge>
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                </>
              )}
            </div>
          </aside>
        </div>
      )}

      <Dialog
        open={Boolean(topupUser)}
        onOpenChange={(o) => {
          if (!o) {
            topupReqRef.current += 1;
            topupBusyRef.current = false;
            topupIdemKeyRef.current = '';
            setTopupSubmitting(false);
            setTopupUser(null);
          }
        }}
      >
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
              <Button type="submit" disabled={topupSubmitting}>
                {topupSubmitting ? t('common.loading') : t('common.save')}
              </Button>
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

      <Dialog
        open={Boolean(keysUser)}
        onOpenChange={(o) => {
          if (!o) {
            keysReqRef.current += 1;
            setKeysUser(null);
          }
        }}
      >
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
                      const targetID = keysUser.id;
                      const reqId = ++keysReqRef.current;
                      await api.adminRevokeUserKey(targetID, k.id);
                      const res = await api.adminUserKeys(targetID);
                      if (keysReqRef.current !== reqId) return;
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

      <Dialog open={inviteOpen} onOpenChange={setInviteOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('invites.create')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleCreateInvite} className="space-y-3">
            <div>
              <Label>{t('invites.preassignGroup')}</Label>
              <Select value={invGroupID} onChange={(e) => setInvGroupID(e.target.value)}>
                {groups.map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name} ({g.slug})
                  </option>
                ))}
              </Select>
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div>
                <Label>{t('invites.initialTokens')}</Label>
                <Input
                  type="number"
                  min="0"
                  value={canManageBilling ? invTokens : '0'}
                  onChange={(e) => setInvTokens(e.target.value)}
                  disabled={!canManageBilling}
                />
              </div>
              <div>
                <Label>{t('invites.initialUSD')}</Label>
                <Input
                  type="number"
                  min="0"
                  step="0.01"
                  value={canManageBilling ? invUSD : '0'}
                  onChange={(e) => setInvUSD(e.target.value)}
                  disabled={!canManageBilling}
                />
              </div>
            </div>
            {!canManageBilling && (
              <p className="text-xs text-muted-foreground">{t('invites.billingPermissionNote')}</p>
            )}
            <div className="grid grid-cols-2 gap-3">
              <div>
                <Label>{t('invites.maxUses')}</Label>
                <Input type="number" min="0" value={invMaxUses} onChange={(e) => setInvMaxUses(e.target.value)} />
              </div>
              <div>
                <Label>{t('invites.expireHours')}</Label>
                <Input type="number" min="0" value={invExpireHours} onChange={(e) => setInvExpireHours(e.target.value)} />
              </div>
            </div>
            <div>
              <Label>{t('invites.targetEmail')}</Label>
              <Input
                type="email"
                value={invEmail}
                onChange={(e) => setInvEmail(e.target.value)}
                placeholder="employee@company.com"
              />
            </div>
            <div>
              <Label>{t('common.memo')}</Label>
              <Input value={invMemo} onChange={(e) => setInvMemo(e.target.value)} placeholder="New hire onboarding" />
            </div>
            {invEmail.trim() && (
              <div className="flex items-center gap-2">
                <Switch checked={invSendEmail} onCheckedChange={setInvSendEmail} />
                <Label className="text-xs">{t('invites.sendViaSMTP')}</Label>
              </div>
            )}
            <div className="flex justify-end gap-2 pt-2">
              <Button type="button" variant="outline" onClick={() => setInviteOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button type="submit">{t('common.create')}</Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
