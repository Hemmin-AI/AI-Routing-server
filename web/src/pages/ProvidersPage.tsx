import React, { useCallback, useEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Check, Copy, Download, KeyRound, LogIn, LogOut, Pencil, Plug, Plus, RefreshCw, Search, Sparkles, Trash2 } from 'lucide-react';
import {
  api,
  APIError,
  type CodexOAuthStatus,
  type DiscoveredProviderModel,
  type OpenRouterCatalogModel,
  type OpenRouterPricingApplyResult,
  type PricingTier,
  type ProviderInstance,
  type UpstreamModel,
} from '@/lib/api';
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
import { ModelConnectWizard } from '@/components/ModelConnectWizard';

const EFFORT_ORDER = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'];

function parseEffortInput(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[,\s]+/)) {
    const eff = part.trim().toLowerCase();
    if (!eff || seen.has(eff)) continue;
    seen.add(eff);
    out.push(eff);
  }
  return sortEffortLevels(out);
}

function sortEffortLevels(values: string[]): string[] {
  return [...values].sort((a, b) => {
    const ai = EFFORT_ORDER.indexOf(a);
    const bi = EFFORT_ORDER.indexOf(b);
    if (ai === -1 && bi === -1) return a.localeCompare(b);
    if (ai === -1) return 1;
    if (bi === -1) return -1;
    return ai - bi;
  });
}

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

// UI-only adapter preset: maps to adapter_type=openai_responses + auth_type=codex_oauth.
const CODEX_OAUTH_ADAPTER_OPTION = 'codex_oauth';
const CODEX_OAUTH_BASE_URL = 'https://chatgpt.com/backend-api/codex';

const EXAMPLE_HEADERS_JSON = `{
  "HTTP-Referer": "https://router.internal",
  "X-Title": "AI-Routing-server"
}`;

interface KeyPoolDraft {
  label: string;
  api_key: string;
}

interface TierDraft {
  min_tokens: string;
  input: string;
  output: string;
  cache_read: string;
  cache_write: string;
  reasoning: string;
  embedding: string;
}

const EMPTY_TIER: TierDraft = {
  min_tokens: '',
  input: '0',
  output: '0',
  cache_read: '0',
  cache_write: '0',
  reasoning: '0',
  embedding: '0',
};

function normalizeModelName(value: string): string {
  return value
    .trim()
    .toLowerCase()
    .replace(/[._\s]+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-+|-+$/g, '');
}

