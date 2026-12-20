import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Bot, Check, Copy, MessageSquare, Send, ShieldCheck, Square, Trash2, User } from 'lucide-react';
import { api, APIError, type PlaygroundModel, type PlaygroundModelPricing } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Alert } from '@/components/ui/alert';
import { EmptyState } from '@/components/EmptyState';
import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils';
import { formatCost } from '@/lib/currency';

interface TokenUsage {
  prompt: number;
  completion: number;
  total: number;
  reasoning: number;
  cached: number;
}

interface ChatMessage {
  id: string;
  role: 'user' | 'assistant';
  content: string;
  reasoning?: string;
  status: 'done' | 'pending' | 'error' | 'stopped';
  error?: string;
  usage?: TokenUsage;
  elapsedMs?: number;
  pricing?: PlaygroundModelPricing;
}

const EFFORT_ORDER = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'];

function sortReasoningEfforts(values: string[]): string[] {
  return [...values].sort((a, b) => {
    const ai = EFFORT_ORDER.indexOf(a);
    const bi = EFFORT_ORDER.indexOf(b);
    if (ai === -1 && bi === -1) return a.localeCompare(b);
    if (ai === -1) return 1;
    if (bi === -1) return -1;
    return ai - bi;
  });
}

function normalizeReasoningValue(value: unknown, depth = 0): string {
  if (depth > 4 || value == null) return '';
  if (typeof value === 'string') return value;
  if (Array.isArray(value)) {
    let out = '';
    for (const item of value) out += normalizeReasoningValue(item, depth + 1);
    return out;
  }
  if (typeof value === 'object') {
    const obj = value as Record<string, unknown>;
    const type = typeof obj.type === 'string' ? obj.type.toLowerCase() : '';
    if (type.includes('encrypted')) return '';
    for (const key of ['text', 'reasoning', 'summary', 'content', 'delta']) {
      const direct = obj[key];
      if (typeof direct === 'string') {
        if (direct) return direct;
        continue;
      }
      const nested = normalizeReasoningValue(direct, depth + 1);
      if (nested) return nested;
    }
  }
  return '';
}

function reasoningFromDelta(delta: Record<string, unknown>): string {
  const contentReasoning = normalizeReasoningValue(delta.reasoning_content);
  if (contentReasoning) return contentReasoning;
  const reasoning = normalizeReasoningValue(delta.reasoning);
  if (reasoning) return reasoning;
  return normalizeReasoningValue(delta.reasoning_details);
}

function reasoningFromMessage(
  msg: Record<string, unknown>,
  data?: Record<string, unknown>,
): string {
  const contentReasoning = normalizeReasoningValue(msg.reasoning_content);
  if (contentReasoning) return contentReasoning;
  const reasoning = normalizeReasoningValue(msg.reasoning);
  if (reasoning) return reasoning;
  const details = normalizeReasoningValue(msg.reasoning_details);
  if (details) return details;
  if (data) {
    return (
      normalizeReasoningValue(data.reasoning) ||
      normalizeReasoningValue(data.reasoning_details) ||
      ''
    );
  }
  return '';
}

function newID(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  return `m_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`;
}

function parseUsage(raw: unknown): TokenUsage | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const u = raw as Record<string, unknown>;
  const promptDetails = (u.prompt_tokens_details || {}) as Record<string, unknown>;
  const details = (u.completion_tokens_details || {}) as Record<string, unknown>;
  const prompt = Number(u.prompt_tokens) || 0;
  const completion = Number(u.completion_tokens) || 0;
  const total = Number(u.total_tokens) || prompt + completion;
  const reasoning = Number(details.reasoning_tokens ?? u.reasoning_tokens ?? 0) || 0;
  const cached = Math.min(prompt, Number(promptDetails.cached_tokens ?? 0) || 0);
  if (prompt === 0 && completion === 0 && total === 0) return undefined;
  return { prompt, completion, total, reasoning, cached };
}

