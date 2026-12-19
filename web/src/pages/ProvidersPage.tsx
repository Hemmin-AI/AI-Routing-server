import React, { useCallback, useEffect, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Download, Pencil, Plug, Plus, RefreshCw, Search, Trash2 } from 'lucide-react';
import { api, APIError, type DiscoveredProviderModel, type ProviderInstance, type UpstreamModel } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatMTokToUSDInput, parseUSDInputToMTokNano } from '@/lib/currency';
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

const ADAPTER_TYPES = [
  'openai_chat',
  'openai_responses',
  'anthropic_messages',
  'gemini_native',
  'openai_embeddings',
  'gemini_embeddings',
];

const DEFAULT_BASE_URLS: Record<string, string> = {
  openai_chat: 'https://api.openai.com',
  openai_responses: 'https://api.openai.com',
  openai_embeddings: 'https://api.openai.com',
  anthropic_messages: 'https://api.anthropic.com',
  gemini_native: 'https://generativelanguage.googleapis.com',
  gemini_embeddings: 'https://generativelanguage.googleapis.com',
};

const EXAMPLE_HEADERS_JSON = `{
  "HTTP-Referer": "https://router.internal",
  "X-Title": "AI-Routing-server"
}`;

interface KeyPoolDraft {
  label: string;
  api_key: string;
}

