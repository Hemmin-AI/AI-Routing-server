import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Activity, Eye, KeyRound, MessagesSquare, RotateCcw, Trash2 } from 'lucide-react';
import { Link } from 'react-router-dom';
import {
  api,
  APIError,
  type APIKey,
  type ConversationSessionDetail,
  type SessionSummary,
  type StoredConversationPayload,
  type UserLogEntry,
  type UserUsageStats,
} from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost } from '@/lib/currency';
import { formatDateTime, formatTokens, localDayEndISO, localDayStartISO } from '@/lib/utils';
import { formatAdapterLabel, formatLogStatusLabel } from '@/lib/labels';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Select } from '@/components/ui/select';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Alert } from '@/components/ui/alert';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { ConversationBodyDialog } from '@/components/ConversationBodyDialog';
import { ConversationTranscript } from '@/components/ConversationTranscript';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/EmptyState';

const PAGE_SIZE = 50;
type RangePreset = 'today' | '7d' | '30d' | 'custom';

function rangeBounds(preset: RangePreset, customFrom: string, customTo: string): { from?: string; to?: string } {
  const now = new Date();
  if (preset === 'today') {
    const start = new Date(now.getFullYear(), now.getMonth(), now.getDate(), 0, 0, 0, 0);
    return { from: start.toISOString(), to: now.toISOString() };
  }
  if (preset === '7d') {
    return { from: new Date(now.getTime() - 7 * 24 * 60 * 60 * 1000).toISOString(), to: now.toISOString() };
  }
  if (preset === '30d') {
    return { from: new Date(now.getTime() - 30 * 24 * 60 * 60 * 1000).toISOString(), to: now.toISOString() };
  }
  return { from: localDayStartISO(customFrom), to: localDayEndISO(customTo) };
}