function tierToDraft(tier: PricingTier): TierDraft {
  return {
    min_tokens: String(tier.min_prompt_tokens),
    input: formatMTokToUSDInput(tier.input_nano_usd_per_mtok),
    output: formatMTokToUSDInput(tier.output_nano_usd_per_mtok),
    cache_read: formatMTokToUSDInput(tier.cache_read_nano_usd_per_mtok),
    cache_write: formatMTokToUSDInput(tier.cache_write_nano_usd_per_mtok),
    reasoning: formatMTokToUSDInput(tier.reasoning_nano_usd_per_mtok),
    embedding: formatMTokToUSDInput(tier.embedding_nano_usd_per_mtok),
  };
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
  const [providers, setProviders] = useState<ProviderInstance[]>([]);
  const [upstreams, setUpstreams] = useState<UpstreamModel[]>([]);
  const [wizardOpen, setWizardOpen] = useState(false);
  const [upstreamSearch, setUpstreamSearch] = useState('');
  const [upstreamProviderFilter, setUpstreamProviderFilter] = useState('');
  const [copiedModelId, setCopiedModelId] = useState('');
  const [error, setError] = useState('');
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

  const [codexProv, setCodexProv] = useState<ProviderInstance | null>(null);
  const [codexStatus, setCodexStatus] = useState<CodexOAuthStatus | null>(null);
  const [codexLoading, setCodexLoading] = useState(false);
  const [codexStarting, setCodexStarting] = useState(false);
  const [codexDeviceStarting, setCodexDeviceStarting] = useState(false);
  const [codexCompleting, setCodexCompleting] = useState(false);
  const [codexRedirectURI, setCodexRedirectURI] = useState('');
  const [codexCallbackInput, setCodexCallbackInput] = useState('');
  const [codexDevice, setCodexDevice] = useState<{
    verification_url: string;
    user_code: string;
  } | null>(null);
  const [codexError, setCodexError] = useState('');
  const [codexNotice, setCodexNotice] = useState('');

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
  const [umTiers, setUmTiers] = useState<TierDraft[]>([]);
  const [umEfforts, setUmEfforts] = useState('');
  const [umDefaultEffort, setUmDefaultEffort] = useState('');
  const [umCapNotice, setUmCapNotice] = useState('');
  const [umCapRefreshing, setUmCapRefreshing] = useState(false);
  const [umCapConfirmOpen, setUmCapConfirmOpen] = useState(false);
  const umSessionRef = useRef(0);
  const umEditingIDRef = useRef<string | null>(null);
  const [umError, setUmError] = useState('');
  const [umEnabled, setUmEnabled] = useState(true);

  const [orCatalog, setOrCatalog] = useState<OpenRouterCatalogModel[]>([]);
  const [orCatalogLoaded, setOrCatalogLoaded] = useState(false);
  const [orPickerOpen, setOrPickerOpen] = useState(false);
  const [orLoading, setOrLoading] = useState(false);
  const [orError, setOrError] = useState('');
  const [orSearch, setOrSearch] = useState('');
  const [orNotice, setOrNotice] = useState('');
  const [orBulkOpen, setOrBulkOpen] = useState(false);
  const [orBulkBusy, setOrBulkBusy] = useState(false);
  const [orBulkError, setOrBulkError] = useState('');
  const [orBulkResult, setOrBulkResult] = useState<OpenRouterPricingApplyResult | null>(null);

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
  const dmRequestRef = useRef(0);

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
  }, [load]);

  const refreshCodexStatus = useCallback(async (providerID: string) => {
    try {
      const st = await api.codexLoginStatus(providerID);
      setCodexStatus(st);
      setCodexError('');
    } catch (err) {
      setCodexError(err instanceof APIError ? err.message : t('providers.codexStatusLoadFailed'));
    }
  }, [t]);

  useEffect(() => {
    if (!codexProv) return;
    const providerID = codexProv.id;
    let cancelled = false;
    setCodexLoading(true);
    const loadNow = async () => {
      try {
        const st = await api.codexLoginStatus(providerID);
        if (!cancelled) {
          setCodexStatus(st);
          setCodexError('');
          setCodexLoading(false);
        }
      } catch (err) {
        if (!cancelled) {
          setCodexError(err instanceof APIError ? err.message : t('providers.codexStatusLoadFailed'));
          setCodexLoading(false);
        }
      }
    };
    void loadNow();
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void loadNow();
    }, 3000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [codexProv, t]);

  const openCodexDialog = (p: ProviderInstance) => {
    setCodexProv(p);
    setCodexStatus(null);
    setCodexRedirectURI('');
    setCodexCallbackInput('');
    setCodexDevice(null);
    setCodexError('');
    setCodexNotice('');
  };

  const startCodexDeviceLogin = async () => {
    if (!codexProv) return;
    setCodexDeviceStarting(true);
    setCodexError('');
    setCodexNotice('');
    try {
      const started = await api.codexDeviceLoginStart(codexProv.id);
      setCodexDevice({ verification_url: started.verification_url, user_code: started.user_code });
      setCodexNotice(t('providers.codexDeviceStarted'));
      await refreshCodexStatus(codexProv.id);
    } catch (err) {
      setCodexError(err instanceof APIError ? err.message : t('providers.codexDeviceStartFailed'));
    } finally {
      setCodexDeviceStarting(false);
    }
  };

  const copyCodexUserCode = async () => {
    if (!codexDevice?.user_code) return;
    try {
      await navigator.clipboard.writeText(codexDevice.user_code);
      setCodexNotice(t('providers.codexUserCodeCopied'));
    } catch {
      // Clipboard may be unavailable; the code stays visible for manual copy.
    }
  };

  const startCodexLogin = async () => {
    if (!codexProv) return;
    setCodexStarting(true);
    setCodexError('');
    setCodexNotice('');
    try {
      const redirectURI = codexRedirectURI.trim();
      const started = await api.codexLoginStart(
        codexProv.id,
        redirectURI ? { redirect_uri: redirectURI } : undefined,
      );
      window.open(started.authorization_url, '_blank', 'noopener,noreferrer');
      setCodexNotice(t('providers.codexLoginStarted'));
      await refreshCodexStatus(codexProv.id);
    } catch (err) {
      setCodexError(err instanceof APIError ? err.message : t('providers.codexLoginFailed'));
    } finally {
      setCodexStarting(false);
    }
  };

  const completeCodexLogin = async () => {
    if (!codexProv) return;
    const callbackURL = codexCallbackInput.trim();
    if (!callbackURL) return;
    setCodexCompleting(true);
    setCodexError('');
    setCodexNotice('');
    try {
      await api.codexLoginComplete(codexProv.id, { callback_url: callbackURL });
      setCodexCallbackInput('');
      setCodexNotice(t('providers.codexLoginCompleted'));
      await refreshCodexStatus(codexProv.id);
      await load();
    } catch (err) {
      setCodexError(err instanceof APIError ? err.message : t('providers.codexLoginCompleteFailed'));
    } finally {
      setCodexCompleting(false);
    }
  };

  const logoutCodex = async () => {
    if (!codexProv) return;
    setCodexError('');
    setCodexNotice('');
    try {
      await api.codexLogout(codexProv.id);
      await refreshCodexStatus(codexProv.id);
      await load();
    } catch (err) {
      setCodexError(err instanceof APIError ? err.message : t('providers.codexLogoutFailed'));
    }
  };

  const loadDiscovered = useCallback(async (providerID: string) => {
    if (!providerID) return;
    const reqId = ++dmRequestRef.current;
    setDmLoading(true);
    setDmError('');
    setDmModels([]);
    setDmSelected(new Set());
    try {
      const res = await api.discoverProviderModels(providerID);
      if (dmRequestRef.current !== reqId) return;
      setDmModels(res.models || []);
    } catch (err) {
      if (dmRequestRef.current !== reqId) return;
      setDmError(err instanceof APIError ? err.message : t('providers.discoverLoadFailed'));
    } finally {
      if (dmRequestRef.current === reqId) setDmLoading(false);
    }
  }, [t]);

  useEffect(() => {
    if (dmOpen && dmProviderID) {
      void loadDiscovered(dmProviderID);
    }
  }, [dmOpen, dmProviderID, loadDiscovered]);

  const openDiscovery = (providerID: string) => {
    dmRequestRef.current += 1;
    setDmNotice('');
    setDmError('');
    setDmSearch('');
    setDmSelected(new Set());
    setDmCreateVirtual(true);
    setDmProviderID(providerID || providers[0]?.id || '');
    setDmOpen(true);
  };

  const closeDiscovery = () => {
    dmRequestRef.current += 1;
    setDmLoading(false);
    setDmOpen(false);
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
    const providerID = dmProviderID;
    if (!providerID || dmSelectedModels.length === 0) return;
    const createVirtual = dmCreateVirtual;
    const modelsPayload = dmSelectedModels.map((m) => ({
      upstream_model_id: m.id,
      display_name: m.display_name || m.id,
      supported_reasoning_efforts: sortEffortLevels(m.supported_reasoning_efforts || []),
      default_reasoning_effort: m.default_reasoning_effort || '',
    }));
    setDmImporting(true);
    setDmError('');
    try {
      let createdUpstream = 0;
      let createdVirtual = 0;
      let skippedUpstream = 0;
      let skippedVirtual = 0;
      for (let offset = 0; offset < modelsPayload.length; offset += 500) {
        const res = await api.importProviderModels(providerID, {
          models: modelsPayload.slice(offset, offset + 500),
          create_virtual_models: createVirtual,
        });
        createdUpstream += res.created_upstream || 0;
        createdVirtual += res.created_virtual || 0;
        skippedUpstream += res.skipped_upstream || 0;
        skippedVirtual += res.skipped_virtual || 0;
      }
      const skipped = skippedUpstream + skippedVirtual;
      let msg = t('providers.discoverImported', {
        upstream: createdUpstream,
        virtual: createdVirtual,
      });
      if (skipped > 0) {
        msg += ` ${t('providers.discoverImportSkippedNote', { count: skipped })}`;
      }
      closeDiscovery();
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
    setPBaseURL(p.auth_type === 'codex_oauth' ? CODEX_OAUTH_BASE_URL : p.base_url);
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
      base_url: pAuthType === 'codex_oauth' ? CODEX_OAUTH_BASE_URL : pBaseURL,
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

  const loadOpenRouterCatalog = async (refresh = false) => {
    setOrLoading(true);
    setOrError('');
    try {
      const res = await api.adminOpenRouterModels(refresh);
      setOrCatalog(res.models || []);
      setOrCatalogLoaded(true);
    } catch (err) {
      setOrError(err instanceof APIError ? err.message : t('providers.orLoadFailed'));
    } finally {
      setOrLoading(false);
    }
  };

  const resetUmDialogAux = () => {
    setUmError('');
    setUmCapNotice('');
    setUmCapRefreshing(false);
    setUmCapConfirmOpen(false);
    setOrPickerOpen(false);
    setOrError('');
    setOrNotice('');
    setOrSearch('');
  };

  const closeUmDialog = () => {
    umSessionRef.current += 1;
    umEditingIDRef.current = null;
    setUmCapRefreshing(false);
    setUmCapConfirmOpen(false);
    setUmOpen(false);
  };

  const openOpenRouterPicker = () => {
    setOrPickerOpen(true);
    setOrError('');
    setOrNotice('');
    setOrSearch(umCode);
    if (!orCatalogLoaded) {
      void loadOpenRouterCatalog();
    }
  };

  const applyOpenRouterModel = (m: OpenRouterCatalogModel) => {
    setUmIn(formatMTokToUSDInput(m.input_nano_usd_per_mtok));
    setUmOut(formatMTokToUSDInput(m.output_nano_usd_per_mtok));
    setUmCacheRead(formatMTokToUSDInput(m.cache_read_nano_usd_per_mtok));
    setUmCacheWrite(formatMTokToUSDInput(m.cache_write_nano_usd_per_mtok));
    setUmReasoning(formatMTokToUSDInput(m.reasoning_nano_usd_per_mtok));
    setUmTiers((m.pricing_tiers || []).map(tierToDraft));
    setOrNotice(t('providers.orAppliedNotice', { id: m.id }));
    setOrPickerOpen(false);
  };

  const updateTier = (index: number, patch: Partial<TierDraft>) => {
    setUmTiers((prev) => prev.map((tier, i) => (i === index ? { ...tier, ...patch } : tier)));
  };

  const addTier = () => setUmTiers((prev) => [...prev, { ...EMPTY_TIER }]);

  const removeTier = (index: number) => setUmTiers((prev) => prev.filter((_, i) => i !== index));

  const applyOpenRouterBulk = async () => {
    setOrBulkBusy(true);
    setOrBulkError('');
    try {
      const res = await api.applyOpenRouterPricing();
      setOrBulkOpen(false);
      setOrBulkResult(res);
      await load();
    } catch (err) {
      setOrBulkError(err instanceof APIError ? err.message : t('providers.orBulkFailed'));
    } finally {
      setOrBulkBusy(false);
    }
  };

  const umEffortList = parseEffortInput(umEfforts);
  const umEffortOptions =
    umDefaultEffort && !umEffortList.includes(umDefaultEffort)
      ? sortEffortLevels([...umEffortList, umDefaultEffort])
      : umEffortList;

  const openNewUM = (providerID: string) => {
    umSessionRef.current += 1;
    umEditingIDRef.current = null;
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
    setUmTiers([]);
    setUmEfforts('');
    setUmDefaultEffort('');
    setUmEnabled(true);
    resetUmDialogAux();
    setUmOpen(true);
  };

  const openEditUM = (u: UpstreamModel) => {
    umSessionRef.current += 1;
    umEditingIDRef.current = u.id;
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
    const savedTiers: TierDraft[] =
      u.pricing_tiers && u.pricing_tiers.length > 0
        ? u.pricing_tiers.map(tierToDraft)
        : u.long_context_threshold_tokens > 0
          ? [
              {
                min_tokens: String(u.long_context_threshold_tokens),
                input: formatMTokToUSDInput(u.long_context_input_nano_usd_per_mtok),
                output: formatMTokToUSDInput(u.long_context_output_nano_usd_per_mtok),
                cache_read: '0',
                cache_write: '0',
                reasoning: '0',
                embedding: '0',
              },
            ]
          : [];
    setUmTiers(savedTiers);
    setUmEfforts(sortEffortLevels(u.supported_reasoning_efforts || []).join(', '));
    setUmDefaultEffort(u.default_reasoning_effort || '');
    setUmEnabled(u.enabled);
    resetUmDialogAux();
    setUmOpen(true);
  };

  const refreshUMCapabilities = async () => {
    if (!editingUM) return;
    const session = umSessionRef.current;
    const targetID = editingUM.id;
    const isCurrent = () =>
      umSessionRef.current === session && umEditingIDRef.current === targetID;
    setUmCapConfirmOpen(false);
    setUmCapRefreshing(true);
    setUmError('');
    setUmCapNotice('');
    try {
      const res = await api.refreshUpstreamModelCapabilities(targetID);
      if (!isCurrent()) return;
      setEditingUM(res.model);
      umEditingIDRef.current = res.model.id;
      setUpstreams((prev) => prev.map((item) => (item.id === res.model.id ? res.model : item)));
      const efforts = sortEffortLevels(res.model.supported_reasoning_efforts || []);
      setUmEfforts(efforts.join(', '));
      setUmDefaultEffort(res.model.default_reasoning_effort || '');
      setUmCapNotice(
        res.metadata_found && efforts.length > 0
          ? t('providers.effortRefreshFound', { count: efforts.length })
          : t('providers.effortRefreshNone'),
      );
      await load();
    } catch (err) {
      if (!isCurrent()) return;
      setUmError(err instanceof APIError ? err.message : t('providers.effortRefreshFailed'));
    } finally {
      if (umSessionRef.current === session && umEditingIDRef.current === targetID) {
        setUmCapRefreshing(false);
      }
    }
  };

  const saveUM = async (e: React.FormEvent) => {
    e.preventDefault();
    setUmError('');
    const tiers: PricingTier[] = [];
    const seenMin = new Set<number>();
    for (const tier of umTiers) {
      const min = Number(tier.min_tokens);
      if (tier.min_tokens.trim() === '' || !Number.isInteger(min) || min <= 0) {
        setUmError(t('providers.tierThresholdInvalid'));
        return;
      }
      if (seenMin.has(min)) {
        setUmError(t('providers.tierThresholdDuplicate', { min }));
        return;
      }
      seenMin.add(min);
      tiers.push({
        min_prompt_tokens: min,
        input_nano_usd_per_mtok: parseUSDInputToMTokNano(tier.input),
        output_nano_usd_per_mtok: parseUSDInputToMTokNano(tier.output),
        cache_read_nano_usd_per_mtok: parseUSDInputToMTokNano(tier.cache_read),
        cache_write_nano_usd_per_mtok: parseUSDInputToMTokNano(tier.cache_write),
        reasoning_nano_usd_per_mtok: parseUSDInputToMTokNano(tier.reasoning),
        embedding_nano_usd_per_mtok: parseUSDInputToMTokNano(tier.embedding),
      });
    }
    tiers.sort((a, b) => a.min_prompt_tokens - b.min_prompt_tokens);
    const effortList = parseEffortInput(umEfforts);
    if (effortList.length > 0 && umDefaultEffort && !effortList.includes(umDefaultEffort)) {
      setUmError(t('providers.effortDefaultNotSupported'));
      return;
    }
    const firstTier = tiers[0];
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
      pricing_tiers: tiers,
      long_context_threshold_tokens: firstTier?.min_prompt_tokens ?? 0,
      long_context_input_nano_usd_per_mtok: firstTier?.input_nano_usd_per_mtok ?? 0,
      long_context_output_nano_usd_per_mtok: firstTier?.output_nano_usd_per_mtok ?? 0,
      supported_reasoning_efforts: effortList,
      default_reasoning_effort: umDefaultEffort,
      enabled: umEnabled,
    };
    try {
      if (editingUM) {
        await api.updateUpstreamModel(editingUM.id, payload);
      } else {
        await api.createUpstreamModel(payload);
      }
      closeUmDialog();
      await load();
    } catch (err) {
      setUmError(err instanceof APIError ? err.message : t('providers.saveUpstreamFailed'));
    }
  };

  // Derived OpenRouter catalogue filters for the picker.
  const orQueryLower = orSearch.trim().toLowerCase();
  const orQueryNorm = normalizeModelName(orSearch);
  const orResults = orCatalog
    .filter((m) => {
      if (!orQueryLower && !orQueryNorm) return true;
      return (
        normalizeModelName(m.id).includes(orQueryNorm) ||
        (m.name || '').toLowerCase().includes(orQueryLower)
      );
    })
    .sort((a, b) => {
      const an = normalizeModelName(a.id);
      const bn = normalizeModelName(b.id);
      const aExact = Boolean(orQueryNorm) && (an === orQueryNorm || an.endsWith(`/${orQueryNorm}`));
      const bExact = Boolean(orQueryNorm) && (bn === orQueryNorm || bn.endsWith(`/${orQueryNorm}`));
      if (aExact !== bExact) return aExact ? -1 : 1;
      return a.id.localeCompare(b.id);
    });
  const orBulkUnmatched = orBulkResult
    ? [...orBulkResult.unmatched_models, ...orBulkResult.ambiguous_models]
    : [];

  const filteredUpstreams = upstreams.filter((u) => {
    if (upstreamProviderFilter && u.provider_instance_id !== upstreamProviderFilter) return false;
    const q = upstreamSearch.trim().toLowerCase();
    if (!q) return true;
    return (
      u.upstream_model_id.toLowerCase().includes(q) ||
      (u.display_name || '').toLowerCase().includes(q) ||
      (u.provider_name || '').toLowerCase().includes(q)
    );
  });

  const copyModelID = async (id: string, value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedModelId(id);
      window.setTimeout(() => setCopiedModelId((prev) => (prev === id ? '' : prev)), 1800);
    } catch {
      // ignore clipboard failures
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
          {canManageModels && tab === 'upstreams' && upstreams.length > 0 && (
            <Button
              variant="outline"
              onClick={() => {
                setOrBulkError('');
                setOrBulkOpen(true);
              }}
            >
              <RefreshCw className="h-4 w-4" />
              {t('providers.orBulkButton')}
            </Button>
          )}
          {canManageModels && tab === 'upstreams' && upstreams.length > 0 && providers.length > 0 && (
            <Button variant="outline" onClick={() => openNewUM('')}>
              <Plus className="h-4 w-4" />
              {t('providers.addUpstream')}
            </Button>
          )}
          {canManageProviders && tab === 'providers' && (
            <Button variant="outline" onClick={() => setWizardOpen(true)}>
              <Sparkles className="h-4 w-4" />
              {t('providers.wizardButton')}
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
      {dmNotice && <Alert variant="success">{dmNotice}</Alert>}
      {orBulkResult && (
        <Alert variant={orBulkResult.matched > 0 ? 'success' : 'warning'}>
          <div className="space-y-1 text-xs">
            <div>
              {t('providers.orBulkResult', {
                matched: orBulkResult.matched,
                unmatched: orBulkUnmatched.length,
              })}
            </div>
            {orBulkUnmatched.length > 0 && (
              <details>
                <summary className="cursor-pointer">{t('providers.orBulkUnmatchedDetails')}</summary>
                <ul className="mt-1 list-disc space-y-0.5 pl-5 font-mono text-[11px]">
                  {orBulkUnmatched.map((m, idx) => (
                    <li key={`${m}-${idx}`} className="break-all">
                      {m}
                    </li>
                  ))}
                </ul>
              </details>
            )}
          </div>
        </Alert>
      )}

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
                        {p.auth_type === 'codex_oauth' && (
                          <Button
                            variant="outline"
                            size="sm"
                            aria-label={t('providers.codexLogin')}
                            title={t('providers.codexLogin')}
                            onClick={() => openCodexDialog(p)}
                          >
                            <KeyRound className="h-3.5 w-3.5" />
                          </Button>
                        )}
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
          <p className="text-xs text-muted-foreground">{t('providers.pricePerMTokNote')}</p>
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
          <>
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <div className="relative min-w-[200px] flex-1">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                className="pl-8"
                aria-label={t('providers.searchModels')}
                placeholder={t('providers.searchModels')}
                value={upstreamSearch}
                onChange={(e) => setUpstreamSearch(e.target.value)}
              />
            </div>
            <Select
              className="w-52"
              aria-label={t('providers.providerCol')}
              value={upstreamProviderFilter}
              onChange={(e) => setUpstreamProviderFilter(e.target.value)}
            >
              <option value="">{t('common.all')} ({t('providers.providerCol')})</option>
              {providers.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </Select>
            <span className="text-xs text-muted-foreground">
              {filteredUpstreams.length} / {upstreams.length}
            </span>
          </div>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('providers.providerCol')}</TableHead>
                <TableHead>{t('providers.upstreamId')}</TableHead>
                <TableHead>{t('providers.inputPrice')}</TableHead>
                <TableHead>{t('providers.outputPrice')}</TableHead>
                <TableHead>{t('providers.embeddingPrice')}</TableHead>
                <TableHead>{t('providers.reasoningEffortsCol')}</TableHead>
                <TableHead>{t('common.status')}</TableHead>
                <TableHead>{t('common.actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filteredUpstreams.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={8} className="py-6 text-center text-xs text-muted-foreground">
                    {t('providers.noModelSearchResults')}
                  </TableCell>
                </TableRow>
              ) : filteredUpstreams.map((u) => (
                <TableRow key={u.id}>
                  <TableCell className="text-xs">{u.provider_name}</TableCell>
                  <TableCell className="font-mono text-xs">
                    <div className="flex items-center gap-1.5">
                      <span className="break-all">{u.upstream_model_id}</span>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon"
                        className="h-6 w-6 shrink-0"
                        aria-label={t('common.copy')}
                        title={t('common.copy')}
                        onClick={() => void copyModelID(u.id, u.upstream_model_id)}
                      >
                        {copiedModelId === u.id ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />}
                      </Button>
                    </div>
                  </TableCell>
                  <TableCell className="text-xs">
                    <span>${formatMTokToUSDInput(u.input_nano_usd_per_mtok)}</span>
                    {(u.pricing_tiers?.length ?? 0) > 0 && (
                      <Badge variant="outline" className="ml-1.5 text-[10px]">
                        {t('providers.tierCountBadge', { count: u.pricing_tiers?.length ?? 0 })}
                      </Badge>
                    )}
                  </TableCell>
                  <TableCell className="text-xs">${formatMTokToUSDInput(u.output_nano_usd_per_mtok)}</TableCell>
                  <TableCell className="text-xs">${formatMTokToUSDInput(u.embedding_nano_usd_per_mtok)}</TableCell>
                  <TableCell className="text-xs">
                    {(u.supported_reasoning_efforts?.length ?? 0) > 0 ? (
                      <div className="space-y-1">
                        <div className="flex flex-wrap gap-1">
                          {sortEffortLevels(u.supported_reasoning_efforts || []).map((effort) => (
                            <Badge
                              key={effort}
                              variant={effort === u.default_reasoning_effort ? 'default' : 'secondary'}
                              className="text-[10px]"
                            >
                              {effort}
                            </Badge>
                          ))}
                        </div>
                        {u.default_reasoning_effort && (
                          <div className="text-[10px] text-muted-foreground">
                            {t('providers.effortDefaultShort', { effort: u.default_reasoning_effort })}
                          </div>
                        )}
                      </div>
                    ) : (
                      <span className="text-muted-foreground">-</span>
                    )}
                  </TableCell>
                  <TableCell>
                    <Badge variant={u.enabled ? 'success' : 'secondary'} className="whitespace-nowrap">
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
          </>
          )}
        </CardContent>
      </Card>

      </>
      )}

      <ModelConnectWizard
        open={wizardOpen}
        onOpenChange={setWizardOpen}
        onDone={() => void load()}
      />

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
                value={pAuthType === 'codex_oauth' ? CODEX_OAUTH_ADAPTER_OPTION : pAdapter}
                onChange={(e) => {
                  const next = e.target.value;
                  if (next === CODEX_OAUTH_ADAPTER_OPTION) {
                    setPAdapter('openai_responses');
                    setPAuthType('codex_oauth');
                    setPBaseURL(CODEX_OAUTH_BASE_URL);
                    return;
                  }
                  setPAdapter(next);
                  if (pAuthType === 'codex_oauth') {
                    setPAuthType('api_key');
                  }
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
                <option value={CODEX_OAUTH_ADAPTER_OPTION}>
                  {formatAuthTypeLabel(t, 'codex_oauth')}
                </option>
              </Select>
            </div>
            <div>
              <Label>{t('providers.baseUrl')}</Label>
              <Input
                required
                value={pBaseURL}
                disabled={pAuthType === 'codex_oauth'}
                onChange={(e) => setPBaseURL(e.target.value)}
              />
              {pAuthType === 'codex_oauth' && (
                <p className="mt-1 text-xs text-muted-foreground">{t('providers.codexBaseUrlLocked')}</p>
              )}
            </div>
            <div className="space-y-1">
              <Label>{t('providers.authType')}</Label>
              <Select
                value={pAuthType}
                onChange={(e) => {
                  const next = e.target.value;
                  setPAuthType(next);
                  if (next === 'codex_oauth') {
                    setPAdapter('openai_responses');
                    setPBaseURL(CODEX_OAUTH_BASE_URL);
                  } else if (pAuthType === 'codex_oauth' && pBaseURL === CODEX_OAUTH_BASE_URL) {
                    setPBaseURL(DEFAULT_BASE_URLS[pAdapter] || 'https://api.openai.com');
                  }
                }}
              >
                <option value="api_key">{formatAuthTypeLabel(t, 'api_key')}</option>
                <option value="custom_header">{formatAuthTypeLabel(t, 'custom_header')}</option>
                <option value="none">{formatAuthTypeLabel(t, 'none')}</option>
                <option value="codex_oauth">{formatAuthTypeLabel(t, 'codex_oauth')}</option>
              </Select>
              <p className="text-xs text-muted-foreground">
                {pAuthType === 'api_key'
                  ? t('providers.authHelpApiKey')
                  : pAuthType === 'custom_header'
                    ? t('providers.authHelpCustomHeader')
                    : pAuthType === 'codex_oauth'
                      ? t('providers.authHelpCodexOAuth')
                      : t('providers.authHelpNone')}
              </p>
            </div>
            {pAuthType === 'codex_oauth' && (
              <Alert>{t('providers.codexDialogDesc')}</Alert>
            )}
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

      <Dialog
        open={!!codexProv}
        onOpenChange={(o) => {
          if (!o) {
            setCodexProv(null);
            setCodexStatus(null);
            setCodexRedirectURI('');
            setCodexCallbackInput('');
            setCodexDevice(null);
            setCodexError('');
            setCodexNotice('');
          }
        }}
      >
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>{t('providers.codexDialogTitle')}</DialogTitle>
          </DialogHeader>
          <div className="space-y-3">
            <p className="text-xs text-muted-foreground">{t('providers.codexDialogDesc')}</p>
            {codexProv && <div className="text-sm font-medium">{codexProv.name}</div>}
            {codexLoading && !codexStatus ? (
              <div className="py-4 text-center text-xs text-muted-foreground">{t('providers.discoverLoading')}</div>
            ) : codexStatus ? (
              <div className="rounded-md border p-3 text-xs space-y-1.5">
                <div className="flex items-center gap-2">
                  <span className="text-muted-foreground">{t('providers.codexStatusLabel')}</span>
                  <Badge variant={codexStatus.connected ? 'success' : codexStatus.login_status === 'pending' ? 'warning' : 'secondary'}>
                    {codexStatus.connected
                      ? t('providers.codexStatusConnected')
                      : codexStatus.login_status === 'pending'
                        ? t('providers.codexStatusPending')
                        : codexStatus.login_status === 'failed'
                          ? t('providers.codexStatusFailed')
                          : codexStatus.login_status === 'expired'
                            ? t('providers.codexStatusExpired')
                            : t('providers.codexStatusNotConnected')}
                  </Badge>
                </div>
                {codexStatus.email && (
                  <div>
                    <span className="text-muted-foreground">{t('providers.codexAccountLabel')}: </span>
                    {codexStatus.email}
                  </div>
                )}
                {codexStatus.plan_type && (
                  <div>
                    <span className="text-muted-foreground">{t('providers.codexPlanLabel')}: </span>
                    {codexStatus.plan_type}
                  </div>
                )}
                {codexStatus.token_expires_at && (
                  <div>
                    <span className="text-muted-foreground">{t('providers.codexTokenExpiresLabel')}: </span>
                    {new Date(codexStatus.token_expires_at).toLocaleString()}
                  </div>
                )}
                {codexStatus.error && (
                  <Alert variant="destructive">{codexStatus.error}</Alert>
                )}
              </div>
            ) : null}
            {codexNotice && <Alert>{codexNotice}</Alert>}
            {codexError && <Alert variant="destructive">{codexError}</Alert>}
            {(codexDevice || codexStatus?.user_code) && (
              <div className="space-y-2 rounded-md border border-primary/40 bg-primary/5 p-3">
                <div className="text-xs font-semibold">{t('providers.codexDeviceTitle')}</div>
                <ol className="list-decimal pl-4 text-xs space-y-2">
                  <li>
                    <a
                      href={codexDevice?.verification_url || codexStatus?.verification_url}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="text-primary underline break-all"
                    >
                      {codexDevice?.verification_url || codexStatus?.verification_url}
                    </a>{' '}
                    {t('providers.codexDeviceStep1')}
                  </li>
                  <li>
                    {t('providers.codexDeviceStep2')}
                    <div className="mt-1 flex items-center gap-2">
                      <code className="rounded bg-background px-2 py-1 text-base font-bold tracking-widest">
                        {codexDevice?.user_code || codexStatus?.user_code}
                      </code>
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={() => void copyCodexUserCode()}
                      >
                        <Copy className="h-3.5 w-3.5" />
                        {t('common.copy')}
                      </Button>
                    </div>
                  </li>
                  <li>{t('providers.codexDeviceStep3')}</li>
                </ol>
              </div>
            )}
            <div className="flex flex-wrap justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => setCodexProv(null)}>
                {t('common.close')}
              </Button>
              {codexProv && (
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => void refreshCodexStatus(codexProv.id)}
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  {t('providers.codexRefreshStatus')}
                </Button>
              )}
              {codexProv && codexStatus?.connected && (
                <Button type="button" variant="destructive" onClick={() => void logoutCodex()}>
                  <LogOut className="h-3.5 w-3.5" />
                  {t('providers.codexLogout')}
                </Button>
              )}
              <Button
                type="button"
                onClick={() => void startCodexDeviceLogin()}
                disabled={codexDeviceStarting || !codexProv}
              >
                <LogIn className="h-3.5 w-3.5" />
                {t('providers.codexStartLogin')}
              </Button>
            </div>
            <details className="rounded-md border p-3 text-xs">
              <summary className="cursor-pointer font-medium">{t('providers.codexAdvancedLogin')}</summary>
              <div className="mt-3 space-y-3">
                <div className="space-y-1.5">
                  <Label className="text-xs">{t('providers.codexRedirectUriLabel')}</Label>
                  <Input
                    value={codexRedirectURI}
                    onChange={(e) => setCodexRedirectURI(e.target.value)}
                    placeholder="http://127.0.0.1:1455/auth/callback"
                  />
                  <p className="text-[11px] text-muted-foreground">{t('providers.codexRedirectUriHelp')}</p>
                </div>
                <p className="text-[11px] text-muted-foreground break-all">
                  {t('providers.codexCallbackHint', { url: `${window.location.origin}/api/codex/oauth/callback` })}
                </p>
                <div className="space-y-1.5">
                  <Label className="text-xs">{t('providers.codexCallbackLabel')}</Label>
                  <textarea
                    className="w-full min-h-[64px] rounded-md border border-input bg-background px-3 py-2 text-xs font-mono"
                    value={codexCallbackInput}
                    onChange={(e) => setCodexCallbackInput(e.target.value)}
                    placeholder={t('providers.codexCallbackPlaceholder')}
                  />
                  <p className="text-[11px] text-muted-foreground">{t('providers.codexCallbackHelp')}</p>
                  <div className="flex flex-wrap justify-end gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => void startCodexLogin()}
                      disabled={codexStarting || !codexProv}
                    >
                      {t('providers.codexStartBrowserLogin')}
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => void completeCodexLogin()}
                      disabled={codexCompleting || !codexProv || !codexCallbackInput.trim()}
                    >
                      <Check className="h-3.5 w-3.5" />
                      {t('providers.codexCompleteAction')}
                    </Button>
                  </div>
                </div>
              </div>
            </details>
          </div>
        </DialogContent>
      </Dialog>

      <Dialog
        open={dmOpen}
        onOpenChange={(o) => {
          if (o) setDmOpen(true);
          else closeDiscovery();
        }}
      >
        <DialogContent className="max-w-2xl">
          <DialogHeader>
            <DialogTitle>{t('providers.discoverTitle')}</DialogTitle>
          </DialogHeader>
          <div className="space-y-3">
            <p className="text-xs text-muted-foreground">{t('providers.discoverDesc')}</p>
            <div>
              <Label>{t('providers.providerCol')}</Label>
              <Select
                value={dmProviderID}
                disabled={dmImporting}
                onChange={(e) => {
                  const next = e.target.value;
                  if (next === dmProviderID) return;
                  dmRequestRef.current += 1;
                  setDmModels([]);
                  setDmSelected(new Set());
                  setDmError('');
                  setDmProviderID(next);
                }}
              >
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
                            {(m.supported_reasoning_efforts?.length ?? 0) > 0 && (
                              <div className="mt-1 flex flex-wrap gap-1">
                                {sortEffortLevels(m.supported_reasoning_efforts || []).map((effort) => (
                                  <Badge
                                    key={effort}
                                    variant={effort === m.default_reasoning_effort ? 'default' : 'secondary'}
                                    className="text-[10px]"
                                    title={
                                      effort === m.default_reasoning_effort
                                        ? t('providers.effortDefaultShort', { effort })
                                        : undefined
                                    }
                                  >
                                    {effort}
                                  </Badge>
                                ))}
                              </div>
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

      <Dialog
        open={umOpen}
        onOpenChange={(o) => {
          if (o) setUmOpen(true);
          else closeUmDialog();
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{editingUM ? t('providers.editUpstream') : t('providers.addUpstream')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={saveUM} className="space-y-3">
            <div>
              <Label htmlFor="um-provider">{t('providers.providerCol')}</Label>
              <Select id="um-provider" value={umProvID} onChange={(e) => setUmProvID(e.target.value)}>
                {providers.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} ({formatAdapterLabel(t, p.adapter_type)})
                  </option>
                ))}
              </Select>
            </div>
            <div>
              <Label htmlFor="um-model-id">{t('providers.upstreamId')}</Label>
              <Input id="um-model-id" required value={umCode} onChange={(e) => setUmCode(e.target.value)} placeholder="claude-sonnet-4-5" />
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <Label>{t('providers.pricingSection')}</Label>
              <Button type="button" variant="outline" size="sm" onClick={openOpenRouterPicker}>
                <Download className="h-3.5 w-3.5" />
                {t('providers.orFetchButton')}
              </Button>
            </div>
            {orNotice && <Alert variant="success">{orNotice}</Alert>}
            {orPickerOpen && (
              <div className="space-y-2 rounded-md border p-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Label>{t('providers.orPickerTitle')}</Label>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => loadOpenRouterCatalog(true)}
                    disabled={orLoading}
                  >
                    <RefreshCw className="h-3.5 w-3.5" />
                    {t('providers.orRefresh')}
                  </Button>
                </div>
                <p className="text-xs text-muted-foreground">{t('providers.orPickerDesc')}</p>
                {orError && <Alert variant="destructive">{orError}</Alert>}
                <div className="relative">
                  <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
                  <Input
                    className="pl-8"
                    value={orSearch}
                    onChange={(e) => setOrSearch(e.target.value)}
                    placeholder={t('providers.orSearchPlaceholder')}
                  />
                </div>
                {orLoading ? (
                  <div className="py-4 text-center text-xs text-muted-foreground">{t('providers.orLoading')}</div>
                ) : (
                  <div className="max-h-56 divide-y overflow-y-auto rounded-md border">
                    {orResults.length === 0 ? (
                      <div className="p-3 text-center text-xs text-muted-foreground">{t('providers.orNoResults')}</div>
                    ) : (
                      orResults.slice(0, 80).map((m) => (
                        <button
                          key={m.id}
                          type="button"
                          onClick={() => applyOpenRouterModel(m)}
                          className="w-full px-3 py-2 text-left hover:bg-muted/50"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <span className="break-all font-mono text-xs">{m.id}</span>
                            <span className="shrink-0 text-xs text-muted-foreground">
                              ${formatMTokToUSDInput(m.input_nano_usd_per_mtok)} / $
                              {formatMTokToUSDInput(m.output_nano_usd_per_mtok)}
                            </span>
                          </div>
                          <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground">
                            <span className="break-all">{m.name}</span>
                            {(m.pricing_tiers?.length ?? 0) > 0 && (
                              <Badge variant="secondary" className="text-[10px]">
                                {t('providers.orTierBadge', { count: m.pricing_tiers.length })}
                              </Badge>
                            )}
                          </div>
                        </button>
                      ))
                    )}
                  </div>
                )}
                {orResults.length > 80 && (
                  <p className="text-[11px] text-muted-foreground">
                    {t('providers.orMoreResults', { count: orResults.length })}
                  </p>
                )}
              </div>
            )}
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
            <div className="space-y-2 rounded-md border p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="min-w-0">
                  <Label>{t('providers.tierSection')}</Label>
                  <p className="text-xs text-muted-foreground">{t('providers.tierSectionHelp')}</p>
                </div>
                <Button type="button" variant="outline" size="sm" onClick={addTier}>
                  <Plus className="h-3.5 w-3.5" />
                  {t('providers.addTier')}
                </Button>
              </div>
              {umTiers.length === 0 ? (
                <p className="text-xs text-muted-foreground">{t('providers.noTiers')}</p>
              ) : (
                umTiers.map((tier, idx) => (
                  <div key={idx} className="space-y-2 rounded-md border bg-muted/20 p-2">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-xs font-medium">{t('providers.tierIndex', { n: idx + 1 })}</span>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon"
                        aria-label={t('common.delete')}
                        title={t('common.delete')}
                        onClick={() => removeTier(idx)}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                      <div>
                        <Label className="text-xs">{t('providers.tierThreshold')}</Label>
                        <Input
                          type="number"
                          min="1"
                          step="1"
                          value={tier.min_tokens}
                          onChange={(e) => updateTier(idx, { min_tokens: e.target.value })}
                          placeholder={t('providers.tierThresholdPlaceholder')}
                        />
                      </div>
                      <div>
                        <Label className="text-xs">{t('providers.inputPrice')}</Label>
                        <Input
                          type="number"
                          step="0.0001"
                          value={tier.input}
                          onChange={(e) => updateTier(idx, { input: e.target.value })}
                        />
                      </div>
                      <div>
                        <Label className="text-xs">{t('providers.outputPrice')}</Label>
                        <Input
                          type="number"
                          step="0.0001"
                          value={tier.output}
                          onChange={(e) => updateTier(idx, { output: e.target.value })}
                        />
                      </div>
                      <div>
                        <Label className="text-xs">{t('providers.cacheReadPrice')}</Label>
                        <Input
                          type="number"
                          step="0.0001"
                          value={tier.cache_read}
                          onChange={(e) => updateTier(idx, { cache_read: e.target.value })}
                        />
                      </div>
                      <div>
                        <Label className="text-xs">{t('providers.cacheWritePrice')}</Label>
                        <Input
                          type="number"
                          step="0.0001"
                          value={tier.cache_write}
                          onChange={(e) => updateTier(idx, { cache_write: e.target.value })}
                        />
                      </div>
                      <div>
                        <Label className="text-xs">{t('providers.reasoningPrice')}</Label>
                        <Input
                          type="number"
                          step="0.0001"
                          value={tier.reasoning}
                          onChange={(e) => updateTier(idx, { reasoning: e.target.value })}
                        />
                      </div>
                      <div>
                        <Label className="text-xs">{t('providers.embeddingPrice')}</Label>
                        <Input
                          type="number"
                          step="0.0001"
                          value={tier.embedding}
                          onChange={(e) => updateTier(idx, { embedding: e.target.value })}
                        />
                      </div>
                    </div>
                  </div>
                ))
              )}
              {umTiers.length > 0 && <p className="text-[11px] text-muted-foreground">{t('providers.tierInheritHelp')}</p>}
            </div>
            <div className="space-y-2 rounded-md border p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="min-w-0">
                  <Label>{t('providers.effortSection')}</Label>
                  <p className="text-xs text-muted-foreground">{t('providers.effortSectionHelp')}</p>
                </div>
                {editingUM && (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => setUmCapConfirmOpen(true)}
                    disabled={umCapRefreshing}
                  >
                    <RefreshCw className={`h-3.5 w-3.5 ${umCapRefreshing ? 'animate-spin' : ''}`} />
                    {umCapRefreshing ? t('common.loading') : t('providers.effortRefreshButton')}
                  </Button>
                )}
              </div>
              {umCapConfirmOpen && (
                <Alert variant="warning">
                  <div className="w-full space-y-2">
                    <div className="text-sm font-medium">{t('providers.effortRefreshConfirmTitle')}</div>
                    <div className="text-xs">{t('providers.effortRefreshConfirmDesc')}</div>
                    <div className="flex justify-end gap-2">
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={() => setUmCapConfirmOpen(false)}
                        disabled={umCapRefreshing}
                      >
                        {t('common.cancel')}
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        onClick={() => void refreshUMCapabilities()}
                        disabled={umCapRefreshing}
                      >
                        {t('providers.effortRefreshConfirmAction')}
                      </Button>
                    </div>
                  </div>
                </Alert>
              )}
              {umCapNotice && <Alert variant="success">{umCapNotice}</Alert>}
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <div>
                  <Label className="text-xs">{t('providers.effortSupportedLabel')}</Label>
                  <Input
                    value={umEfforts}
                    onChange={(e) => setUmEfforts(e.target.value)}
                    placeholder="none, low, medium, high"
                  />
                </div>
                <div>
                  <Label className="text-xs">{t('providers.effortDefaultLabel')}</Label>
                  <Select value={umDefaultEffort} onChange={(e) => setUmDefaultEffort(e.target.value)}>
                    <option value="">{t('providers.effortDefaultNone')}</option>
                    {umEffortOptions.map((effort) => (
                      <option key={effort} value={effort}>
                        {effort}
                      </option>
                    ))}
                  </Select>
                </div>
              </div>
              <p className="text-[11px] text-muted-foreground">{t('providers.effortLevelsHint')}</p>
            </div>
            {umError && <Alert variant="destructive">{umError}</Alert>}
            <div className="flex items-center gap-2">
              <Switch checked={umEnabled} onCheckedChange={setUmEnabled} />
              <Label>{t('common.enabled')}</Label>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <Button type="button" variant="outline" onClick={closeUmDialog}>
                {t('common.cancel')}
              </Button>
              <Button type="submit">{t('common.save')}</Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={orBulkOpen} onOpenChange={setOrBulkOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('providers.orBulkTitle')}</DialogTitle>
          </DialogHeader>
          <div className="space-y-3">
            <p className="text-sm text-muted-foreground">{t('providers.orBulkDesc')}</p>
            {orBulkError && <Alert variant="destructive">{orBulkError}</Alert>}
            <div className="flex justify-end gap-2 pt-1">
              <Button type="button" variant="outline" onClick={() => setOrBulkOpen(false)} disabled={orBulkBusy}>
                {t('common.cancel')}
              </Button>
              <Button type="button" onClick={applyOpenRouterBulk} disabled={orBulkBusy}>
                {orBulkBusy ? t('common.loading') : t('providers.orBulkConfirm')}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