export function ProvidersPage() {
  const { t } = useTranslation();
  const [searchParams, setSearchParams] = useSearchParams();
  const tab = searchParams.get('tab') === 'upstreams' ? 'upstreams' : 'providers';
  const applyTab = (next: 'providers' | 'upstreams') => {
    setSearchParams(next === 'upstreams' ? { tab: 'upstreams' } : {}, { replace: true });
  };
  const { hasPermission } = useAuth();
  const canManageProviders = hasPermission('admin.providers');
  const canManageModels = hasPermission('admin.models');
  const canManageSettings = hasPermission('admin.settings');
  const [providers, setProviders] = useState<ProviderInstance[]>([]);
  const [upstreams, setUpstreams] = useState<UpstreamModel[]>([]);
  const [error, setError] = useState('');
  const [compatNotice, setCompatNotice] = useState('');
  const [savedAnthropicBeta, setSavedAnthropicBeta] = useState('context-1m-2025-08-07');
  const [anthropicBeta, setAnthropicBeta] = useState('context-1m-2025-08-07');
  const [savingCompat, setSavingCompat] = useState(false);

  const [provOpen, setProvOpen] = useState(false);
  const [editingProv, setEditingProv] = useState<ProviderInstance | null>(null);
  const [pName, setPName] = useState('');
  const [pAdapter, setPAdapter] = useState('openai_chat');
  const [pBaseURL, setPBaseURL] = useState('https://api.openai.com');
  const [pAuthType, setPAuthType] = useState('api_key');
  const [pApiKey, setPApiKey] = useState('');
  const [pUseKeyPool, setPUseKeyPool] = useState(false);
  const [pKeyPool, setPKeyPool] = useState<KeyPoolDraft[]>([
    { label: 'Key #1', api_key: '' },
    { label: 'Key #2', api_key: '' },
  ]);
  const [pHeaderName, setPHeaderName] = useState('');
  const [pHeaderValue, setPHeaderValue] = useState('');
  const [pExtraHeaders, setPExtraHeaders] = useState('{}');
  const [pEnabled, setPEnabled] = useState(true);

  const [umOpen, setUmOpen] = useState(false);
  const [editingUM, setEditingUM] = useState<UpstreamModel | null>(null);
  const [umProvID, setUmProvID] = useState('');
  const [umCode, setUmCode] = useState('');
  const [umDisplayName, setUmDisplayName] = useState('');
  const [umIn, setUmIn] = useState('0');
  const [umOut, setUmOut] = useState('0');
  const [umCacheRead, setUmCacheRead] = useState('0');
  const [umCacheWrite, setUmCacheWrite] = useState('0');
  const [umReasoning, setUmReasoning] = useState('0');
  const [umEmbed, setUmEmbed] = useState('0');
  const [umLongThresh, setUmLongThresh] = useState('0');
  const [umLongIn, setUmLongIn] = useState('0');
  const [umLongOut, setUmLongOut] = useState('0');
  const [umEnabled, setUmEnabled] = useState(true);

  const [dmOpen, setDmOpen] = useState(false);
  const [dmProviderID, setDmProviderID] = useState('');
  const [dmModels, setDmModels] = useState<DiscoveredProviderModel[]>([]);
  const [dmLoading, setDmLoading] = useState(false);
  const [dmImporting, setDmImporting] = useState(false);
  const [dmError, setDmError] = useState('');
  const [dmNotice, setDmNotice] = useState('');
  const [dmSearch, setDmSearch] = useState('');
  const [dmSelected, setDmSelected] = useState<Set<string>>(new Set());
  const [dmCreateVirtual, setDmCreateVirtual] = useState(true);

  const load = useCallback(async () => {
    try {
      const [pRes, uRes] = await Promise.all([api.adminProviders(), api.adminUpstreamModels()]);
      setProviders(pRes.providers);
      setUpstreams(uRes.upstream_models);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to load providers');
    }
  }, []);

  useEffect(() => {
    load();
    if (canManageSettings) {
      api
        .adminSettings()
        .then((cfg) => {
          setSavedAnthropicBeta(cfg.anthropic_1m_beta_header);
          setAnthropicBeta(cfg.anthropic_1m_beta_header);
        })
        .catch(() => {});
    }
  }, [load, canManageSettings]);

  const saveCompatHeader = async (e: React.FormEvent) => {
    e.preventDefault();
    setSavingCompat(true);
    setError('');
    setCompatNotice('');
    try {
      const updated = await api.updateAdminSettings({ anthropic_1m_beta_header: anthropicBeta });
      setSavedAnthropicBeta(updated.anthropic_1m_beta_header);
      setAnthropicBeta(updated.anthropic_1m_beta_header);
      setCompatNotice(t('providers.compatSavedNotice'));
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save provider compatibility setting');
    } finally {
      setSavingCompat(false);
    }
  };

  const loadDiscovered = useCallback(async (providerID: string) => {
    if (!providerID) return;
    setDmLoading(true);
    setDmError('');
    setDmModels([]);
    setDmSelected(new Set());
    try {
      const res = await api.discoverProviderModels(providerID);
      setDmModels(res.models || []);
    } catch (err) {
      setDmError(err instanceof APIError ? err.message : t('providers.discoverLoadFailed'));
    } finally {
      setDmLoading(false);
    }
  }, [t]);

  useEffect(() => {
    if (dmOpen && dmProviderID) {
      void loadDiscovered(dmProviderID);
    }
  }, [dmOpen, dmProviderID, loadDiscovered]);

  const openDiscovery = (providerID: string) => {
    setDmNotice('');
    setDmError('');
    setDmSearch('');
    setDmSelected(new Set());
    setDmCreateVirtual(true);
    setDmProviderID(providerID || providers[0]?.id || '');
    setDmOpen(true);
  };

  const dmRegisteredIDs = new Set(
    upstreams.filter((u) => u.provider_instance_id === dmProviderID).map((u) => u.upstream_model_id),
  );
  const dmQuery = dmSearch.trim().toLowerCase();
  const dmFiltered = dmModels.filter(
    (m) =>
      !dmQuery ||
      m.id.toLowerCase().includes(dmQuery) ||
      (m.display_name || '').toLowerCase().includes(dmQuery),
  );
  const dmSelectable = dmFiltered.filter((m) => !dmRegisteredIDs.has(m.id));
  const dmSelectedModels = dmModels.filter((m) => dmSelected.has(m.id) && !dmRegisteredIDs.has(m.id));
  const dmAllSelected = dmSelectable.length > 0 && dmSelectable.every((m) => dmSelected.has(m.id));

  const toggleDmModel = (id: string) => {
    setDmSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleDmSelectAll = () => {
    setDmSelected((prev) => {
      const next = new Set(prev);
      if (dmAllSelected) {
        dmSelectable.forEach((m) => next.delete(m.id));
      } else {
        dmSelectable.forEach((m) => next.add(m.id));
      }
      return next;
    });
  };

  const importDiscovered = async () => {
    if (!dmProviderID || dmSelectedModels.length === 0) return;
    setDmImporting(true);
    setDmError('');
    try {
      const res = await api.importProviderModels(dmProviderID, {
        models: dmSelectedModels.map((m) => ({
          upstream_model_id: m.id,
          display_name: m.display_name || m.id,
        })),
        create_virtual_models: dmCreateVirtual,
      });
      const skipped = res.skipped_upstream + res.skipped_virtual;
      let msg = t('providers.discoverImported', {
        upstream: res.created_upstream,
        virtual: res.created_virtual,
      });
      if (skipped > 0) {
        msg += ` ${t('providers.discoverImportSkippedNote', { count: skipped })}`;
      }
      setDmOpen(false);
      setDmNotice(msg);
      await load();
    } catch (err) {
      setDmError(err instanceof APIError ? err.message : t('providers.discoverImportFailed'));
    } finally {
      setDmImporting(false);
    }
  };

  const openNewProvider = () => {
    setEditingProv(null);
    setPName('');
    setPAdapter('openai_chat');
    setPBaseURL('https://api.openai.com');
    setPAuthType('api_key');
    setPApiKey('');
    setPUseKeyPool(false);
    setPKeyPool([
      { label: 'Key #1', api_key: '' },
      { label: 'Key #2', api_key: '' },
    ]);
    setPHeaderName('');
    setPHeaderValue('');
    setPExtraHeaders('{}');
    setPEnabled(true);
    setProvOpen(true);
  };

  const openEditProvider = (p: ProviderInstance) => {
    setEditingProv(p);
    setPName(p.name);
    setPAdapter(p.adapter_type);
    setPBaseURL(p.base_url);
    setPAuthType(p.auth_type);
    setPApiKey('');
    setPUseKeyPool((p.key_count || 0) > 1);
    setPKeyPool([
      { label: 'Key #1', api_key: '' },
      { label: 'Key #2', api_key: '' },
    ]);
    setPHeaderName('');
    setPHeaderValue('');
    setPExtraHeaders(JSON.stringify(p.extra_headers || {}, null, 2));
    setPEnabled(p.enabled);
    setProvOpen(true);
  };

  const saveProvider = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    let parsedHeaders: Record<string, string> = {};
    try {
      parsedHeaders = pExtraHeaders.trim() ? JSON.parse(pExtraHeaders) : {};
    } catch {
      setError('Extra Headers must be valid JSON');
      return;
    }

    const payload: Record<string, unknown> = {
      name: pName,
      adapter_type: pAdapter,
      base_url: pBaseURL,
      auth_type: pAuthType,
      extra_headers: parsedHeaders,
      enabled: pEnabled,
    };
    if (pAuthType === 'api_key') {
      if (pUseKeyPool) {
        const cleaned = pKeyPool
          .map((item, idx) => ({
            label: item.label.trim() || `Key #${idx + 1}`,
            api_key: item.api_key.trim(),
          }))
          .filter((item) => item.api_key !== '');
        if (cleaned.length > 0) {
          payload.credentials = { api_keys: cleaned };
        }
      } else if (pApiKey.trim()) {
        payload.credentials = { api_key: pApiKey.trim() };
      }
    } else if (pAuthType === 'custom_header' && (pHeaderName.trim() || pHeaderValue.trim())) {
      payload.credentials = {
        header_name: pHeaderName.trim(),
        header_value: pHeaderValue.trim(),
      };
    }

    try {
      if (editingProv) {
        await api.updateProvider(editingProv.id, payload);
      } else {
        await api.createProvider(payload);
      }
      setProvOpen(false);
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save provider');
    }
  };

  const openNewUM = (providerID: string) => {
    setEditingUM(null);
    setUmProvID(providerID || providers[0]?.id || '');
    setUmCode('');
    setUmDisplayName('');
    setUmIn('0');
    setUmOut('0');
    setUmCacheRead('0');
    setUmCacheWrite('0');
    setUmReasoning('0');
    setUmEmbed('0');
    setUmLongThresh('0');
    setUmLongIn('0');
    setUmLongOut('0');
    setUmEnabled(true);
    setUmOpen(true);
  };

  const openEditUM = (u: UpstreamModel) => {
    setEditingUM(u);
    setUmProvID(u.provider_instance_id);
    setUmCode(u.upstream_model_id);
    setUmDisplayName(u.display_name);
    setUmIn(formatMTokToUSDInput(u.input_nano_usd_per_mtok));
    setUmOut(formatMTokToUSDInput(u.output_nano_usd_per_mtok));
    setUmCacheRead(formatMTokToUSDInput(u.cache_read_nano_usd_per_mtok));
    setUmCacheWrite(formatMTokToUSDInput(u.cache_write_nano_usd_per_mtok));
    setUmReasoning(formatMTokToUSDInput(u.reasoning_nano_usd_per_mtok));
    setUmEmbed(formatMTokToUSDInput(u.embedding_nano_usd_per_mtok));
    setUmLongThresh(String(u.long_context_threshold_tokens || 0));
    setUmLongIn(formatMTokToUSDInput(u.long_context_input_nano_usd_per_mtok));
    setUmLongOut(formatMTokToUSDInput(u.long_context_output_nano_usd_per_mtok));
    setUmEnabled(u.enabled);
    setUmOpen(true);
  };

  const saveUM = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    const payload = {
      provider_instance_id: umProvID,
      upstream_model_id: umCode,
      display_name: umDisplayName || umCode,
      input_nano_usd_per_mtok: parseUSDInputToMTokNano(umIn),
      output_nano_usd_per_mtok: parseUSDInputToMTokNano(umOut),
      cache_read_nano_usd_per_mtok: parseUSDInputToMTokNano(umCacheRead),
      cache_write_nano_usd_per_mtok: parseUSDInputToMTokNano(umCacheWrite),
      reasoning_nano_usd_per_mtok: parseUSDInputToMTokNano(umReasoning),
      embedding_nano_usd_per_mtok: parseUSDInputToMTokNano(umEmbed),
      long_context_threshold_tokens: Math.max(0, Math.round(Number(umLongThresh) || 0)),
      long_context_input_nano_usd_per_mtok: parseUSDInputToMTokNano(umLongIn),
      long_context_output_nano_usd_per_mtok: parseUSDInputToMTokNano(umLongOut),
      enabled: umEnabled,
    };
    try {
      if (editingUM) {
        await api.updateUpstreamModel(editingUM.id, payload);
      } else {
        await api.createUpstreamModel(payload);
      }
      setUmOpen(false);
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save upstream model');
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <h1 className="text-xl sm:text-2xl font-bold break-keep">{t('providers.title')}</h1>
          <p className="text-sm text-muted-foreground mt-1">{t('providers.subtitle')}</p>
        </div>
        <div className="flex flex-wrap gap-2">
          {(canManageProviders || canManageModels) && tab === 'upstreams' && providers.length > 0 && (
            <Button variant="outline" onClick={() => openDiscovery(providers[0].id)}>
              <Download className="h-4 w-4" />
              {t('providers.discoverModels')}
            </Button>
          )}
          {canManageModels && tab === 'upstreams' && upstreams.length > 0 && providers.length > 0 && (
            <Button variant="outline" onClick={() => openNewUM('')}>
              <Plus className="h-4 w-4" />
              {t('providers.addUpstream')}
            </Button>
          )}
          {canManageProviders && tab === 'providers' && providers.length > 0 && (
            <Button onClick={openNewProvider}>
              <Plus className="h-4 w-4" />
              {t('providers.addProvider')}
            </Button>
          )}
        </div>
      </div>

      <div className="flex flex-wrap gap-2" role="tablist" aria-label={t('providers.title')}>
        <Button
          type="button"
          role="tab"
          aria-selected={tab === 'providers'}
          variant={tab === 'providers' ? 'default' : 'outline'}
          size="sm"
          onClick={() => applyTab('providers')}
        >
          {t('providers.instancesTitle')}
        </Button>
        <Button
          type="button"
          role="tab"
          aria-selected={tab === 'upstreams'}
          variant={tab === 'upstreams' ? 'default' : 'outline'}
          size="sm"
          onClick={() => applyTab('upstreams')}
        >
          {t('providers.upstreamModels')}
        </Button>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}
      {compatNotice && <Alert variant="success">{compatNotice}</Alert>}
      {dmNotice && <Alert variant="success">{dmNotice}</Alert>}

      {tab === 'providers' && (
      <Card>
        <CardHeader>
          <CardTitle>{t('providers.instancesTitle')}</CardTitle>
          <CardDescription>{t('providers.instanceCount', { count: providers.length })}</CardDescription>
        </CardHeader>
        <CardContent>
          {providers.length === 0 ? (
            <EmptyState
              icon={<Plug className="h-9 w-9" />}
              title={t('providers.emptyTitle')}
              description={t('providers.emptyDesc')}
              hint={t('providers.emptyHint')}
              action={
                canManageProviders ? (
                  <Button onClick={openNewProvider}>
                    <Plus className="h-4 w-4" />
                    {t('providers.addProvider')}
                  </Button>
                ) : undefined
              }
            />
          ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('common.name')}</TableHead>
                <TableHead>{t('providers.adapterType')}</TableHead>
                <TableHead>{t('providers.baseUrl')}</TableHead>
                <TableHead>{t('providers.authType')}</TableHead>
                <TableHead>{t('common.status')}</TableHead>
                <TableHead>{t('common.actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {providers.map((p) => (
                <TableRow key={p.id}>
                  <TableCell className="font-medium">{p.name}</TableCell>
                  <TableCell>
                    <Badge variant="outline">{formatAdapterLabel(t, p.adapter_type)}</Badge>
                  </TableCell>
                  <TableCell className="font-mono text-xs">{p.base_url}</TableCell>
                  <TableCell className="text-xs">
                    <div>
                      {formatAuthTypeLabel(t, p.auth_type)} {p.has_credentials ? '🔒' : ''}
                      {(p.key_count || 0) > 1 && (
                        <Badge variant="secondary" className="ml-1.5 text-[10px]">
                          {t('providers.keyPoolBadge', { count: p.key_count })}
                        </Badge>
                      )}
                    </div>
                    {p.key_pool_hints && p.key_pool_hints.length > 0 && (
                      <div className="text-[11px] text-muted-foreground font-mono truncate max-w-[220px]">
                        {p.key_pool_hints.join(', ')}
                      </div>
                    )}
                  </TableCell>
                  <TableCell>
                    <Badge variant={p.enabled ? 'success' : 'secondary'}>
                      {p.enabled ? t('common.enabled') : t('common.disabled')}
                    </Badge>
                  </TableCell>
                  <TableCell className="flex gap-1.5">
                    {(canManageProviders || canManageModels) && (
                      <Button
                        variant="outline"
                        size="sm"
                        aria-label={t('providers.discoverModels')}
                        title={t('providers.discoverModels')}
                        onClick={() => openDiscovery(p.id)}
                      >
                        <Download className="h-3.5 w-3.5" />
                      </Button>
                    )}
                    {canManageProviders && (
                      <>
                        <Button
                          variant="outline"
                          size="sm"
                          aria-label={t('common.edit')}
                          title={t('common.edit')}
                          onClick={() => openEditProvider(p)}
                        >
                          <Pencil className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          variant="destructive"
                          size="sm"
                          aria-label={t('common.delete')}
                          title={t('common.delete')}
                          onClick={async () => {
                            await api.deleteProvider(p.id);
                            await load();
                          }}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      </>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          )}
        </CardContent>
      </Card>
      )}

      {tab === 'upstreams' && (
      <>
      <Card>
        <CardHeader>
          <CardTitle>{t('providers.upstreamModels')}</CardTitle>
        </CardHeader>
        <CardContent>
          {upstreams.length === 0 ? (
            <EmptyState
              icon={<Plug className="h-9 w-9" />}
              title={t('providers.upstreamEmptyTitle')}
              description={
                providers.length === 0
                  ? t('providers.upstreamNeedsProvider')
                  : t('providers.upstreamEmptyDesc')
              }
              action={
                providers.length > 0 && (canManageModels || canManageProviders) ? (
                  <div className="flex flex-wrap justify-center gap-2">
                    <Button variant="outline" onClick={() => openDiscovery(providers[0].id)}>
                      <Download className="h-4 w-4" />
                      {t('providers.discoverModels')}
                    </Button>
                    {canManageModels && (
                      <Button variant="outline" onClick={() => openNewUM('')}>
                        <Plus className="h-4 w-4" />
                        {t('providers.addUpstream')}
                      </Button>
                    )}
                  </div>
                ) : canManageProviders && providers.length === 0 ? (
                  <Button variant="outline" onClick={openNewProvider}>
                    <Plus className="h-4 w-4" />
                    {t('providers.addProvider')}
                  </Button>
                ) : undefined
              }
            />
          ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('providers.providerCol')}</TableHead>
                <TableHead>{t('providers.upstreamId')}</TableHead>
                <TableHead>{t('providers.inputPrice')}</TableHead>
                <TableHead>{t('providers.outputPrice')}</TableHead>
                <TableHead>{t('providers.embeddingPrice')}</TableHead>
                <TableHead>{t('common.status')}</TableHead>
                <TableHead>{t('common.actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {upstreams.map((u) => (
                <TableRow key={u.id}>
                  <TableCell className="text-xs">{u.provider_name}</TableCell>
                  <TableCell className="font-mono text-xs">{u.upstream_model_id}</TableCell>
                  <TableCell className="text-xs">${formatMTokToUSDInput(u.input_nano_usd_per_mtok)}</TableCell>
                  <TableCell className="text-xs">${formatMTokToUSDInput(u.output_nano_usd_per_mtok)}</TableCell>
                  <TableCell className="text-xs">${formatMTokToUSDInput(u.embedding_nano_usd_per_mtok)}</TableCell>
                  <TableCell>
                    <Badge variant={u.enabled ? 'success' : 'secondary'}>
                      {u.enabled ? t('common.enabled') : t('common.disabled')}
                    </Badge>
                  </TableCell>
                  <TableCell className="flex gap-1.5">
                    {canManageModels && (
                      <>
                        <Button
                          variant="outline"
                          size="sm"
                          aria-label={t('common.edit')}
                          title={t('common.edit')}
                          onClick={() => openEditUM(u)}
                        >
                          <Pencil className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          variant="destructive"
                          size="sm"
                          aria-label={t('common.delete')}
                          title={t('common.delete')}
                          onClick={async () => {
                            await api.deleteUpstreamModel(u.id);
                            await load();
                          }}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      </>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          )}
        </CardContent>
      </Card>

      {canManageSettings && (
        <Card>
          <CardContent className="pt-6">
            <details>
              <summary className="cursor-pointer font-semibold text-sm flex items-center justify-between gap-2">
                <span>{t('providers.compatAdvancedTitle')}</span>
                <span className="text-xs font-normal text-muted-foreground font-mono truncate">
                  {savedAnthropicBeta}
                </span>
              </summary>
              <form onSubmit={saveCompatHeader} className="space-y-3 mt-4 border-t pt-4">
                <p className="text-xs text-muted-foreground">{t('settings.sectionProviderDesc')}</p>
                <div className="space-y-1.5">
                  <Label>{t('settings.anthropicBeta')}</Label>
                  <div className="flex flex-wrap gap-2">
                    <Input
                      className="flex-1 min-w-[220px] font-mono text-xs"
                      value={anthropicBeta}
                      onChange={(e) => setAnthropicBeta(e.target.value)}
                      placeholder="context-1m-2025-08-07"
                    />
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => setAnthropicBeta('context-1m-2025-08-07')}
                    >
                      {t('settings.resetDefault')}
                    </Button>
                    <Button
                      type="submit"
                      size="sm"
                      disabled={savingCompat || anthropicBeta.trim() === savedAnthropicBeta.trim()}
                    >
                      {savingCompat ? t('common.loading') : t('common.save')}
                    </Button>
                  </div>
                  <p className="text-xs text-muted-foreground">{t('settings.anthropicBetaHelp')}</p>
                </div>
              </form>
            </details>
          </CardContent>
        </Card>
      )}
      </>
      )}

      <Dialog open={provOpen} onOpenChange={setProvOpen}>
        <DialogContent className="max-w-xl">
          <DialogHeader>
            <DialogTitle>{editingProv ? t('providers.editProvider') : t('providers.addProvider')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={saveProvider} className="space-y-3">
            <div>
              <Label>{t('common.name')}</Label>
              <Input required value={pName} onChange={(e) => setPName(e.target.value)} placeholder="openai-official" />
            </div>
            <div>
              <Label>{t('providers.adapterType')}</Label>
              <Select
                value={pAdapter}
                onChange={(e) => {
                  const next = e.target.value;
                  setPAdapter(next);
                  if (!editingProv && DEFAULT_BASE_URLS[next]) {
                    setPBaseURL(DEFAULT_BASE_URLS[next]);
                  }
                }}
              >
                {ADAPTER_TYPES.map((a) => (
                  <option key={a} value={a}>
                    {formatAdapterLabel(t, a)}
                  </option>
                ))}
              </Select>
            </div>
            <div>
              <Label>{t('providers.baseUrl')}</Label>
              <Input required value={pBaseURL} onChange={(e) => setPBaseURL(e.target.value)} />
            </div>
            <div className="space-y-1">
              <Label>{t('providers.authType')}</Label>
              <Select value={pAuthType} onChange={(e) => setPAuthType(e.target.value)}>
                <option value="api_key">{formatAuthTypeLabel(t, 'api_key')}</option>
                <option value="custom_header">{formatAuthTypeLabel(t, 'custom_header')}</option>
                <option value="none">{formatAuthTypeLabel(t, 'none')}</option>
              </Select>
              <p className="text-xs text-muted-foreground">
                {pAuthType === 'api_key'
                  ? t('providers.authHelpApiKey')
                  : pAuthType === 'custom_header'
                    ? t('providers.authHelpCustomHeader')
                    : t('providers.authHelpNone')}
              </p>
            </div>
            {pAuthType === 'api_key' && (
              <div className="space-y-2 rounded-md border p-3 bg-muted/20">
                <div className="flex items-center justify-between gap-2">
                  <Label className="text-xs font-semibold">{t('providers.keyPoolToggle')}</Label>
                  <Switch checked={pUseKeyPool} onCheckedChange={setPUseKeyPool} />
                </div>
                {pUseKeyPool ? (
                  <div className="space-y-2">
                    <p className="text-xs text-muted-foreground">{t('providers.keyPoolHelp')}</p>
                    {pKeyPool.map((entry, idx) => (
                      <div key={idx} className="grid grid-cols-1 sm:grid-cols-12 gap-2 items-center">
                        <Input
                          className="sm:col-span-4 text-xs"
                          value={entry.label}
                          onChange={(e) => {
                            const next = [...pKeyPool];
                            next[idx] = { ...next[idx], label: e.target.value };
                            setPKeyPool(next);
                          }}
                          placeholder={`Key #${idx + 1}`}
                        />
                        <Input
                          className="sm:col-span-7 text-xs font-mono"
                          type="password"
                          value={entry.api_key}
                          onChange={(e) => {
                            const next = [...pKeyPool];
                            next[idx] = { ...next[idx], api_key: e.target.value };
                            setPKeyPool(next);
                          }}
                          placeholder={editingProv ? t('providers.keepSecretHint') : 'sk-...'}
                        />
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon"
                          className="sm:col-span-1"
                          disabled={pKeyPool.length <= 1}
                          onClick={() => setPKeyPool((prev) => prev.filter((_, i) => i !== idx))}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    ))}
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() =>
                        setPKeyPool((prev) => [...prev, { label: `Key #${prev.length + 1}`, api_key: '' }])
                      }
                    >
                      <Plus className="h-3.5 w-3.5" />
                      {t('providers.addPoolKey')}
                    </Button>
                  </div>
                ) : (
                  <div>
                    <Label>{t('providers.apiKeySecret')}</Label>
                    <Input
                      type="password"
                      value={pApiKey}
                      onChange={(e) => setPApiKey(e.target.value)}
                      placeholder={editingProv ? t('providers.keepSecretHint') : 'sk-...'}
                    />
                  </div>
                )}
              </div>
            )}
            {pAuthType === 'custom_header' && (
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <div>
                  <Label>{t('providers.headerName')}</Label>
                  <Input
                    value={pHeaderName}
                    onChange={(e) => setPHeaderName(e.target.value)}
                    placeholder="X-Custom-Auth"
                  />
                </div>
                <div>
                  <Label>{t('providers.headerValue')}</Label>
                  <Input
                    type="password"
                    value={pHeaderValue}
                    onChange={(e) => setPHeaderValue(e.target.value)}
                    placeholder={editingProv ? t('providers.keepSecretHint') : 'secret-value'}
                  />
                </div>
              </div>
            )}
            <div className="space-y-1.5">
              <div className="flex items-center justify-between gap-2">
                <Label>{t('providers.extraHeaders')}</Label>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="h-6 px-2 text-xs"
                  onClick={() => setPExtraHeaders(EXAMPLE_HEADERS_JSON)}
                >
                  {t('providers.insertHeaderExample')}
                </Button>
              </div>
              <textarea
                className="w-full min-h-[76px] rounded-md border border-input bg-background px-3 py-2 text-xs font-mono"
                value={pExtraHeaders}
                onChange={(e) => setPExtraHeaders(e.target.value)}
                placeholder={EXAMPLE_HEADERS_JSON}
              />
              <p className="text-xs text-muted-foreground">{t('providers.extraHeadersHelp')}</p>
            </div>
            <div className="flex items-center gap-2">
              <Switch checked={pEnabled} onCheckedChange={setPEnabled} />
              <Label>{t('common.enabled')}</Label>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <Button type="button" variant="outline" onClick={() => setProvOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button type="submit">{t('common.save')}</Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={dmOpen} onOpenChange={setDmOpen}>
        <DialogContent className="max-w-2xl">
          <DialogHeader>
            <DialogTitle>{t('providers.discoverTitle')}</DialogTitle>
          </DialogHeader>
          <div className="space-y-3">
            <p className="text-xs text-muted-foreground">{t('providers.discoverDesc')}</p>
            <div>
              <Label>{t('providers.providerCol')}</Label>
              <Select value={dmProviderID} onChange={(e) => setDmProviderID(e.target.value)}>
                {providers.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} ({formatAdapterLabel(t, p.adapter_type)})
                  </option>
                ))}
              </Select>
            </div>
            {dmError && (
              <Alert variant="destructive">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="break-words">{dmError}</span>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => loadDiscovered(dmProviderID)}
                    disabled={dmLoading}
                  >
                    {t('providers.discoverRetry')}
                  </Button>
                </div>
              </Alert>
            )}
            {dmLoading ? (
              <div className="py-8 text-center text-sm text-muted-foreground">{t('providers.discoverLoading')}</div>
            ) : dmModels.length === 0 ? (
              !dmError && (
                <div className="py-8 text-center text-sm text-muted-foreground">{t('providers.discoverEmpty')}</div>
              )
            ) : (
              <>
                <div className="flex flex-wrap items-center gap-2">
                  <div className="relative flex-1 min-w-[180px]">
                    <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
                    <Input
                      className="pl-8"
                      value={dmSearch}
                      onChange={(e) => setDmSearch(e.target.value)}
                      placeholder={t('providers.discoverSearchPlaceholder')}
                    />
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={toggleDmSelectAll}
                    disabled={!canManageModels || dmSelectable.length === 0}
                  >
                    {dmAllSelected ? t('providers.discoverClearAll') : t('providers.discoverSelectAll')}
                  </Button>
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
                  <span>{t('providers.discoverTotal', { count: dmModels.length })}</span>
                  <span>{t('providers.discoverSelectedCount', { count: dmSelectedModels.length })}</span>
                </div>
                <div className="max-h-64 divide-y overflow-y-auto rounded-md border">
                  {dmFiltered.length === 0 ? (
                    <div className="p-4 text-center text-xs text-muted-foreground">{t('providers.discoverNoMatch')}</div>
                  ) : (
                    dmFiltered.map((m) => {
                      const registered = dmRegisteredIDs.has(m.id);
                      return (
                        <label
                          key={m.id}
                          className={`flex items-center gap-2.5 px-3 py-2 ${
                            registered || !canManageModels ? 'cursor-default opacity-70' : 'cursor-pointer hover:bg-muted/40'
                          }`}
                        >
                          <input
                            type="checkbox"
                            className="h-4 w-4 shrink-0 accent-primary"
                            disabled={registered || !canManageModels}
                            checked={!registered && dmSelected.has(m.id)}
                            onChange={() => toggleDmModel(m.id)}
                          />
                          <div className="min-w-0 flex-1">
                            <div className="truncate font-mono text-xs">{m.id}</div>
                            {m.display_name && m.display_name !== m.id && (
                              <div className="truncate text-[11px] text-muted-foreground">{m.display_name}</div>
                            )}
                          </div>
                          {registered && (
                            <Badge variant="secondary" className="shrink-0 text-[10px]">
                              {t('providers.discoverAlreadyRegistered')}
                            </Badge>
                          )}
                        </label>
                      );
                    })
                  )}
                </div>
                {canManageModels && (
                  <div className="flex items-center gap-2">
                    <Switch checked={dmCreateVirtual} onCheckedChange={setDmCreateVirtual} />
                    <Label>{t('providers.discoverCreateVirtual')}</Label>
                  </div>
                )}
                <p className="text-[11px] text-muted-foreground">{t('providers.discoverPricingNote')}</p>
                <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
                  {!canManageModels && (
                    <span className="text-xs text-muted-foreground">{t('providers.discoverPermissionReadOnly')}</span>
                  )}
                  <Button
                    type="button"
                    variant="outline"
                    onClick={() => loadDiscovered(dmProviderID)}
                    disabled={dmLoading || dmImporting}
                  >
                    <RefreshCw className="h-3.5 w-3.5" />
                    {t('providers.discoverRetry')}
                  </Button>
                  {canManageModels && (
                    <Button
                      type="button"
                      onClick={importDiscovered}
                      disabled={dmImporting || dmSelectedModels.length === 0}
                    >
                      {dmImporting
                        ? t('common.loading')
                        : t('providers.discoverImportAction', { count: dmSelectedModels.length })}
                    </Button>
                  )}
                </div>
              </>
            )}
          </div>
        </DialogContent>
      </Dialog>

      <Dialog open={umOpen} onOpenChange={setUmOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('providers.addUpstream')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={saveUM} className="space-y-3">
            <div>
              <Label>{t('providers.providerCol')}</Label>
              <Select value={umProvID} onChange={(e) => setUmProvID(e.target.value)}>
                {providers.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} ({formatAdapterLabel(t, p.adapter_type)})
                  </option>
                ))}
              </Select>
            </div>
            <div>
              <Label>{t('providers.upstreamId')}</Label>
              <Input required value={umCode} onChange={(e) => setUmCode(e.target.value)} placeholder="claude-sonnet-4-5" />
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div>
                <Label>{t('providers.inputPrice')}</Label>
                <Input type="number" step="0.0001" value={umIn} onChange={(e) => setUmIn(e.target.value)} />
              </div>
              <div>
                <Label>{t('providers.outputPrice')}</Label>
                <Input type="number" step="0.0001" value={umOut} onChange={(e) => setUmOut(e.target.value)} />
              </div>
              <div>
                <Label>{t('providers.cacheReadPrice')}</Label>
                <Input type="number" step="0.0001" value={umCacheRead} onChange={(e) => setUmCacheRead(e.target.value)} />
              </div>
              <div>
                <Label>{t('providers.cacheWritePrice')}</Label>
                <Input type="number" step="0.0001" value={umCacheWrite} onChange={(e) => setUmCacheWrite(e.target.value)} />
              </div>
              <div>
                <Label>{t('providers.reasoningPrice')}</Label>
                <Input type="number" step="0.0001" value={umReasoning} onChange={(e) => setUmReasoning(e.target.value)} />
              </div>
              <div>
                <Label>{t('providers.embeddingPrice')}</Label>
                <Input type="number" step="0.0001" value={umEmbed} onChange={(e) => setUmEmbed(e.target.value)} />
              </div>
            </div>
            <div className="grid grid-cols-3 gap-2">
              <div>
                <Label className="text-xs">{t('providers.longThreshold')}</Label>
                <Input type="number" value={umLongThresh} onChange={(e) => setUmLongThresh(e.target.value)} />
              </div>
              <div>
                <Label className="text-xs">{t('providers.longInputPrice')}</Label>
                <Input type="number" step="0.0001" value={umLongIn} onChange={(e) => setUmLongIn(e.target.value)} />
              </div>
              <div>
                <Label className="text-xs">{t('providers.longOutputPrice')}</Label>
                <Input type="number" step="0.0001" value={umLongOut} onChange={(e) => setUmLongOut(e.target.value)} />
              </div>
            </div>
            <div className="flex items-center gap-2">
              <Switch checked={umEnabled} onCheckedChange={setUmEnabled} />
              <Label>{t('common.enabled')}</Label>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <Button type="button" variant="outline" onClick={() => setUmOpen(false)}>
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