function estimateCostNanoUSD(usage: TokenUsage, pricing?: PlaygroundModelPricing): number | undefined {
  if (!pricing) return undefined;
  const prompt = Math.max(0, usage.prompt);
  const completion = Math.max(0, usage.completion);
  const cached = Math.min(prompt, Math.max(0, usage.cached));
  const reasoning = Math.min(completion, Math.max(0, usage.reasoning));
  const regularPrompt = prompt - cached;
  const regularCompletion = completion - reasoning;
  const nano =
    (regularPrompt * pricing.input_nano_usd_per_mtok +
      cached * (pricing.cache_read_nano_usd_per_mtok || pricing.input_nano_usd_per_mtok) +
      regularCompletion * pricing.output_nano_usd_per_mtok +
      reasoning * (pricing.reasoning_nano_usd_per_mtok || pricing.output_nano_usd_per_mtok)) /
    1_000_000;
  return Math.round(nano);
}

function extractErrorText(raw: unknown, fallback: string): string {
  if (raw && typeof raw === 'object') {
    const obj = raw as Record<string, unknown>;
    const err = obj.error as Record<string, unknown> | string | undefined;
    if (typeof err === 'string' && err.trim()) return err;
    if (err && typeof err === 'object' && typeof err.message === 'string' && err.message.trim()) {
      return err.message;
    }
    if (typeof obj.message === 'string' && obj.message.trim()) return obj.message;
  }
  return fallback;
}