export function UsageLogsPage() {
  const { t } = useTranslation();
  const { display, effectiveLogging, byokEnabled } = useAuth();
  const [keys, setKeys] = useState<APIKey[]>([]);
  const [logs, setLogs] = useState<UserLogEntry[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const loadSeqRef = useRef(0);
  const statsSeqRef = useRef(0);
  const [keyFilter, setKeyFilter] = useState('');
  const [modelFilter, setModelFilter] = useState('');
  const [protocolFilter, setProtocolFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState('');
  const [byokFilter, setByokFilter] = useState('');
  const [originFilter, setOriginFilter] = useState('');
  const [rangePreset, setRangePreset] = useState<RangePreset>('30d');
  const [customFrom, setCustomFrom] = useState('');
  const [customTo, setCustomTo] = useState('');
  const [stats, setStats] = useState<UserUsageStats | null>(null);
  const [statsLoading, setStatsLoading] = useState(false);
  const [error, setError] = useState('');

  const [bodyOpen, setBodyOpen] = useState(false);
  const [bodyLoading, setBodyLoading] = useState(false);
  const [bodyError, setBodyError] = useState('');
  const [bodyPayload, setBodyPayload] = useState<StoredConversationPayload | null>(null);
  const [bodyLog, setBodyLog] = useState<UserLogEntry | null>(null);

  const [viewMode, setViewMode] = useState<'requests' | 'sessions'>('requests');
  const [sessions, setSessions] = useState<SessionSummary[]>([]);
  const [sessionsTotal, setSessionsTotal] = useState(0);
  const [sessionPage, setSessionPage] = useState(1);
  const [sessionsLoading, setSessionsLoading] = useState(false);
  const sessionsSeqRef = useRef(0);
  const [sessionDetailOpen, setSessionDetailOpen] = useState(false);
  const [sessionDetail, setSessionDetail] = useState<ConversationSessionDetail | null>(null);
  const [sessionDetailLoading, setSessionDetailLoading] = useState(false);
  const [sessionDetailError, setSessionDetailError] = useState('');

  useEffect(() => {
    api.myKeys().then((r) => setKeys(r.keys)).catch(() => {});
  }, []);

  useEffect(() => {
    setPage(1);
    setSessionPage(1);
  }, [keyFilter, modelFilter, protocolFilter, statusFilter, byokFilter, originFilter, rangePreset, customFrom, customTo]);

  const buildFilterParams = useCallback(() => {
    const params = new URLSearchParams();
    const range = rangeBounds(rangePreset, customFrom, customTo);
    if (range.from) params.set('from', range.from);
    if (range.to) params.set('to', range.to);
    if (keyFilter) params.set('api_key_id', keyFilter);
    if (modelFilter.trim()) params.set('model', modelFilter.trim());
    if (protocolFilter) params.set('ingress_protocol', protocolFilter);
    if (statusFilter) params.set('status', statusFilter);
    if (byokFilter) params.set('is_byok', byokFilter);
    if (originFilter) params.set('origin', originFilter);
    return params;
  }, [keyFilter, modelFilter, protocolFilter, statusFilter, byokFilter, originFilter, rangePreset, customFrom, customTo]);

  const loadLogs = useCallback(async () => {
    const seq = ++loadSeqRef.current;
    setError('');
    const params = buildFilterParams();
    params.set('limit', String(PAGE_SIZE));
    params.set('offset', String(Math.max(0, (page - 1) * PAGE_SIZE)));

    try {
      const res = await api.myLogs(params);
      if (loadSeqRef.current !== seq) return;
      setLogs(res.logs);
      setTotal(res.total);
    } catch (err) {
      if (loadSeqRef.current !== seq) return;
      setError(err instanceof APIError ? err.message : 'Failed to load logs');
    }
  }, [page, buildFilterParams]);

  useEffect(() => {
    loadLogs();
  }, [loadLogs]);

  const loadSessions = useCallback(async () => {
    const seq = ++sessionsSeqRef.current;
    setSessionsLoading(true);
    setError('');
    const params = buildFilterParams();
    params.set('limit', String(PAGE_SIZE));
    params.set('offset', String(Math.max(0, (sessionPage - 1) * PAGE_SIZE)));
    try {
      const res = await api.myLogSessions(params);
      if (sessionsSeqRef.current !== seq) return;
      setSessions(res.sessions || []);
      setSessionsTotal(res.total);
    } catch (err) {
      if (sessionsSeqRef.current !== seq) return;
      setError(err instanceof APIError ? err.message : 'Failed to load sessions');
    } finally {
      if (sessionsSeqRef.current === seq) setSessionsLoading(false);
    }
  }, [sessionPage, buildFilterParams]);

  useEffect(() => {
    if (viewMode === 'sessions') {
      void loadSessions();
    }
  }, [viewMode, loadSessions]);

  const openSessionDetail = async (sessionId: string) => {
    setSessionDetailOpen(true);
    setSessionDetailLoading(true);
    setSessionDetailError('');
    setSessionDetail(null);
    try {
      const res = await api.myLogSessionDetail(sessionId);
      setSessionDetail(res);
    } catch (err) {
      setSessionDetailError(err instanceof APIError ? err.message : 'Failed to load session');
    } finally {
      setSessionDetailLoading(false);
    }
  };

  const loadStats = useCallback(async () => {
    const seq = ++statsSeqRef.current;
    setStatsLoading(true);
    const params = new URLSearchParams();
    const range = rangeBounds(rangePreset, customFrom, customTo);
    if (range.from) params.set('from', range.from);
    if (range.to) params.set('to', range.to);
    try {
      const res = await api.myUsageStats(params);
      if (statsSeqRef.current !== seq) return;
      setStats(res);
    } catch {
      if (statsSeqRef.current !== seq) return;
      setStats(null);
    } finally {
      if (statsSeqRef.current === seq) setStatsLoading(false);
    }
  }, [rangePreset, customFrom, customTo]);

  useEffect(() => {
    loadStats();
  }, [loadStats]);

  const openBody = async (id: string, entry?: UserLogEntry) => {
    setBodyOpen(true);
    setBodyLoading(true);
    setBodyError('');
    setBodyPayload(null);
    setBodyLog(entry ?? null);
    try {
      const res = await api.myLogBody(id);
      setBodyPayload(res.body);
      setBodyLog(res.log ?? entry ?? null);
    } catch (err) {
      setBodyError(err instanceof APIError ? err.message : 'Failed to load conversation body');
    } finally {
      setBodyLoading(false);
    }
  };

  const handleSoftDelete = async (id: string) => {
    setError('');
    try {
      await api.softDeleteMyLog(id);
      await loadLogs();
      await loadSessions();
      await loadStats();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Delete failed');
    }
  };

  const resetFilters = () => {
    setKeyFilter('');
    setModelFilter('');
    setProtocolFilter('');
    setStatusFilter('');
    setByokFilter('');
    setOriginFilter('');
    setRangePreset('30d');
    setCustomFrom('');
    setCustomTo('');
    setPage(1);
  };

  const hasActiveFilters = Boolean(
    keyFilter || modelFilter.trim() || protocolFilter || statusFilter || byokFilter || originFilter || rangePreset !== '30d' || customFrom || customTo,
  );

  const rangeBoundsPreview = useMemo(() => rangeBounds(rangePreset, customFrom, customTo), [rangePreset, customFrom, customTo]);
  const maxModelTokens = Math.max(1, ...(stats?.by_model || []).map((m) => m.total_tokens));
  const apiKeyOrigin = stats?.by_origin.find((o) => o.origin === 'api_key');
  const playgroundOrigin = stats?.by_origin.find((o) => o.origin === 'playground');
  const successRate =
    stats && stats.totals.requests > 0 ? Math.round((stats.totals.success / stats.totals.requests) * 100) : null;

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold">{t('logs.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('logs.userSubtitle')}</p>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}

      <Card>
        <CardHeader className="pb-3">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle>{t('logs.statsTitle')}</CardTitle>
              <CardDescription className="text-xs">{t('logs.statsDesc')}</CardDescription>
            </div>
            <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label={t('logs.rangeLabel')}>
              {(
                [
                  ['today', t('logs.rangeToday')],
                  ['7d', t('logs.range7d')],
                  ['30d', t('logs.range30d')],
                  ['custom', t('logs.rangeCustom')],
                ] as Array<[RangePreset, string]>
              ).map(([value, label]) => (
                <Button
                  key={value}
                  type="button"
                  size="sm"
                  variant={rangePreset === value ? 'default' : 'outline'}
                  aria-pressed={rangePreset === value}
                  onClick={() => setRangePreset(value)}
                >
                  {label}
                </Button>
              ))}
            </div>
          </div>
          {rangePreset === 'custom' && (
            <div className="mt-3 flex flex-wrap items-end gap-3">
              <div className="space-y-1">
                <Label htmlFor="logs-custom-from" className="text-xs">
                  {t('logs.rangeFrom')}
                </Label>
                <Input
                  id="logs-custom-from"
                  type="date"
                  className="w-40"
                  value={customFrom}
                  onChange={(e) => setCustomFrom(e.target.value)}
                />
              </div>
              <div className="space-y-1">
                <Label htmlFor="logs-custom-to" className="text-xs">
                  {t('logs.rangeTo')}
                </Label>
                <Input
                  id="logs-custom-to"
                  type="date"
                  className="w-40"
                  value={customTo}
                  onChange={(e) => setCustomTo(e.target.value)}
                />
              </div>
            </div>
          )}
          {rangeBoundsPreview.from && (
            <p className="mt-2 text-[11px] text-muted-foreground">
              {formatDateTime(rangeBoundsPreview.from)}
              {rangeBoundsPreview.to ? ` ~ ${formatDateTime(rangeBoundsPreview.to)}` : ''}
            </p>
          )}
        </CardHeader>
        <CardContent className="space-y-4">
          {statsLoading && !stats ? (
            <div className="text-sm text-muted-foreground">{t('common.loading')}</div>
          ) : !stats ? (
            <p className="text-xs text-muted-foreground">{t('logs.statsUnavailable')}</p>
          ) : (
            <>
              <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
                <div className="rounded-lg border p-3">
                  <div className="text-xs text-muted-foreground">{t('logs.statRequests')}</div>
                  <div className="mt-1 text-xl font-semibold">{formatTokens(stats.totals.requests)}</div>
                </div>
                <div className="rounded-lg border p-3">
                  <div className="text-xs text-muted-foreground">{t('logs.statTokens')}</div>
                  <div className="mt-1 text-xl font-semibold">{formatTokens(stats.totals.total_tokens)}</div>
                  <div className="mt-1 text-[11px] text-muted-foreground">
                    {t('logs.cacheColumn')}: {formatTokens(stats.totals.cache_read_tokens || 0)} /{' '}
                    {formatTokens(stats.totals.cache_write_tokens || 0)}
                  </div>
                </div>
                <div className="rounded-lg border p-3">
                  <div className="text-xs text-muted-foreground">{t('logs.statCost')}</div>
                  <div className="mt-1 text-xl font-semibold">{formatCost(stats.totals.cost_nano_usd, display)}</div>
                </div>
                <div className="rounded-lg border p-3">
                  <div className="text-xs text-muted-foreground">{t('logs.statSuccessRate')}</div>
                  <div className="mt-1 text-xl font-semibold">{successRate === null ? '—' : `${successRate}%`}</div>
                </div>
              </div>

              <div className="flex flex-wrap gap-3 text-xs">
                <div className="flex items-center gap-2 rounded-md border px-3 py-2">
                  <KeyRound className="h-3.5 w-3.5 text-primary" />
                  <span className="text-muted-foreground">{t('logs.originApiKey')}</span>
                  <span className="font-medium">{formatTokens(apiKeyOrigin?.requests ?? 0)}</span>
                </div>
                <div className="flex items-center gap-2 rounded-md border px-3 py-2">
                  <Activity className="h-3.5 w-3.5 text-primary" />
                  <span className="text-muted-foreground">{t('logs.originPlayground')}</span>
                  <span className="font-medium">{formatTokens(playgroundOrigin?.requests ?? 0)}</span>
                </div>
              </div>

              <div className="space-y-2">
                <div className="text-xs font-medium text-muted-foreground">{t('logs.byModelTitle')}</div>
                {stats.by_model.length === 0 ? (
                  <p className="text-xs text-muted-foreground">{t('logs.noLogs')}</p>
                ) : (
                  <div className="space-y-2.5">
                    {stats.by_model.map((m) => (
                      <div key={m.model} className="space-y-1">
                        <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                          <span className="font-mono truncate">{m.model}</span>
                          <span className="text-muted-foreground">
                            {t('logs.modelStatLine', {
                              requests: m.requests,
                              tokens: formatTokens(m.total_tokens),
                              cost: formatCost(m.cost_nano_usd, display),
                            })}
                          </span>
                        </div>
                        <div className="h-2 w-full overflow-hidden rounded-full bg-muted" aria-hidden="true">
                          <div
                            className="h-full rounded-full bg-primary transition-all"
                            style={{ width: `${Math.max(2, Math.round((m.total_tokens / maxModelTokens) * 100))}%` }}
                          />
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </>
          )}
        </CardContent>
      </Card>

      {keys.length > 0 && (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="text-sm flex items-center gap-1.5">
              <KeyRound className="h-4 w-4" />
              {t('logs.keyDrilldownTitle')}
            </CardTitle>
            <CardDescription className="text-xs">{t('logs.keyDrilldownDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap gap-2">
            <Button
              size="sm"
              variant={keyFilter === '' ? 'default' : 'outline'}
              onClick={() => setKeyFilter('')}
            >
              {t('common.all')}
            </Button>
            {keys.map((k) => (
              <Button
                key={k.id}
                size="sm"
                variant={keyFilter === k.id ? 'default' : 'outline'}
                onClick={() => setKeyFilter(k.id)}
              >
                <span>{k.name}</span>
                <span className="font-mono text-[11px] opacity-75">({k.key_prefix}…)</span>
                {k.status === 'revoked' && (
                  <Badge variant="secondary" className="ml-1 text-[10px]">
                    {t('common.revoked')}
                  </Badge>
                )}
              </Button>
            ))}
          </CardContent>
        </Card>
      )}

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <CardTitle>
                {viewMode === 'requests' ? t('logs.requestLogsTab') : t('logs.sessionListTitle')} (
                {viewMode === 'requests' ? total : sessionsTotal})
              </CardTitle>
              <div className="flex items-center gap-1" role="group">
                <Button
                  type="button"
                  size="sm"
                  variant={viewMode === 'requests' ? 'default' : 'outline'}
                  aria-pressed={viewMode === 'requests'}
                  onClick={() => setViewMode('requests')}
                >
                  {t('logs.viewRequests')}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant={viewMode === 'sessions' ? 'default' : 'outline'}
                  aria-pressed={viewMode === 'sessions'}
                  onClick={() => setViewMode('sessions')}
                >
                  <MessagesSquare className="h-3.5 w-3.5" />
                  {t('logs.viewSessions')}
                </Button>
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Select
                className="w-44"
                aria-label={t('logs.filterKey')}
                value={keyFilter}
                onChange={(e) => setKeyFilter(e.target.value)}
              >
                <option value="">{t('common.all')} ({t('logs.filterKey')})</option>
                {keys.map((k) => (
                  <option key={k.id} value={k.id}>
                    {k.name} ({k.key_prefix}…){k.status === 'revoked' ? ` [${t('common.revoked')}]` : ''}
                  </option>
                ))}
              </Select>
              <Input
                className="w-40"
                aria-label={t('logs.filterModel')}
                placeholder={t('logs.filterModel')}
                value={modelFilter}
                onChange={(e) => setModelFilter(e.target.value)}
              />
              <Select
                className="w-44"
                aria-label={t('logs.protocol')}
                value={protocolFilter}
                onChange={(e) => setProtocolFilter(e.target.value)}
              >
                <option value="">{t('common.all')} ({t('logs.protocol')})</option>
                <option value="openai_chat">{formatAdapterLabel(t, 'openai_chat')}</option>
                <option value="openai_responses">{formatAdapterLabel(t, 'openai_responses')}</option>
                <option value="anthropic_messages">{formatAdapterLabel(t, 'anthropic_messages')}</option>
                <option value="gemini_native">{formatAdapterLabel(t, 'gemini_native')}</option>
                <option value="openai_embeddings">{formatAdapterLabel(t, 'openai_embeddings')}</option>
                <option value="gemini_embeddings">{formatAdapterLabel(t, 'gemini_embeddings')}</option>
              </Select>
              <Select
                className="w-32"
                aria-label={t('common.status')}
                value={statusFilter}
                onChange={(e) => setStatusFilter(e.target.value)}
              >
                <option value="">{t('common.all')}</option>
                <option value="success">{formatLogStatusLabel(t, 'success')}</option>
                <option value="error">{formatLogStatusLabel(t, 'error')}</option>
                <option value="aborted">{formatLogStatusLabel(t, 'aborted')}</option>
              </Select>
              <Select
                className="w-40"
                aria-label={t('logs.originLabel')}
                value={originFilter}
                onChange={(e) => setOriginFilter(e.target.value)}
              >
                <option value="">{t('common.all')} ({t('logs.originLabel')})</option>
                <option value="api_key">{t('logs.originApiKey')}</option>
                <option value="playground">{t('logs.originPlayground')}</option>
              </Select>
              {(byokEnabled || byokFilter !== '' || logs.some((l) => l.is_byok)) && (
                <Select
                  className="w-32"
                  aria-label="BYOK"
                  value={byokFilter}
                  onChange={(e) => setByokFilter(e.target.value)}
                >
                  <option value="">{t('common.all')} (BYOK)</option>
                  <option value="false">{t('logs.sharedOnly')}</option>
                  <option value="true">BYOK</option>
                </Select>
              )}
              <Button variant="outline" size="sm" onClick={resetFilters} disabled={!hasActiveFilters}>
                <RotateCcw className="h-3.5 w-3.5" />
                {t('logs.resetFilters')}
              </Button>
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  void loadLogs();
                  if (viewMode === 'sessions') void loadSessions();
                  void loadStats();
                }}
              >
                {t('common.refresh')}
              </Button>
            </div>
          </div>
        </CardHeader>
        <CardContent>
          {viewMode === 'sessions' ? (
            sessions.length === 0 ? (
              <EmptyState
                icon={<MessagesSquare className="h-9 w-9" />}
                title={t('logs.sessionListEmpty')}
                description={t('logs.noLogs')}
                action={
                  hasActiveFilters ? (
                    <Button variant="outline" size="sm" onClick={resetFilters}>
                      {t('logs.resetFilters')}
                    </Button>
                  ) : undefined
                }
              />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('logs.sessionIdColumn')}</TableHead>
                    <TableHead>{t('logs.sessionLastAt')}</TableHead>
                    <TableHead>{t('logs.sessionRequests')}</TableHead>
                    <TableHead>{t('logs.sessionModels')}</TableHead>
                    <TableHead>{t('common.tokens')}</TableHead>
                    <TableHead>{t('logs.cacheColumn')}</TableHead>
                    <TableHead>{t('common.cost')}</TableHead>
                    <TableHead />
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {sessions.map((sess) => (
                    <TableRow
                      key={sess.session_id}
                      className="cursor-pointer"
                      onClick={() => void openSessionDetail(sess.session_id)}
                    >
                      <TableCell className="text-xs">
                        <div className="font-mono">{sess.session_id}</div>
                        {sess.session_source && (
                          <div className="text-[11px] text-muted-foreground">
                            {t(`logs.sessionSource_${sess.session_source}`, { defaultValue: sess.session_source })}
                          </div>
                        )}
                      </TableCell>
                      <TableCell className="text-xs whitespace-nowrap">
                        <div>{formatDateTime(sess.last_at)}</div>
                        <div className="text-[11px] text-muted-foreground">
                          {t('logs.sessionFirstAt')}: {formatDateTime(sess.first_at)}
                        </div>
                      </TableCell>
                      <TableCell className="text-xs">{formatTokens(sess.requests)}</TableCell>
                      <TableCell className="text-xs font-mono">
                        {sess.models.slice(0, 2).join(', ')}
                        {sess.models.length > 2 ? ` +${sess.models.length - 2}` : ''}
                      </TableCell>
                      <TableCell className="text-xs">{formatTokens(sess.total_tokens)}</TableCell>
                      <TableCell className="text-xs">
                        {formatTokens(sess.cache_read_tokens)} / {formatTokens(sess.cache_write_tokens)}
                      </TableCell>
                      <TableCell className="text-xs">{formatCost(sess.cost_nano_usd, display)}</TableCell>
                      <TableCell className="text-right">
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          onClick={(e) => {
                            e.stopPropagation();
                            void openSessionDetail(sess.session_id);
                          }}
                        >
                          <MessagesSquare className="h-3.5 w-3.5" />
                          {t('logs.sessionOpen')}
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )
          ) : logs.length === 0 ? (
            <EmptyState
              icon={<Activity className="h-9 w-9" />}
              title={t('logs.emptyUserTitle')}
              description={t('logs.noLogs')}
              action={
                hasActiveFilters ? (
                  <Button variant="outline" size="sm" onClick={resetFilters}>
                    {t('logs.resetFilters')}
                  </Button>
                ) : (
                  <Button asChild variant="outline" size="sm">
                    <Link to="/keys">{t('nav.apiKeys')}</Link>
                  </Button>
                )
              }
            />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('common.createdAt')}</TableHead>
                  <TableHead>{t('logs.originColumn')}</TableHead>
                  <TableHead>{t('logs.requestedModel')}</TableHead>
                  <TableHead>{t('logs.protocol')}</TableHead>
                  <TableHead>{t('common.tokens')} (in / out)</TableHead>
                  <TableHead>{t('logs.cacheColumn')}</TableHead>
                  <TableHead>{t('common.cost')}</TableHead>
                  <TableHead>{t('logs.latency')}</TableHead>
                  <TableHead>{t('common.status')}</TableHead>
                  <TableHead>{t('logs.bodyColumn')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {logs.map((l) => (
                  <TableRow key={l.id}>
                    <TableCell className="text-xs whitespace-nowrap">{formatDateTime(l.created_at)}</TableCell>
                    <TableCell className="text-xs">
                      {l.api_key_id ? (
                        l.api_key_name || '-'
                      ) : (
                        <Badge variant="secondary">{t('logs.originPlayground')}</Badge>
                      )}
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      {l.requested_model}
                      {l.context_1m && (
                        <Badge variant="outline" className="ml-1.5">
                          1M
                        </Badge>
                      )}
                      {l.is_byok && (
                        <Badge variant="secondary" className="ml-1.5">
                          BYOK
                        </Badge>
                      )}
                      {l.session_id && (
                        <button
                          type="button"
                          className="ml-1.5 inline-flex max-w-[140px] truncate rounded border px-1.5 py-0.5 align-middle font-sans text-[10px] text-muted-foreground hover:bg-accent hover:text-foreground"
                          title={`${t('logs.sessionId')}: ${l.session_id}`}
                          onClick={() => void openSessionDetail(l.session_id!)}
                        >
                          {l.session_id.slice(0, 14)}
                          {l.session_id.length > 14 ? '…' : ''}
                        </button>
                      )}
                    </TableCell>
                    <TableCell className="text-xs">{formatAdapterLabel(t, l.ingress_protocol)}</TableCell>
                    <TableCell className="text-xs">
                      {formatTokens(l.total_tokens)}{' '}
                      <span className="text-muted-foreground">
                        ({formatTokens(l.input_tokens)} / {formatTokens(l.output_tokens)})
                      </span>
                    </TableCell>
                    <TableCell className="text-xs whitespace-nowrap">
                      {(l.cache_read_tokens || 0) + (l.cache_write_tokens || 0) > 0 ? (
                        <>
                          {formatTokens(l.cache_read_tokens || 0)}{' '}
                          <span className="text-muted-foreground">/ {formatTokens(l.cache_write_tokens || 0)}</span>
                        </>
                      ) : (
                        <span className="text-muted-foreground">-</span>
                      )}
                    </TableCell>
                    <TableCell className="text-xs font-medium">
                      {l.is_byok ? (
                        <Badge variant="outline">BYOK</Badge>
                      ) : l.usage_status === 'unknown' ? (
                        <Badge variant="warning">{t('logs.unknown')}</Badge>
                      ) : (
                        formatCost(l.cost_nano_usd, display)
                      )}
                    </TableCell>
                    <TableCell className="text-xs">{l.latency_ms}ms</TableCell>
                    <TableCell>
                      <Badge variant={l.status === 'success' ? 'success' : 'destructive'}>
                        {formatLogStatusLabel(t, l.status)} ({l.http_status})
                      </Badge>
                    </TableCell>
                    <TableCell className="flex items-center gap-1.5">
                      {l.body_logged ? (
                        effectiveLogging?.self_view_allowed ? (
                          <Button variant="outline" size="sm" onClick={() => openBody(l.id, l)}>
                            <Eye className="h-3.5 w-3.5" />
                            {t('logs.viewBody')}
                          </Button>
                        ) : (
                          <Badge variant="secondary">{t('logs.bodyRecorded')}</Badge>
                        )
                      ) : l.body_expired ? (
                        <Badge variant="outline">{t('logs.bodyExpired')}</Badge>
                      ) : (
                        <span className="text-xs text-muted-foreground">-</span>
                      )}
                      {effectiveLogging?.self_delete_allowed && (
                        <Button
                          variant="ghost"
                          size="icon"
                          title={t('logs.softDelete')}
                          aria-label={t('logs.softDelete')}
                          onClick={() => handleSoftDelete(l.id)}
                        >
                          <Trash2 className="h-3.5 w-3.5 text-muted-foreground" />
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
          {viewMode === 'sessions'
            ? sessionsTotal > PAGE_SIZE && (
                <div className="mt-3 flex flex-wrap items-center justify-between gap-2 text-xs">
                  <span className="text-muted-foreground">
                    {t('logs.pageInfo', { page: sessionPage, totalPages: Math.max(1, Math.ceil(sessionsTotal / PAGE_SIZE)) })}
                  </span>
                  <div className="flex gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={sessionPage <= 1}
                      onClick={() => setSessionPage((p) => Math.max(1, p - 1))}
                    >
                      {t('common.previous')}
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={sessionPage >= Math.max(1, Math.ceil(sessionsTotal / PAGE_SIZE))}
                      onClick={() => setSessionPage((p) => p + 1)}
                    >
                      {t('common.next')}
                    </Button>
                  </div>
                </div>
              )
            : total > PAGE_SIZE && (
                <div className="mt-3 flex flex-wrap items-center justify-between gap-2 text-xs">
                  <span className="text-muted-foreground">
                    {t('logs.pageInfo', { page, totalPages: Math.max(1, Math.ceil(total / PAGE_SIZE)) })}
                  </span>
                  <div className="flex gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={page <= 1}
                      onClick={() => setPage((p) => Math.max(1, p - 1))}
                    >
                      {t('common.previous')}
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={page >= Math.max(1, Math.ceil(total / PAGE_SIZE))}
                      onClick={() => setPage((p) => p + 1)}
                    >
                      {t('common.next')}
                    </Button>
                  </div>
                </div>
              )}
          {viewMode === 'sessions' && sessionsLoading && sessions.length === 0 && (
            <div className="text-sm text-muted-foreground py-4">{t('common.loading')}</div>
          )}
        </CardContent>
      </Card>

      <Dialog open={sessionDetailOpen} onOpenChange={setSessionDetailOpen}>
        <DialogContent className="max-w-3xl max-h-[85vh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{t('logs.sessionDetailTitle')}</DialogTitle>
            <DialogDescription className="font-mono break-all">
              {sessionDetail?.session_id || ''}
            </DialogDescription>
          </DialogHeader>
          {sessionDetailLoading && (
            <div className="text-sm text-muted-foreground py-4">{t('common.loading')}</div>
          )}
          {sessionDetailError && <Alert variant="destructive">{sessionDetailError}</Alert>}
          {sessionDetail && !sessionDetailLoading && (
            <div className="space-y-4">
              <div>
                <div className="mb-1 text-xs font-semibold uppercase text-muted-foreground">
                  {t('logs.sessionTranscript')}
                </div>
                <div className="mb-2 text-[11px] text-muted-foreground">{t('logs.sessionTranscriptNote')}</div>
                <ConversationTranscript messages={sessionDetail.transcript} />
              </div>
              <div>
                <div className="mb-1 text-xs font-semibold uppercase text-muted-foreground">
                  {t('logs.sessionRequestsTitle')} ({sessionDetail.logs.length})
                </div>
                <div className="space-y-1.5">
                  {sessionDetail.logs.map((l) => (
                    <div
                      key={l.id}
                      className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs"
                    >
                      <div className="min-w-0 flex-1">
                        <div className="font-mono font-medium truncate">{l.requested_model}</div>
                        <div className="text-[11px] text-muted-foreground">
                          {formatDateTime(l.created_at)} · {l.api_key_name || t('logs.originPlayground')}
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                        <span className="text-muted-foreground">
                          {formatTokens(l.total_tokens)} tok
                        </span>
                        <span className="text-muted-foreground">
                          {t('logs.cacheColumn')}: {formatTokens(l.cache_read_tokens || 0)} /{' '}
                          {formatTokens(l.cache_write_tokens || 0)}
                        </span>
                        <Badge variant={l.status === 'success' ? 'success' : 'destructive'}>
                          {formatLogStatusLabel(t, l.status)}
                        </Badge>
                        {l.body_logged && effectiveLogging?.self_view_allowed && (
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            onClick={() => {
                              setSessionDetailOpen(false);
                              void openBody(l.id, l);
                            }}
                          >
                            <Eye className="h-3.5 w-3.5" />
                          </Button>
                        )}
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            </div>
          )}
          <div className="flex justify-end pt-2">
            <Button variant="outline" onClick={() => setSessionDetailOpen(false)}>
              {t('common.close')}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <ConversationBodyDialog
        open={bodyOpen}
        onOpenChange={setBodyOpen}
        body={bodyPayload}
        loading={bodyLoading}
        error={bodyError}
        log={bodyLog}
      />
    </div>
  );
}
