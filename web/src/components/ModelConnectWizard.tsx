import React, { useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ArrowRight, CheckCircle2, Plug, RefreshCw, Search } from 'lucide-react';
import {
  api,
  APIError,
  type DiscoveredProviderModel,
  type ProviderInstance,
  type ProviderModelImportResult,
} from '@/lib/api';
import { formatAdapterLabel } from '@/lib/labels';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';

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

export function ModelConnectWizard({
  open,
  onOpenChange,
  onDone,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const [step, setStep] = useState<1 | 2 | 3>(1);
  const [name, setName] = useState('');
  const [adapter, setAdapter] = useState('openai_chat');
  const [baseURL, setBaseURL] = useState(DEFAULT_BASE_URLS.openai_chat);
  const [apiKey, setApiKey] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [provider, setProvider] = useState<ProviderInstance | null>(null);
  const [models, setModels] = useState<DiscoveredProviderModel[]>([]);
  const [modelsLoading, setModelsLoading] = useState(false);
  const [modelsError, setModelsError] = useState('');
  const [search, setSearch] = useState('');
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [importing, setImporting] = useState(false);
  const [importResult, setImportResult] = useState<ProviderModelImportResult | null>(null);

  useEffect(() => {
    if (!open) return;
    setStep(1);
    setName('');
    setAdapter('openai_chat');
    setBaseURL(DEFAULT_BASE_URLS.openai_chat);
    setApiKey('');
    setSaving(false);
    setError('');
    setProvider(null);
    setModels([]);
    setModelsLoading(false);
    setModelsError('');
    setSearch('');
    setSelected(new Set());
    setImporting(false);
    setImportResult(null);
  }, [open]);

  const loadModels = async (providerID: string) => {
    setModelsLoading(true);
    setModelsError('');
    setModels([]);
    setSelected(new Set());
    try {
      const res = await api.discoverProviderModels(providerID);
      setModels(res.models || []);
    } catch (err) {
      setModelsError(err instanceof APIError ? err.message : t('providers.wizardDiscoverFailed'));
    } finally {
      setModelsLoading(false);
    }
  };

  const handleCreateProvider = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim() || !baseURL.trim()) return;
    setSaving(true);
    setError('');
    try {
      const payload: Record<string, unknown> = {
        name: name.trim(),
        adapter_type: adapter,
        base_url: baseURL.trim(),
        auth_type: 'api_key',
        extra_headers: {},
        enabled: true,
      };
      if (apiKey.trim()) {
        payload.credentials = { api_key: apiKey.trim() };
      }
      const created = await api.createProvider(payload);
      setProvider(created);
      setApiKey('');
      onDone();
      setStep(2);
      void loadModels(created.id);
    } catch (err) {
      setError(err instanceof APIError ? err.message : t('providers.wizardCreateFailed'));
    } finally {
      setSaving(false);
    }
  };

  const filteredModels = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return models;
    return models.filter(
      (m) =>
        m.id.toLowerCase().includes(q) ||
        (m.display_name || '').toLowerCase().includes(q),
    );
  }, [models, search]);

  const toggleModel = (id: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const selectAll = () => {
    const selectable = filteredModels.map((m) => m.id);
    setSelected((prev) => {
      const allSelected = selectable.length > 0 && selectable.every((id) => prev.has(id));
      const next = new Set(prev);
      if (allSelected) selectable.forEach((id) => next.delete(id));
      else selectable.forEach((id) => next.add(id));
      return next;
    });
  };

  const handleImport = async () => {
    if (!provider || selected.size === 0) return;
    setImporting(true);
    setError('');
    try {
      const chosen = models.filter((m) => selected.has(m.id));
      const res = await api.importProviderModels(provider.id, {
        models: chosen.map((m) => ({
          upstream_model_id: m.id,
          display_name: m.display_name || m.id,
          supported_reasoning_efforts: m.supported_reasoning_efforts || [],
          default_reasoning_effort: m.default_reasoning_effort || '',
        })),
        create_virtual_models: true,
      });
      setImportResult(res);
      setStep(3);
      onDone();
    } catch (err) {
      setError(err instanceof APIError ? err.message : t('providers.wizardImportFailed'));
    } finally {
      setImporting(false);
    }
  };

  const close = (next: boolean) => {
    if (!next) onDone();
    onOpenChange(next);
  };

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent className="max-w-xl max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t('providers.wizardTitle')}</DialogTitle>
          <DialogDescription>
            {t('providers.wizardStepOf', { step, total: 3 })} · {t(`providers.wizardStep${step}Title`)}
          </DialogDescription>
        </DialogHeader>

        <div className="mb-4 flex items-center gap-2 text-xs">
          {[1, 2, 3].map((n) => (
            <div key={n} className="flex flex-1 items-center gap-2">
              <span
                className={`flex h-6 w-6 shrink-0 items-center justify-center rounded-full font-medium ${
                  step >= n ? 'bg-primary text-primary-foreground' : 'bg-muted text-muted-foreground'
                }`}
              >
                {n}
              </span>
              <span className={step === n ? 'font-medium' : 'text-muted-foreground'}>
                {t(`providers.wizardStep${n}Title`)}
              </span>
            </div>
          ))}
        </div>

        {error && <Alert variant="destructive" className="mb-3">{error}</Alert>}

        {step === 1 && (
          <form onSubmit={handleCreateProvider} className="space-y-3">
            <p className="text-xs text-muted-foreground">{t('providers.wizardStep1Desc')}</p>
            <div className="space-y-1.5">
              <Label htmlFor="wizard-provider-name">{t('providers.providerName')}</Label>
              <Input
                id="wizard-provider-name"
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="openai-official"
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="wizard-provider-adapter">{t('providers.adapterType')}</Label>
              <Select
                id="wizard-provider-adapter"
                value={adapter}
                onChange={(e) => {
                  const next = e.target.value;
                  setAdapter(next);
                  if (DEFAULT_BASE_URLS[next]) setBaseURL(DEFAULT_BASE_URLS[next]);
                }}
              >
                {ADAPTER_TYPES.map((a) => (
                  <option key={a} value={a}>{formatAdapterLabel(t, a)}</option>
                ))}
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="wizard-provider-base">{t('providers.baseUrl')}</Label>
              <Input
                id="wizard-provider-base"
                required
                value={baseURL}
                onChange={(e) => setBaseURL(e.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="wizard-provider-key">{t('providers.apiKeySecret')}</Label>
              <Input
                id="wizard-provider-key"
                type="password"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder="sk-..."
              />
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <Button type="button" variant="outline" onClick={() => close(false)}>
                {t('common.cancel')}
              </Button>
              <Button type="submit" disabled={saving}>
                {saving ? t('common.loading') : t('providers.wizardNext')}
                <ArrowRight className="h-3.5 w-3.5" />
              </Button>
            </div>
          </form>
        )}

        {step === 2 && (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="text-xs text-muted-foreground">{t('providers.wizardStep2Desc')}</p>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => provider && void loadModels(provider.id)}
                disabled={modelsLoading || !provider}
              >
                <RefreshCw className="h-3.5 w-3.5" />
                {t('common.refresh')}
              </Button>
            </div>
            <div className="relative">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                className="pl-8"
                aria-label={t('providers.searchModels')}
                placeholder={t('providers.searchModels')}
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
            </div>
            {modelsError && <Alert variant="destructive">{modelsError}</Alert>}
            {modelsLoading ? (
              <div className="text-sm text-muted-foreground">{t('common.loading')}</div>
            ) : models.length === 0 ? (
              <div className="rounded-md border p-4 text-center text-xs text-muted-foreground">
                {t('providers.wizardNoDiscovered')}
              </div>
            ) : (
              <>
                <div className="flex items-center justify-between text-xs">
                  <Button type="button" variant="ghost" size="sm" onClick={selectAll}>
                    {t('common.selectAll')}
                  </Button>
                  <span className="text-muted-foreground">
                    {selected.size} / {models.length}
                  </span>
                </div>
                <div className="max-h-64 divide-y overflow-y-auto rounded-md border">
                  {filteredModels.map((m) => (
                    <label key={m.id} className="flex cursor-pointer items-start gap-2 px-3 py-2 text-xs hover:bg-muted/40">
                      <input
                        type="checkbox"
                        className="mt-0.5"
                        checked={selected.has(m.id)}
                        onChange={() => toggleModel(m.id)}
                      />
                      <span className="min-w-0">
                        <span className="block break-all font-mono">{m.id}</span>
                        {m.display_name && m.display_name !== m.id && (
                          <span className="block text-[11px] text-muted-foreground">{m.display_name}</span>
                        )}
                      </span>
                    </label>
                  ))}
                </div>
              </>
            )}
            <div className="flex justify-end gap-2 pt-2">
              <Button type="button" variant="outline" onClick={() => setStep(3)}>
                {t('providers.wizardSkip')}
              </Button>
              <Button type="button" onClick={() => void handleImport()} disabled={importing || selected.size === 0}>
                {importing
                  ? t('common.loading')
                  : t('providers.wizardImport', { count: selected.size })}
                <ArrowRight className="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        )}

        {step === 3 && (
          <div className="space-y-4">
            <div className="flex flex-col items-center gap-2 rounded-md border bg-muted/20 p-5 text-center">
              <CheckCircle2 className="h-9 w-9 text-emerald-500" />
              <div className="text-sm font-semibold">{t('providers.wizardDoneTitle')}</div>
              {importResult ? (
                <p className="text-xs text-muted-foreground">
                  {t('providers.discoverImported', {
                    upstream: importResult.created_upstream,
                    virtual: importResult.created_virtual,
                  })}
                </p>
              ) : (
                <p className="text-xs text-muted-foreground">{t('providers.wizardDoneSkipped')}</p>
              )}
            </div>
            <div className="space-y-2 text-xs">
              <div className="font-medium">{t('providers.wizardNextSteps')}</div>
              <div className="grid gap-2 sm:grid-cols-2">
                <Button asChild variant="outline" size="sm" className="justify-start">
                  <Link to="/admin/providers?tab=upstreams" onClick={() => close(false)}>
                    <Plug className="h-3.5 w-3.5" />
                    {t('providers.wizardSetPricing')}
                  </Link>
                </Button>
                <Button asChild variant="outline" size="sm" className="justify-start">
                  <Link to="/admin/models" onClick={() => close(false)}>
                    {t('nav.virtualModels')}
                  </Link>
                </Button>
                <Button asChild variant="outline" size="sm" className="justify-start">
                  <Link to="/admin/groups" onClick={() => close(false)}>
                    {t('nav.policyGroups')}
                  </Link>
                </Button>
                <Button asChild variant="outline" size="sm" className="justify-start">
                  <Link to="/playground" onClick={() => close(false)}>
                    {t('nav.playground')}
                  </Link>
                </Button>
              </div>
            </div>
            <div className="flex justify-end">
              <Button type="button" onClick={() => close(false)}>{t('common.close')}</Button>
            </div>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