export function PlaygroundPage() {
  const { t } = useTranslation();
  const { hasPermission, effectiveLogging, display, user } = useAuth();
  const canPlayground = hasPermission('self.playground');
  const [searchParams] = useSearchParams();
  const draftKey = user?.id ? `air_playground_draft_${user.id}` : 'air_playground_draft';
  const [settingsOpen, setSettingsOpen] = useState(() => {
    try {
      return localStorage.getItem('air_playground_settings_open') !== '0';
    } catch {
      return true;
    }
  });
  const [modelSearch, setModelSearch] = useState('');
  const [models, setModels] = useState<PlaygroundModel[]>([]);
  const [modelsLoading, setModelsLoading] = useState(true);
  const [modelsError, setModelsError] = useState('');
  const [unavailableModel, setUnavailableModel] = useState('');
  const [selectedModel, setSelectedModel] = useState(() => {
    try {
      return localStorage.getItem('air_playground_model') || '';
    } catch {
      return '';
    }
  });
  const [systemPrompt, setSystemPrompt] = useState('');
  const [temperature, setTemperature] = useState('0.7');
  const [reasoningEffort, setReasoningEffort] = useState('');
  const [maxTokens, setMaxTokens] = useState('');
  const [streamEnabled, setStreamEnabled] = useState(true);
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const sessionIdRef = useRef<string>(newID());
  const [input, setInput] = useState(() => {
    try {
      return sessionStorage.getItem(draftKey) || '';
    } catch {
      return '';
    }
  });
  const [sending, setSending] = useState(false);
  const [error, setError] = useState('');
  const [copiedId, setCopiedId] = useState('');
  const abortRef = useRef<AbortController | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);

  const loadModels = useCallback(async () => {
    if (!canPlayground) {
      setModelsLoading(false);
      return;
    }
    setModelsLoading(true);
    setModelsError('');
    try {
      const res = await api.myPlaygroundModels();
      const enabled = (res.models || []).slice().sort((a, b) => a.name.localeCompare(b.name));
      setModels(enabled);
      const requested = (searchParams.get('model') || '').trim();
      if (requested && !enabled.some((m) => m.name === requested)) {
        setUnavailableModel(requested);
        setSelectedModel('');
        return;
      }
      setUnavailableModel('');
      setSelectedModel((prev) => {
        if (requested && enabled.some((m) => m.name === requested)) return requested;
        if (prev && enabled.some((m) => m.name === prev)) return prev;
        return enabled[0]?.name || '';
      });
    } catch (err) {
      setModelsError(err instanceof APIError ? err.message : t('playground.loadModelsFailed'));
    } finally {
      setModelsLoading(false);
    }
  }, [canPlayground, searchParams, t]);

  useEffect(() => {
    void loadModels();
  }, [loadModels]);

  useEffect(() => {
    try {
      if (selectedModel) localStorage.setItem('air_playground_model', selectedModel);
    } catch {
      // ignore storage failures
    }
  }, [selectedModel]);

  useEffect(() => {
    const el = scrollRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [messages]);

  useEffect(() => {
    return () => abortRef.current?.abort();
  }, []);

  useEffect(() => {
    try {
      if (input) sessionStorage.setItem(draftKey, input);
      else sessionStorage.removeItem(draftKey);
    } catch {
      // ignore storage failures
    }
  }, [draftKey, input]);

  useEffect(() => {
    try {
      localStorage.setItem('air_playground_settings_open', settingsOpen ? '1' : '0');
    } catch {
      // ignore storage failures
    }
  }, [settingsOpen]);

  const currentModel = useMemo(
    () => models.find((m) => m.name === selectedModel) || null,
    [models, selectedModel],
  );

  const supportedEfforts = useMemo(
    () => sortReasoningEfforts(currentModel?.supported_reasoning_efforts || []),
    [currentModel],
  );

  const filteredModels = useMemo(() => {
    const q = modelSearch.trim().toLowerCase();
    if (!q) return models;
    return models.filter(
      (m) => m.name.toLowerCase().includes(q) || (m.description || '').toLowerCase().includes(q),
    );
  }, [modelSearch, models]);

  const conversationUsage = useMemo(() => {
    let prompt = 0;
    let completion = 0;
    let cost = 0;
    let hasCost = false;
    let hasUsage = false;
    for (const m of messages) {
      if (m.role !== 'assistant' || !m.usage) continue;
      hasUsage = true;
      prompt += m.usage.prompt;
      completion += m.usage.completion;
      const c = estimateCostNanoUSD(m.usage, m.pricing);
      if (c !== undefined) {
        hasCost = true;
        cost += c;
      }
    }
    return { prompt, completion, cost, hasCost, hasUsage };
  }, [messages]);

  useEffect(() => {
    setReasoningEffort(currentModel?.default_reasoning_effort || '');
  }, [currentModel]);

  const patchAssistant = (id: string, patch: Partial<ChatMessage>) => {
    setMessages((prev) => prev.map((m) => (m.id === id ? { ...m, ...patch } : m)));
  };

  const stopGeneration = () => {
    abortRef.current?.abort();
  };

  const clearChat = () => {
    abortRef.current?.abort();
    setMessages([]);
    setError('');
    sessionIdRef.current = newID();
  };

  const copyMessage = async (id: string, content: string) => {
    try {
      await navigator.clipboard.writeText(content);
      setCopiedId(id);
      window.setTimeout(() => setCopiedId((prev) => (prev === id ? '' : prev)), 1800);
    } catch {
      // ignore clipboard failures
    }
  };

  const readStream = async (resp: Response, assistantId: string, started: number) => {
    const reader = resp.body?.getReader();
    if (!reader) throw new Error(t('playground.errorFallback'));
    const decoder = new TextDecoder();
    let buffer = '';
    let content = '';
    let reasoning = '';
    let usage: TokenUsage | undefined;
    let streamError = '';

    const emit = () => {
      patchAssistant(assistantId, {
        content,
        reasoning: reasoning || undefined,
        usage,
      });
    };

    const processFrame = (frame: string) => {
      const dataLines: string[] = [];
      for (const rawLine of frame.split(/\r?\n/)) {
        const line = rawLine.trim();
        if (line.startsWith('data:')) {
          dataLines.push(line.slice(5).trim());
        }
      }
      if (dataLines.length === 0) return;
      const payload = dataLines.join('\n').trim();
      if (!payload || payload === '[DONE]') return;
      let parsed: Record<string, unknown>;
      try {
        parsed = JSON.parse(payload) as Record<string, unknown>;
      } catch {
        return;
      }
      if (parsed.error) {
        streamError = extractErrorText(parsed, t('playground.errorFallback'));
        return;
      }
      if (parsed.usage) {
        const u = parseUsage(parsed.usage);
        if (u) usage = u;
      }
      const choices = parsed.choices;
      if (Array.isArray(choices) && choices.length > 0) {
        const choice = choices[0] as Record<string, unknown>;
        const delta = (choice.delta || {}) as Record<string, unknown>;
        if (typeof delta.content === 'string' && delta.content) {
          content += delta.content;
        }
        const reasoningDelta = reasoningFromDelta(delta);
        if (reasoningDelta) {
          reasoning += reasoningDelta;
        }
        const toolCalls = delta.tool_calls;
        if (Array.isArray(toolCalls) && toolCalls.length > 0) {
          const names = toolCalls
            .map((tc) => {
              const fn = (tc as Record<string, unknown>)?.function as Record<string, unknown> | undefined;
              return typeof fn?.name === 'string' ? fn.name : '';
            })
            .filter(Boolean);
          if (names.length > 0 && !content) {
            content = `[tool] ${names.join(', ')}`;
          }
        }
      }
      emit();
    };

    const flushFrames = (final: boolean) => {
      const parts = buffer.split(/\r?\n\r?\n/);
      buffer = final ? '' : parts.pop() || '';
      for (const part of parts) {
        if (part.trim()) processFrame(part);
      }
    };

    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      flushFrames(false);
    }
    buffer += decoder.decode();
    flushFrames(true);

    const elapsedMs = Math.round(performance.now() - started);
    if (streamError) {
      patchAssistant(assistantId, {
        content,
        reasoning: reasoning || undefined,
        status: 'error',
        error: streamError,
        elapsedMs,
        usage,
      });
    } else {
      patchAssistant(assistantId, {
        content,
        reasoning: reasoning || undefined,
        status: 'done',
        elapsedMs,
        usage,
      });
    }
  };

  const sendMessage = async () => {
    const text = input.trim();
    if (!selectedModel) {
      setError(t('playground.modelRequired'));
      return;
    }
    if (!text) return;
    if (sending) return;
    setError('');

    const userMsg: ChatMessage = { id: newID(), role: 'user', content: text, status: 'done' };
    const assistantId = newID();
    const assistantMsg: ChatMessage = {
      id: assistantId,
      role: 'assistant',
      content: '',
      status: 'pending',
      pricing: currentModel?.pricing,
    };

    const apiMessages: Array<{ role: string; content: string }> = [];
    if (systemPrompt.trim()) {
      apiMessages.push({ role: 'system', content: systemPrompt.trim() });
    }
    for (const m of [...messages, userMsg]) {
      if (m.role === 'user') {
        apiMessages.push({ role: 'user', content: m.content });
      } else if (m.status === 'done' || m.status === 'stopped') {
        if (m.content) apiMessages.push({ role: 'assistant', content: m.content });
      }
    }

    const tempVal = parseFloat(temperature);
    const maxVal = parseInt(maxTokens, 10);
    const body: Record<string, unknown> = {
      model: selectedModel,
      messages: apiMessages,
      stream: streamEnabled,
    };
    if (Number.isFinite(tempVal)) {
      body.temperature = Math.min(2, Math.max(0, tempVal));
    }
    if (Number.isFinite(maxVal) && maxVal > 0) {
      body.max_tokens = maxVal;
    }
    if (reasoningEffort && supportedEfforts.includes(reasoningEffort)) {
      body.reasoning_effort = reasoningEffort;
    }

    setMessages((prev) => [...prev, userMsg, assistantMsg]);
    setInput('');
    setSending(true);
    const controller = new AbortController();
    abortRef.current = controller;
    const started = performance.now();

    try {
      const resp = await api.myPlaygroundChat(body, controller.signal, sessionIdRef.current);
      const contentType = (resp.headers.get('content-type') || '').toLowerCase();
      if (!resp.ok) {
        const raw = await resp.text();
        let parsed: unknown = null;
        try {
          parsed = raw ? JSON.parse(raw) : null;
        } catch {
          // ignore
        }
        let msg = extractErrorText(parsed, `HTTP ${resp.status}`);
        const errCode =
          parsed && typeof parsed === 'object'
            ? ((parsed as Record<string, unknown>).error as Record<string, unknown> | undefined)?.code
            : undefined;
        if (errCode === 'insufficient_quota') msg = t('playground.quotaExceeded');
        else if (errCode === 'rpm_limit_exceeded') msg = t('playground.rpmLimitExceeded');
        else if (errCode === 'model_not_allowed') msg = t('playground.modelNotAllowed');
        patchAssistant(assistantId, { status: 'error', error: msg, elapsedMs: Math.round(performance.now() - started) });
        return;
      }
      if (contentType.includes('text/event-stream')) {
        await readStream(resp, assistantId, started);
      } else {
        const data = (await resp.json()) as Record<string, unknown>;
        const choices = data.choices as Array<Record<string, unknown>> | undefined;
        const msg = (choices?.[0]?.message || {}) as Record<string, unknown>;
        const content = typeof msg.content === 'string' ? msg.content : '';
        const reasoning = reasoningFromMessage(msg, data);
        const usage = parseUsage(data.usage);
        if (!content && !reasoning) {
          patchAssistant(assistantId, {
            status: 'error',
            error: t('playground.emptyResponse'),
            elapsedMs: Math.round(performance.now() - started),
            usage,
          });
        } else {
          patchAssistant(assistantId, {
            content,
            reasoning: reasoning || undefined,
            status: 'done',
            elapsedMs: Math.round(performance.now() - started),
            usage,
          });
        }
      }
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') {
        patchAssistant(assistantId, { status: 'stopped', elapsedMs: Math.round(performance.now() - started) });
      } else {
        patchAssistant(assistantId, {
          status: 'error',
          error: err instanceof Error ? err.message : t('playground.errorFallback'),
          elapsedMs: Math.round(performance.now() - started),
        });
      }
    } finally {
      if (abortRef.current === controller) abortRef.current = null;
      setSending(false);
    }
  };

  const handleComposerKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      void sendMessage();
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h1 className="text-xl sm:text-2xl font-bold break-keep">{t('playground.title')}</h1>
          <p className="text-sm text-muted-foreground mt-1">{t('playground.subtitle')}</p>
        </div>
        {canPlayground && !modelsLoading && models.length > 0 && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            aria-expanded={settingsOpen}
            onClick={() => setSettingsOpen((v) => !v)}
          >
            {settingsOpen ? t('playground.hideSettings') : t('playground.showSettings')}
          </Button>
        )}
      </div>

      {!canPlayground ? (
        <Alert variant="warning">{t('playground.noPermission')}</Alert>
      ) : (
        <>
      {error && <Alert variant="destructive">{error}</Alert>}
      {modelsError && <Alert variant="destructive">{modelsError}</Alert>}
      {unavailableModel && (
        <Alert variant="warning">{t('playground.modelUnavailable', { model: unavailableModel })}</Alert>
      )}

      {modelsLoading ? (
        <div className="text-sm text-muted-foreground">{t('common.loading')}</div>
      ) : models.length === 0 ? (
        <Card>
          <CardContent className="py-10">
            <EmptyState
              icon={<MessageSquare className="h-9 w-9" />}
              title={t('playground.noModelsTitle')}
              description={t('playground.noModelsDesc')}
              action={
                <Button asChild variant="outline">
                  <Link to={hasPermission('admin.models') ? '/admin/models' : '/'}>{t('playground.goModels')}</Link>
                </Button>
              }
            />
          </CardContent>
        </Card>
      ) : (
        <div
          className={cn(
            'grid gap-4 min-w-0',
            settingsOpen ? 'lg:grid-cols-[320px_minmax(0,1fr)]' : 'grid-cols-1',
          )}
        >
          {settingsOpen && (
            <Card className="min-w-0">
              <CardHeader>
                <div className="flex items-center justify-between gap-2">
                  <CardTitle>{t('playground.settingsTitle')}</CardTitle>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="h-7 px-2 text-xs"
                    onClick={() => setSettingsOpen(false)}
                  >
                    {t('playground.hideSettings')}
                  </Button>
                </div>
              </CardHeader>
              <CardContent className="space-y-3">
                <div className="space-y-1.5">
                  <Label htmlFor="playground-model">{t('playground.model')}</Label>
                  <Input
                    id="playground-model-search"
                    className="h-8 text-xs"
                    aria-label={t('playground.modelSearch')}
                    placeholder={t('playground.modelSearchPlaceholder')}
                    value={modelSearch}
                    onChange={(e) => setModelSearch(e.target.value)}
                  />
                  <Select
                    id="playground-model"
                    aria-label={t('playground.model')}
                    value={filteredModels.some((m) => m.name === selectedModel) ? selectedModel : ''}
                    onChange={(e) => {
                      setSelectedModel(e.target.value);
                      if (e.target.value) setUnavailableModel('');
                    }}
                  >
                    {filteredModels.length === 0 ? (
                      <option value="">{t('playground.noSearchResults')}</option>
                    ) : (
                      <>
                        <option value="">{t('playground.modelSelectPlaceholder')}</option>
                        {filteredModels.map((m) => (
                          <option key={m.name} value={m.name}>
                            {m.name}
                          </option>
                        ))}
                      </>
                    )}
                  </Select>
                  {modelSearch.trim() !== '' && filteredModels.length === 0 && (
                    <p role="status" className="text-[11px] text-muted-foreground">
                      {t('playground.noSearchResults')}
                    </p>
                  )}
                  {currentModel && (supportedEfforts.length > 0 || (currentModel.targets?.length ?? 0) > 0) && (
                    <div className="flex flex-wrap gap-1.5">
                      {supportedEfforts.length > 0 && (
                        <Badge variant="outline" className="text-[10px]">
                          {t('playground.reasoningSupported', { count: supportedEfforts.length })}
                        </Badge>
                      )}
                      {(currentModel.targets?.length ?? 0) > 0 && (
                        <Badge variant="outline" className="text-[10px]">
                          {t('playground.targetsCount', { count: currentModel.targets?.length ?? 0 })}
                        </Badge>
                      )}
                    </div>
                  )}
                  {currentModel && (currentModel.targets?.length ?? 0) > 0 && (
                    <div className="space-y-1 rounded-md border bg-muted/20 p-2 text-[11px] text-muted-foreground">
                      <div className="font-medium text-foreground">{t('playground.targetsLabel')}</div>
                      {(currentModel.targets || []).map((target) => (
                        <div key={target.id || `${target.upstream_model_id}-${target.priority}`} className="break-all">
                          {target.priority}. {target.provider_name || '-'} / {target.upstream_model_code || '-'}
                        </div>
                      ))}
                    </div>
                  )}
                  {supportedEfforts.length > 0 && (
                    <div className="space-y-1.5 pt-1">
                      <Label htmlFor="playground-reasoning-effort">{t('playground.reasoningEffort')}</Label>
                      <Select
                        id="playground-reasoning-effort"
                        value={reasoningEffort}
                        onChange={(e) => setReasoningEffort(e.target.value)}
                      >
                        <option value="">{t('playground.reasoningEffortAuto')}</option>
                        {supportedEfforts.map((effort) => (
                          <option key={effort} value={effort}>
                            {effort}
                          </option>
                        ))}
                      </Select>
                      <p className="text-[11px] text-muted-foreground">
                        {currentModel?.default_reasoning_effort
                          ? t('playground.reasoningEffortHelpWithDefault', {
                              effort: currentModel.default_reasoning_effort,
                            })
                          : t('playground.reasoningEffortHelp')}
                      </p>
                    </div>
                  )}
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="playground-system-prompt">{t('playground.systemPrompt')}</Label>
                  <textarea
                    id="playground-system-prompt"
                    className="min-h-[80px] w-full rounded-md border border-input bg-background px-3 py-2 text-xs"
                    value={systemPrompt}
                    onChange={(e) => setSystemPrompt(e.target.value)}
                    placeholder={t('playground.systemPromptPlaceholder')}
                  />
                </div>
                <details className="rounded-md border bg-muted/20 p-3">
                  <summary className="cursor-pointer select-none text-sm font-medium">
                    {t('playground.advancedSettings')}
                  </summary>
                  <div className="mt-3 space-y-3">
                    <div className="space-y-1.5">
                      <Label htmlFor="playground-temperature">{t('playground.temperature')}</Label>
                      <Input
                        id="playground-temperature"
                        type="number"
                        min="0"
                        max="2"
                        step="0.1"
                        value={temperature}
                        onChange={(e) => setTemperature(e.target.value)}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="playground-max-tokens">{t('playground.maxTokens')}</Label>
                      <Input
                        id="playground-max-tokens"
                        type="number"
                        min="1"
                        step="1"
                        value={maxTokens}
                        onChange={(e) => setMaxTokens(e.target.value)}
                        placeholder={t('playground.maxTokensPlaceholder')}
                      />
                    </div>
                    <p className="text-[11px] text-muted-foreground">{t('playground.temperatureHelp')}</p>
                    <div className="flex items-center justify-between gap-2">
                      <Label htmlFor="playground-stream">{t('playground.stream')}</Label>
                      <Switch
                        id="playground-stream"
                        aria-label={t('playground.stream')}
                        checked={streamEnabled}
                        onCheckedChange={setStreamEnabled}
                      />
                    </div>
                  </div>
                </details>
                <p className="border-t pt-2 text-[11px] text-muted-foreground">{t('playground.billingNote')}</p>
              </CardContent>
            </Card>
          )}

          <Card className="flex min-w-0 flex-col">
            <CardHeader className="pb-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="min-w-0">
                  <CardTitle>{t('playground.chatTitle')}</CardTitle>
                  <CardDescription className="flex flex-wrap items-center gap-1.5 break-words">
                    <span>{selectedModel}</span>
                    {supportedEfforts.length > 0 && (
                      <Badge variant="outline" className="text-[10px]">
                        {t('playground.reasoningSupported', { count: supportedEfforts.length })}
                      </Badge>
                    )}
                  </CardDescription>
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={clearChat}
                  disabled={messages.length === 0 && !sending}
                >
                  <Trash2 className="h-3.5 w-3.5" />
                  {t('playground.clear')}
                </Button>
              </div>
            </CardHeader>
            <CardContent className="flex min-w-0 flex-col gap-3">
              <div
                ref={scrollRef}
                className="min-h-[280px] max-h-[55vh] space-y-3 overflow-y-auto rounded-md border bg-muted/10 p-3"
              >
                {messages.length === 0 ? (
                  <div className="flex h-full min-h-[240px] flex-col items-center justify-center gap-1.5 text-center">
                    <MessageSquare className="h-8 w-8 text-muted-foreground" />
                    <div className="text-sm font-medium">{t('playground.emptyChatTitle')}</div>
                    <p className="max-w-md text-xs text-muted-foreground">{t('playground.emptyChatDesc')}</p>
                  </div>
                ) : (
                  messages.map((m) => {
                    const estimatedCost =
                      m.usage && m.pricing ? estimateCostNanoUSD(m.usage, m.pricing) : undefined;
                    return (
                    <div
                      key={m.id}
                      className={`flex min-w-0 gap-2 ${m.role === 'user' ? 'justify-end' : 'justify-start'}`}
                    >
                      {m.role === 'assistant' && (
                        <div className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-primary/10 text-primary">
                          <Bot className="h-4 w-4" />
                        </div>
                      )}
                      <div
                        className={`min-w-0 max-w-[85%] space-y-1.5 rounded-lg px-3 py-2 text-sm ${
                          m.role === 'user'
                            ? 'bg-primary text-primary-foreground'
                            : m.status === 'error'
                              ? 'border border-destructive/40 bg-destructive/5'
                              : 'border bg-background'
                        }`}
                      >
                        {m.reasoning && (
                          <details className="text-xs">
                            <summary className="cursor-pointer text-muted-foreground">{t('playground.reasoning')}</summary>
                            <div className="mt-1 whitespace-pre-wrap break-words text-muted-foreground">{m.reasoning}</div>
                          </details>
                        )}
                        {m.status === 'pending' && !m.content && !m.reasoning && (
                          <div className="animate-pulse text-xs text-muted-foreground">{t('playground.thinking')}</div>
                        )}
                        {m.content && <div className="whitespace-pre-wrap break-words">{m.content}</div>}
                        {m.status === 'error' && (
                          <div className="whitespace-pre-wrap break-words text-xs text-destructive">
                            {m.error || t('playground.errorFallback')}
                          </div>
                        )}
                        {m.status === 'stopped' && (
                          <div className="text-[11px] text-muted-foreground">{t('playground.stopped')}</div>
                        )}
                        {m.role === 'assistant' && m.status !== 'pending' && (
                          <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-muted-foreground">
                            {m.elapsedMs != null && <span>{t('playground.elapsed', { ms: m.elapsedMs })}</span>}
                            {m.usage && (
                              <span>
                                {t('playground.tokensLine', {
                                  prompt: m.usage.prompt,
                                  completion: m.usage.completion,
                                })}
                              </span>
                            )}
                            {m.usage && m.usage.reasoning > 0 && (
                              <span>{t('playground.reasoningTokens', { reasoning: m.usage.reasoning })}</span>
                            )}
                            {estimatedCost !== undefined && (
                              <span>{t('playground.estimatedCost', { cost: formatCost(estimatedCost, display) })}</span>
                            )}
                            {m.content && (
                              <button
                                type="button"
                                className="inline-flex items-center gap-1 text-muted-foreground hover:text-foreground"
                                onClick={() => copyMessage(m.id, m.content)}
                              >
                                {copiedId === m.id ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />}
                                {copiedId === m.id ? t('playground.copied') : t('playground.copy')}
                              </button>
                            )}
                          </div>
                        )}
                      </div>
                      {m.role === 'user' && (
                        <div className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground">
                          <User className="h-4 w-4" />
                        </div>
                      )}
                    </div>
                    );
                  })
                )}
              </div>
              {conversationUsage.hasUsage && (
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-md border bg-muted/20 px-3 py-2 text-[11px] text-muted-foreground">
                  <span>
                    {t('playground.conversationUsage', {
                      prompt: conversationUsage.prompt,
                      completion: conversationUsage.completion,
                    })}
                  </span>
                  {conversationUsage.hasCost && (
                    <span>
                      {t('playground.estimatedCost', {
                        cost: formatCost(conversationUsage.cost, display),
                      })}
                    </span>
                  )}
                </div>
              )}
              <div className="space-y-1.5">
                <textarea
                  className="min-h-[72px] max-h-48 w-full resize-y rounded-md border border-input bg-background px-3 py-2 text-sm"
                  aria-label={t('playground.inputLabel')}
                  value={input}
                  onChange={(e) => setInput(e.target.value)}
                  onKeyDown={handleComposerKeyDown}
                  placeholder={t('playground.inputPlaceholder')}
                />
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0 space-y-0.5">
                    {effectiveLogging?.should_log && (
                      <Link
                        to="/account?tab=privacy"
                        className="inline-flex items-center gap-1 text-[11px] text-muted-foreground hover:text-foreground"
                      >
                        <ShieldCheck className="h-3 w-3 text-primary" />
                        {t('playground.loggingIndicator')}
                      </Link>
                    )}
                    <p className="text-[11px] text-muted-foreground">{t('playground.inputHint')}</p>
                  </div>
                  {sending ? (
                    <Button type="button" variant="destructive" size="sm" onClick={stopGeneration}>
                      <Square className="h-3.5 w-3.5" />
                      {t('playground.stop')}
                    </Button>
                  ) : (
                    <Button
                      type="button"
                      size="sm"
                      onClick={() => void sendMessage()}
                      disabled={!input.trim() || !selectedModel}
                    >
                      <Send className="h-3.5 w-3.5" />
                      {t('playground.send')}
                    </Button>
                  )}
                </div>
              </div>
            </CardContent>
          </Card>
        </div>
      )}
        </>
      )}
    </div>
  );
}
