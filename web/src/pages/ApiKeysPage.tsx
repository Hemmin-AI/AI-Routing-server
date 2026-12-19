import React, { useCallback, useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ArrowRight, BookOpen, Check, Copy, KeyRound, MessageSquare, Pencil, Plus, Trash2 } from 'lucide-react';
import { api, APIError, type APIKey, type UserProviderKey } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost, usdToNanoUSD } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { formatAdapterLabel, formatAuthTypeLabel } from '@/lib/labels';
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

const BYOK_ADAPTERS = [
  'openai_chat',
  'openai_responses',
  'anthropic_messages',
  'gemini_native',
  'openai_embeddings',
  'gemini_embeddings',
];

const BYOK_DEFAULT_URLS: Record<string, string> = {
  openai_chat: 'https://api.openai.com',
  openai_responses: 'https://api.openai.com',
  openai_embeddings: 'https://api.openai.com',
  anthropic_messages: 'https://api.anthropic.com',
  gemini_native: 'https://generativelanguage.googleapis.com',
  gemini_embeddings: 'https://generativelanguage.googleapis.com',
};

export function ApiKeysPage() {
  const { t } = useTranslation();
  const { display, byokEnabled, byokSystemEnabled, hasPermission } = useAuth();
  const hasBYOKPerm = hasPermission('self.byok');
  const hasRouterPerm = hasPermission('self.keys');
  const canPlayground = hasPermission('self.playground');
  const canViewUsage = hasPermission('self.usage');
  const canManageSettings = hasPermission('admin.settings');
  const canManageGroups = hasPermission('admin.groups');
  const baseUrl = window.location.origin;
  const [searchParams, setSearchParams] = useSearchParams();
  const rawTab = searchParams.get('tab');
  const tab: 'router' | 'byok' =
    rawTab === 'byok' ? 'byok' : rawTab === 'router' ? 'router' : hasRouterPerm ? 'router' : byokEnabled ? 'byok' : 'router';
  const applyTab = (next: 'router' | 'byok') => {
    setSearchParams(next === 'byok' ? { tab: 'byok' } : {}, { replace: true });
  };
  const showRouterTab = hasRouterPerm || tab === 'router';
  const showByokTab = byokEnabled || tab === 'byok';
  const [keys, setKeys] = useState<APIKey[]>([]);
  const [byokKeys, setByokKeys] = useState<UserProviderKey[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [allowedModels, setAllowedModels] = useState<string[]>([]);
  const [copiedBase, setCopiedBase] = useState(false);

  // Router key dialog
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState('');
  const [forcedModel, setForcedModel] = useState('');
  const [byokMode, setByokMode] = useState<'auto' | 'shared_only' | 'byok_only'>('auto');
  const [subMode, setSubMode] = useState<'none' | 'tokens' | 'usd'>('none');
  const [subTokensInput, setSubTokensInput] = useState('1000');
  const [subUsdInput, setSubUsdInput] = useState('10');
  const [createError, setCreateError] = useState('');
  const [rawCreatedKey, setRawCreatedKey] = useState('');
  const [copied, setCopied] = useState(false);

  // BYOK dialog
  const [byokOpen, setByokOpen] = useState(false);
  const [editingBYOK, setEditingBYOK] = useState<UserProviderKey | null>(null);
  const [bName, setBName] = useState('');
  const [bAdapter, setBAdapter] = useState('openai_chat');
  const [bBaseURL, setBBaseURL] = useState('https://api.openai.com');
  const [bAuthType, setBAuthType] = useState<'api_key' | 'custom_header'>('api_key');
  const [bApiKey, setBApiKey] = useState('');
  const [bHeaderName, setBHeaderName] = useState('');
  const [bHeaderValue, setBHeaderValue] = useState('');
  const [bModelsText, setBModelsText] = useState('');
  const [bPrefer, setBPrefer] = useState(true);
  const [bEnabled, setBEnabled] = useState(true);

  const subValueStr = subMode === 'usd' ? subUsdInput : subTokensInput;
  const updateSubValue = (v: string) => {
    if (subMode === 'usd') setSubUsdInput(v);
    else setSubTokensInput(v);
  };
  const subNum = Number(subValueStr);
  const subUsdFormatValid = /^\d+(\.\d{1,2})?$/.test(subValueStr.trim());
  const subValueInvalid =
    subMode !== 'none' &&
    (subValueStr.trim() === '' ||
      !Number.isFinite(subNum) ||
      (subMode === 'tokens'
        ? !Number.isInteger(subNum) || subNum < 1
        : !subUsdFormatValid || subNum < 0.01));

  const resetCreateForm = () => {
    setName('');
    setForcedModel('');
    setByokMode('auto');
    setSubMode('none');
    setSubTokensInput('1000');
    setSubUsdInput('10');
    setCreateError('');
  };
  const openCreateDialog = () => {
    resetCreateForm();
    setCreateOpen(true);
  };
  const closeCreateDialog = () => {
    setCreateOpen(false);
    resetCreateForm();
  };

  const load = useCallback(async () => {
    setLoading(true);
    try {
      if (hasRouterPerm) {
        const kRes = await api.myKeys();
        setKeys(kRes.keys);
      } else {
        setKeys([]);
      }
      if (byokEnabled) {
        try {
          const bRes = await api.myBYOK();
          setByokKeys(bRes.byok_keys);
        } catch {
          setByokKeys([]);
        }
      } else {
        setByokKeys([]);
      }
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to load keys');
    } finally {
      setLoading(false);
    }
  }, [byokEnabled, hasRouterPerm]);

  useEffect(() => {
    load();
  }, [load]);

  useEffect(() => {
    let active = true;
    (async () => {
      try {
        let loaded = false;
        if (canViewUsage) {
          try {
            const res = await api.myUsage();
            if (active) setAllowedModels(res.allowed_models || []);
            loaded = true;
          } catch {
            loaded = false;
          }
        }
        if (!loaded && canPlayground) {
          const res = await api.myPlaygroundModels();
          if (active) setAllowedModels((res.models || []).map((m) => m.name));
          loaded = true;
        }
        if (!loaded && active) {
          setAllowedModels([]);
        }
      } catch {
        if (active) setAllowedModels([]);
      }
    })();
    return () => {
      active = false;
    };
  }, [canPlayground, canViewUsage]);

  const copyBaseURL = async () => {
    try {
      await navigator.clipboard.writeText(baseUrl);
      setCopiedBase(true);
      window.setTimeout(() => setCopiedBase(false), 2000);
    } catch {
      // ignore clipboard failures
    }
  };

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setCreateError('');
    if (subValueInvalid) {
      setCreateError(
        subMode === 'tokens'
          ? t('keys.subLimitInvalidTokensError')
          : t('keys.subLimitInvalidUsdError'),
      );
      return;
    }
    let val = 0;
    if (subMode === 'tokens') val = Math.round(subNum);
    if (subMode === 'usd') val = usdToNanoUSD(subNum);

    try {
      const res = await api.createMyKey({
        name,
        forced_model: forcedModel.trim(),
        byok_mode: byokEnabled ? byokMode : 'shared_only',
        sub_limit_mode: subMode,
        sub_limit_value: val,
      });
      setRawCreatedKey(res.raw_key);
      setCopied(false);
      closeCreateDialog();
      await load();
    } catch (err) {
      setCreateError(err instanceof APIError ? err.message : 'Failed to create key');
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

  const openNewBYOK = () => {
    setEditingBYOK(null);
    setBName('');
    setBAdapter('openai_chat');
    setBBaseURL('https://api.openai.com');
    setBAuthType('api_key');
    setBApiKey('');
    setBHeaderName('');
    setBHeaderValue('');
    setBModelsText('');
    setBPrefer(true);
    setBEnabled(true);
    setByokOpen(true);
  };

  const openEditBYOK = (k: UserProviderKey) => {
    setEditingBYOK(k);
    setBName(k.name);
    setBAdapter(k.adapter_type);
    setBBaseURL(k.base_url);
    setBAuthType(k.auth_type);
    setBApiKey('');
    setBHeaderName('');
    setBHeaderValue('');
    setBModelsText((k.allowed_models || []).join(', '));
    setBPrefer(k.prefer_byok);
    setBEnabled(k.enabled);
    setByokOpen(true);
  };

  const handleSaveBYOK = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    const allowedModels = bModelsText
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    const payload: Record<string, unknown> = {
      name: bName,
      adapter_type: bAdapter,
      base_url: bBaseURL,
      auth_type: bAuthType,
      allowed_models: allowedModels,
      prefer_byok: bPrefer,
      enabled: bEnabled,
    };
    if (bAuthType === 'api_key' && bApiKey.trim()) {
      payload.api_key = bApiKey.trim();
    } else if (bAuthType === 'custom_header' && (bHeaderName.trim() || bHeaderValue.trim())) {
      payload.header_name = bHeaderName.trim();
      payload.header_value = bHeaderValue.trim();
    }
    try {
      if (editingBYOK) {
        await api.updateBYOK(editingBYOK.id, payload);
      } else {
        await api.createBYOK(payload);
      }
      setByokOpen(false);
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save BYOK key');
    }
  };

  const copyRawKey = async () => {
    await navigator.clipboard.writeText(rawCreatedKey);
    setCopied(true);
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl sm:text-2xl font-bold break-keep">{t('keys.title')}</h1>
          <p className="text-sm text-muted-foreground mt-1">{byokEnabled ? t('keys.desc') : t('keys.descRouterOnly')}</p>
        </div>
        {showRouterTab && showByokTab && (
          <div className="flex flex-wrap gap-2" role="tablist" aria-label={t('keys.title')}>
            {showRouterTab && (
              <Button
                variant={tab === 'router' ? 'default' : 'outline'}
                size="sm"
                role="tab"
                aria-selected={tab === 'router'}
                onClick={() => applyTab('router')}
              >
                <KeyRound className="h-4 w-4" />
                {t('keys.routerKeysTab')}
              </Button>
            )}
            {showByokTab && (
              <Button
                variant={tab === 'byok' ? 'default' : 'outline'}
                size="sm"
                role="tab"
                aria-selected={tab === 'byok'}
                onClick={() => applyTab('byok')}
              >
                {t('byok.tabTitle')}
              </Button>
            )}
          </div>
        )}
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}

      {tab === 'router' && hasRouterPerm && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <BookOpen className="h-4 w-4 text-primary" />
              {t('keys.connectCardTitle')}
            </CardTitle>
            <CardDescription>{t('keys.connectCardDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3 text-xs">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-muted-foreground">Base URL</span>
              <code className="min-w-0 flex-1 truncate rounded bg-muted px-2 py-1 font-mono">{baseUrl}</code>
              <Button
                type="button"
                variant="outline"
                size="sm"
                aria-label={t('keys.copyBaseUrl')}
                onClick={() => void copyBaseURL()}
              >
                {copiedBase ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                {copiedBase ? t('common.copied') : t('common.copy')}
              </Button>
            </div>
            <div className="grid gap-1 rounded-md border bg-muted/20 p-2 font-mono text-[11px]">
              <div className="flex items-center justify-between gap-2">
                <span className="font-sans text-muted-foreground">OpenAI / Codex CLI / OpenWebUI</span>
                <span className="truncate">{baseUrl}/v1</span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="font-sans text-muted-foreground">Claude Code (Anthropic)</span>
                <span className="truncate">{baseUrl}</span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="font-sans text-muted-foreground">Gemini CLI / GenAI SDK</span>
                <span className="truncate">{baseUrl}</span>
              </div>
            </div>
            <div className="flex flex-wrap gap-2">
              <Button asChild variant="outline" size="sm">
                <Link to="/connect">
                  {t('keys.openConnectGuide')}
                  <ArrowRight className="h-3.5 w-3.5" />
                </Link>
              </Button>
              {canPlayground && (
                <Button asChild variant="outline" size="sm">
                  <Link to="/playground">
                    <MessageSquare className="h-3.5 w-3.5" />
                    {t('keys.openPlayground')}
                  </Link>
                </Button>
              )}
            </div>
            {canPlayground && (
              <p className="text-[11px] text-muted-foreground">{t('keys.playgroundNoKeyNotice')}</p>
            )}
            {allowedModels.length > 0 && (
              <div className="space-y-1.5">
                <div className="text-[11px] font-medium text-muted-foreground">{t('keys.availableModels')}</div>
                <div className="flex flex-wrap gap-1.5">
                  {allowedModels.map((m) => (
                    <Badge key={m} variant="outline" className="font-mono text-[11px]">
                      {m}
                    </Badge>
                  ))}
                </div>
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {tab === 'router' ? (
        <Card>
          <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-3">
            <div>
              <CardTitle>{t('keys.routerKeysTab')}</CardTitle>
              <CardDescription>{t('keys.keyCount', { count: keys.length })}</CardDescription>
            </div>
            {hasRouterPerm && keys.length > 0 && (
              <Button onClick={openCreateDialog}>
                <Plus className="h-4 w-4" />
                {t('keys.issue')}
              </Button>
            )}
          </CardHeader>
          <CardContent>
            {loading ? (
              <div className="text-sm text-muted-foreground">{t('common.loading')}</div>
            ) : !hasRouterPerm ? (
              <Alert>{t('keys.noPermissionNotice')}</Alert>
            ) : keys.length === 0 ? (
              <EmptyState
                icon={<KeyRound className="h-9 w-9" />}
                title={t('keys.emptyTitle')}
                description={t('keys.emptyDesc')}
                action={
                  <Button onClick={openCreateDialog}>
                    <Plus className="h-4 w-4" />
                    {t('keys.issue')}
                  </Button>
                }
              />
            ) : (
              <>
                <div className="hidden md:block">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t('keys.keyName')}</TableHead>
                        <TableHead>{t('keys.prefix')}</TableHead>
                        <TableHead>{t('keys.forcedModel')}</TableHead>
                        <TableHead>{t('byok.modeLabel')}</TableHead>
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
                          <TableCell className="text-xs">
                            <Badge variant="outline">{t(`byok.mode_${k.byok_mode || 'auto'}`)}</Badge>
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
                </div>
                <div className="md:hidden space-y-2.5">
                  {keys.map((k) => (
                    <div key={k.id} className="rounded-lg border p-3 space-y-2">
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <div className="font-medium truncate">{k.name}</div>
                          <div className="font-mono text-xs text-muted-foreground">{k.key_prefix}…</div>
                        </div>
                        <div className="flex flex-wrap items-center justify-end gap-1.5 shrink-0">
                          <Badge variant={k.status === 'active' ? 'success' : 'secondary'}>
                            {k.status === 'active' ? t('common.active') : t('common.revoked')}
                          </Badge>
                          {k.status === 'active' && (
                            <Button variant="destructive" size="sm" onClick={() => handleRevoke(k.id)}>
                              <Trash2 className="h-3.5 w-3.5" />
                              {t('common.revoke')}
                            </Button>
                          )}
                        </div>
                      </div>
                      <dl className="grid grid-cols-2 gap-x-3 gap-y-1.5 text-xs">
                        <div>
                          <dt className="text-muted-foreground">{t('keys.forcedModel')}</dt>
                          <dd className="font-medium mt-0.5 break-all">
                            {k.forced_model ? (
                              <span className="font-mono">{k.forced_model}</span>
                            ) : (
                              <span className="text-muted-foreground">{t('common.none')}</span>
                            )}
                          </dd>
                        </div>
                        <div>
                          <dt className="text-muted-foreground">{t('byok.modeLabel')}</dt>
                          <dd className="mt-0.5">
                            <Badge variant="outline">{t(`byok.mode_${k.byok_mode || 'auto'}`)}</Badge>
                          </dd>
                        </div>
                        <div>
                          <dt className="text-muted-foreground">{t('keys.subLimitMode')}</dt>
                          <dd className="font-medium mt-0.5">
                            {k.sub_limit_mode === 'none'
                              ? t('common.none')
                              : k.sub_limit_mode === 'tokens'
                                ? `${formatTokens(k.sub_limit_value)} tok`
                                : formatCost(k.sub_limit_value, display)}
                          </dd>
                        </div>
                        <div>
                          <dt className="text-muted-foreground">{t('keys.usage')}</dt>
                          <dd className="font-medium mt-0.5">
                            {formatTokens(k.used_tokens)} tok · {formatCost(k.used_nano_usd, display)}
                          </dd>
                        </div>
                        <div className="col-span-2">
                          <dt className="text-muted-foreground">{t('common.lastUsed')}</dt>
                          <dd className="font-medium mt-0.5">{formatDateTime(k.last_used_at)}</dd>
                        </div>
                      </dl>
                    </div>
                  ))}
                </div>
              </>
            )}
          </CardContent>
        </Card>
      ) : !byokEnabled ? (
        <Alert variant="warning">
          <div className="space-y-2.5">
            <div>
              {!byokSystemEnabled
                ? t('byok.systemDisabledNotice')
                : !hasBYOKPerm
                  ? t('byok.noGroupPermissionNotice')
                  : t('byok.disabledNotice')}
            </div>
            <div className="flex flex-wrap gap-2">
              {!byokSystemEnabled && canManageSettings && (
                <Button asChild variant="outline" size="sm">
                  <Link to="/admin/routing?tab=byok">{t('byok.goToSystemSettings')}</Link>
                </Button>
              )}
              {!hasBYOKPerm && canManageGroups && (
                <Button asChild variant="outline" size="sm">
                  <Link to="/admin/groups">{t('byok.goToPolicyGroups')}</Link>
                </Button>
              )}
            </div>
          </div>
        </Alert>
      ) : (
        <Card>
          <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-3">
            <div>
              <CardTitle>{t('byok.title')}</CardTitle>
              <CardDescription>{t('byok.desc')}</CardDescription>
            </div>
            {byokKeys.length > 0 && (
              <Button onClick={openNewBYOK}>
                <Plus className="h-4 w-4" />
                {t('byok.addKey')}
              </Button>
            )}
          </CardHeader>
          <CardContent className="space-y-4">
            <Alert>{t('byok.policyRuleNotice')}</Alert>
            {byokKeys.length === 0 ? (
              <EmptyState
                icon={<KeyRound className="h-9 w-9" />}
                title={t('byok.emptyTitle')}
                description={t('byok.empty')}
                action={
                  <Button onClick={openNewBYOK}>
                    <Plus className="h-4 w-4" />
                    {t('byok.addKey')}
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
                    <TableHead>{t('providers.adapterType')}</TableHead>
                    <TableHead>{t('byok.modelsColumn')}</TableHead>
                    <TableHead>{t('keys.prefix')}</TableHead>
                    <TableHead>{t('byok.priorityColumn')}</TableHead>
                    <TableHead>{t('common.status')}</TableHead>
                    <TableHead>{t('common.actions')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {byokKeys.map((bk) => (
                    <TableRow key={bk.id}>
                      <TableCell className="font-medium">{bk.name}</TableCell>
                      <TableCell>
                        <Badge variant="outline">{formatAdapterLabel(t, bk.adapter_type)}</Badge>
                      </TableCell>
                      <TableCell className="text-xs">
                        <div className="flex flex-wrap gap-1">
                          {(bk.allowed_models || []).map((m) => (
                            <Badge key={m} variant="secondary" className="font-mono text-[11px]">
                              {m}
                            </Badge>
                          ))}
                        </div>
                      </TableCell>
                      <TableCell className="font-mono text-xs">{bk.key_prefix} 🔒</TableCell>
                      <TableCell className="text-xs">
                        {bk.prefer_byok ? t('byok.preferYes') : t('byok.preferFallback')}
                      </TableCell>
                      <TableCell>
                        <Badge variant={bk.enabled ? 'success' : 'secondary'}>
                          {bk.enabled ? t('common.enabled') : t('common.disabled')}
                        </Badge>
                      </TableCell>
                      <TableCell className="flex gap-1.5">
                        <Button
                          variant="outline"
                          size="sm"
                          aria-label={t('common.edit')}
                          title={t('common.edit')}
                          onClick={() => openEditBYOK(bk)}
                        >
                          <Pencil className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          variant="destructive"
                          size="sm"
                          aria-label={t('common.delete')}
                          title={t('common.delete')}
                          onClick={async () => {
                            await api.deleteBYOK(bk.id);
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
              </div>
              <div className="md:hidden space-y-2.5">
                {byokKeys.map((bk) => (
                  <div key={bk.id} className="rounded-lg border p-3 space-y-2">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="font-medium truncate">{bk.name}</div>
                        <div className="font-mono text-xs text-muted-foreground">{bk.key_prefix} 🔒</div>
                      </div>
                      <div className="flex items-center gap-1.5 shrink-0">
                        <Badge variant={bk.enabled ? 'success' : 'secondary'}>
                          {bk.enabled ? t('common.enabled') : t('common.disabled')}
                        </Badge>
                        <Button
                          variant="outline"
                          size="sm"
                          aria-label={t('common.edit')}
                          title={t('common.edit')}
                          onClick={() => openEditBYOK(bk)}
                        >
                          <Pencil className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          variant="destructive"
                          size="sm"
                          aria-label={t('common.delete')}
                          title={t('common.delete')}
                          onClick={async () => {
                            await api.deleteBYOK(bk.id);
                            await load();
                          }}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    </div>
                    <dl className="grid grid-cols-2 gap-x-3 gap-y-1.5 text-xs">
                      <div>
                        <dt className="text-muted-foreground">{t('providers.adapterType')}</dt>
                        <dd className="mt-0.5">
                          <Badge variant="outline">{formatAdapterLabel(t, bk.adapter_type)}</Badge>
                        </dd>
                      </div>
                      <div>
                        <dt className="text-muted-foreground">{t('byok.priorityColumn')}</dt>
                        <dd className="font-medium mt-0.5">
                          {bk.prefer_byok ? t('byok.preferYes') : t('byok.preferFallback')}
                        </dd>
                      </div>
                      <div className="col-span-2">
                        <dt className="text-muted-foreground">{t('byok.modelsColumn')}</dt>
                        <dd className="flex flex-wrap gap-1 mt-0.5">
                          {(bk.allowed_models || []).map((m) => (
                            <Badge key={m} variant="secondary" className="font-mono text-[11px]">
                              {m}
                            </Badge>
                          ))}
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
      )}

      <Dialog
        open={createOpen}
        onOpenChange={(open) => {
          if (open) setCreateOpen(true);
          else closeCreateDialog();
        }}
      >
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>{t('keys.issue')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleCreate} className="space-y-4">
            {createError && <Alert variant="destructive">{createError}</Alert>}
            <div className="space-y-1.5">
              <Label htmlFor="api-key-name">{t('keys.keyName')}</Label>
              <Input
                id="api-key-name"
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={t('keys.keyNamePlaceholder')}
              />
            </div>
            <details className="rounded-md border bg-muted/20 p-3">
              <summary className="cursor-pointer text-sm font-medium">{t('keys.advancedSettings')}</summary>
              <div className="space-y-3 mt-3">
                <div className="space-y-1.5">
                  <Label htmlFor="api-key-forced-model">{t('keys.forcedModel')}</Label>
                  <Input
                    id="api-key-forced-model"
                    value={forcedModel}
                    onChange={(e) => setForcedModel(e.target.value)}
                    placeholder={t('keys.forcedModelPlaceholder')}
                  />
                  <p className="text-xs text-muted-foreground">{t('keys.forcedModelDesc')}</p>
                </div>
                {byokEnabled && (
                  <div className="space-y-1.5">
                    <Label>{t('byok.modeLabel')}</Label>
                    <Select
                      value={byokMode}
                      onChange={(e) => setByokMode(e.target.value as 'auto' | 'shared_only' | 'byok_only')}
                    >
                      <option value="auto">{t('byok.mode_auto')}</option>
                      <option value="shared_only">{t('byok.mode_shared_only')}</option>
                      <option value="byok_only">{t('byok.mode_byok_only')}</option>
                    </Select>
                  </div>
                )}
                <div className="space-y-1.5">
                  <Label>{t('keys.subLimitMode')}</Label>
                  <Select
                    value={subMode}
                    onChange={(e) => setSubMode(e.target.value as 'none' | 'tokens' | 'usd')}
                  >
                    <option value="none">{t('common.none')}</option>
                    <option value="tokens">{t('common.tokens')}</option>
                    <option value="usd">USD ($)</option>
                  </Select>
                </div>
                {subMode !== 'none' && (
                  <div className="space-y-1.5">
                    <Label htmlFor="api-key-sub-limit">{t('keys.subLimitValue')}</Label>
                    <Input
                      id="api-key-sub-limit"
                      type="number"
                      step={subMode === 'usd' ? '0.01' : '1'}
                      min={subMode === 'usd' ? '0.01' : '1'}
                      value={subValueStr}
                      aria-invalid={subValueInvalid}
                      onChange={(e) => updateSubValue(e.target.value)}
                    />
                    {subValueInvalid && (
                      <p className="text-xs text-destructive">
                        {subMode === 'tokens'
                          ? t('keys.subLimitInvalidTokensError')
                          : t('keys.subLimitInvalidUsdError')}
                      </p>
                    )}
                  </div>
                )}
              </div>
            </details>
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={closeCreateDialog}>
                {t('common.cancel')}
              </Button>
              <Button type="submit">{t('common.create')}</Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={byokOpen} onOpenChange={setByokOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{editingBYOK ? t('byok.editKey') : t('byok.addKey')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleSaveBYOK} className="space-y-3">
            <div>
              <Label htmlFor="byok-name">{t('common.name')}</Label>
              <Input id="byok-name" required value={bName} onChange={(e) => setBName(e.target.value)} placeholder="My Personal OpenAI" />
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <Label htmlFor="byok-adapter">{t('providers.adapterType')}</Label>
                <Select
                  id="byok-adapter"
                  value={bAdapter}
                  onChange={(e) => {
                    const next = e.target.value;
                    setBAdapter(next);
                    if (!editingBYOK && BYOK_DEFAULT_URLS[next]) {
                      setBBaseURL(BYOK_DEFAULT_URLS[next]);
                    }
                  }}
                >
                  {BYOK_ADAPTERS.map((a) => (
                    <option key={a} value={a}>
                      {formatAdapterLabel(t, a)}
                    </option>
                  ))}
                </Select>
              </div>
              <div>
                <Label htmlFor="byok-auth-type">{t('providers.authType')}</Label>
                <Select
                  id="byok-auth-type"
                  value={bAuthType}
                  onChange={(e) => setBAuthType(e.target.value as 'api_key' | 'custom_header')}
                >
                  <option value="api_key">{formatAuthTypeLabel(t, 'api_key')}</option>
                  <option value="custom_header">{formatAuthTypeLabel(t, 'custom_header')}</option>
                </Select>
              </div>
            </div>
            <div>
              <Label htmlFor="byok-base-url">{t('providers.baseUrl')}</Label>
              <Input id="byok-base-url" required value={bBaseURL} onChange={(e) => setBBaseURL(e.target.value)} />
            </div>
            {bAuthType === 'api_key' ? (
              <div>
                <Label htmlFor="byok-api-key">{t('providers.apiKeySecret')}</Label>
                <Input
                  id="byok-api-key"
                  type="password"
                  required={!editingBYOK}
                  value={bApiKey}
                  onChange={(e) => setBApiKey(e.target.value)}
                  placeholder={editingBYOK ? t('providers.keepSecretHint') : 'sk-...'}
                />
              </div>
            ) : (
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <div>
                  <Label htmlFor="byok-header-name">{t('providers.headerName')}</Label>
                  <Input id="byok-header-name" value={bHeaderName} onChange={(e) => setBHeaderName(e.target.value)} placeholder="X-Api-Key" />
                </div>
                <div>
                  <Label htmlFor="byok-header-value">{t('providers.headerValue')}</Label>
                  <Input
                    id="byok-header-value"
                    type="password"
                    required={!editingBYOK}
                    value={bHeaderValue}
                    onChange={(e) => setBHeaderValue(e.target.value)}
                    placeholder={editingBYOK ? t('providers.keepSecretHint') : 'secret'}
                  />
                </div>
              </div>
            )}
            <div>
              <Label htmlFor="byok-models">{t('byok.modelsInputLabel')}</Label>
              <Input
                id="byok-models"
                required
                value={bModelsText}
                onChange={(e) => setBModelsText(e.target.value)}
                placeholder="gpt-5, claude-sonnet-4-5"
              />
              <p className="text-xs text-muted-foreground mt-1">{t('byok.modelsInputHelp')}</p>
            </div>
            <div className="flex items-center gap-2">
              <Switch id="byok-prefer" checked={bPrefer} onCheckedChange={setBPrefer} />
              <Label htmlFor="byok-prefer">{t('byok.preferSwitch')}</Label>
            </div>
            <div className="flex items-center gap-2">
              <Switch id="byok-enabled" checked={bEnabled} onCheckedChange={setBEnabled} />
              <Label htmlFor="byok-enabled">{t('common.enabled')}</Label>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <Button type="button" variant="outline" onClick={() => setByokOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button type="submit">{t('common.save')}</Button>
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
          <div className="mt-4 flex flex-wrap justify-end gap-2">
            {canPlayground && (
              <Button asChild variant="outline" size="sm">
                <Link to="/playground" onClick={() => setRawCreatedKey('')}>
                  {t('keys.openPlayground')}
                </Link>
              </Button>
            )}
            <Button asChild variant="outline" size="sm">
              <Link to="/connect" onClick={() => setRawCreatedKey('')}>
                {t('keys.openConnectGuide')}
              </Link>
            </Button>
            <Button onClick={() => setRawCreatedKey('')}>{t('common.close')}</Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
