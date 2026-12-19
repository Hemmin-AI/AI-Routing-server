import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Activity, Eye, KeyRound, Trash2 } from 'lucide-react';
import { Link } from 'react-router-dom';
import {
  api,
  APIError,
  type APIKey,
  type StoredConversationPayload,
  type UserLogEntry,
} from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { formatAdapterLabel, formatLogStatusLabel } from '@/lib/labels';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Select } from '@/components/ui/select';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Alert } from '@/components/ui/alert';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { ConversationBodyDialog } from '@/components/ConversationBodyDialog';
import { EmptyState } from '@/components/EmptyState';

const PAGE_SIZE = 50;

export function UsageLogsPage() {
  const { t } = useTranslation();
  const { display, effectiveLogging, byokEnabled } = useAuth();
  const [keys, setKeys] = useState<APIKey[]>([]);
  const [logs, setLogs] = useState<UserLogEntry[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const loadSeqRef = useRef(0);
  const [keyFilter, setKeyFilter] = useState('');
  const [modelFilter, setModelFilter] = useState('');
  const [protocolFilter, setProtocolFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState('');
  const [byokFilter, setByokFilter] = useState('');
  const [error, setError] = useState('');

  const [bodyOpen, setBodyOpen] = useState(false);
  const [bodyLoading, setBodyLoading] = useState(false);
  const [bodyError, setBodyError] = useState('');
  const [bodyPayload, setBodyPayload] = useState<StoredConversationPayload | null>(null);

  useEffect(() => {
    api.myKeys().then((r) => setKeys(r.keys)).catch(() => {});
  }, []);

  useEffect(() => {
    setPage(1);
  }, [keyFilter, modelFilter, protocolFilter, statusFilter, byokFilter]);

  const loadLogs = useCallback(async () => {
    const seq = ++loadSeqRef.current;
    setError('');
    const params = new URLSearchParams({
      limit: String(PAGE_SIZE),
      offset: String(Math.max(0, (page - 1) * PAGE_SIZE)),
    });
    if (keyFilter) params.set('api_key_id', keyFilter);
    if (modelFilter.trim()) params.set('model', modelFilter.trim());
    if (protocolFilter) params.set('ingress_protocol', protocolFilter);
    if (statusFilter) params.set('status', statusFilter);
    if (byokFilter) params.set('is_byok', byokFilter);

    try {
      const res = await api.myLogs(params);
      if (loadSeqRef.current !== seq) return;
      setLogs(res.logs);
      setTotal(res.total);
    } catch (err) {
      if (loadSeqRef.current !== seq) return;
      setError(err instanceof APIError ? err.message : 'Failed to load logs');
    }
  }, [page, keyFilter, modelFilter, protocolFilter, statusFilter, byokFilter]);

  useEffect(() => {
    loadLogs();
  }, [loadLogs]);

  const openBody = async (id: string) => {
    setBodyOpen(true);
    setBodyLoading(true);
    setBodyError('');
    setBodyPayload(null);
    try {
      const res = await api.myLogBody(id);
      setBodyPayload(res.body);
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
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Delete failed');
    }
  };

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold">{t('logs.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('logs.userSubtitle')}</p>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}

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
            <CardTitle>
              {t('logs.requestLogsTab')} ({total})
            </CardTitle>
            <div className="flex flex-wrap items-center gap-2">
              <Select className="w-44" value={keyFilter} onChange={(e) => setKeyFilter(e.target.value)}>
                <option value="">{t('common.all')} ({t('logs.filterKey')})</option>
                {keys.map((k) => (
                  <option key={k.id} value={k.id}>
                    {k.name} ({k.key_prefix}…){k.status === 'revoked' ? ` [${t('common.revoked')}]` : ''}
                  </option>
                ))}
              </Select>
              <Input
                className="w-40"
                placeholder={t('logs.filterModel')}
                value={modelFilter}
                onChange={(e) => setModelFilter(e.target.value)}
              />
              <Select className="w-44" value={protocolFilter} onChange={(e) => setProtocolFilter(e.target.value)}>
                <option value="">{t('common.all')} ({t('logs.protocol')})</option>
                <option value="openai_chat">{formatAdapterLabel(t, 'openai_chat')}</option>
                <option value="openai_responses">{formatAdapterLabel(t, 'openai_responses')}</option>
                <option value="anthropic_messages">{formatAdapterLabel(t, 'anthropic_messages')}</option>
                <option value="gemini_native">{formatAdapterLabel(t, 'gemini_native')}</option>
                <option value="openai_embeddings">{formatAdapterLabel(t, 'openai_embeddings')}</option>
                <option value="gemini_embeddings">{formatAdapterLabel(t, 'gemini_embeddings')}</option>
              </Select>
              <Select className="w-32" value={statusFilter} onChange={(e) => setStatusFilter(e.target.value)}>
                <option value="">{t('common.all')}</option>
                <option value="success">{formatLogStatusLabel(t, 'success')}</option>
                <option value="error">{formatLogStatusLabel(t, 'error')}</option>
                <option value="aborted">{formatLogStatusLabel(t, 'aborted')}</option>
              </Select>
              {(byokEnabled || byokFilter !== '' || logs.some((l) => l.is_byok)) && (
                <Select className="w-32" value={byokFilter} onChange={(e) => setByokFilter(e.target.value)}>
                  <option value="">{t('common.all')} (BYOK)</option>
                  <option value="false">{t('logs.sharedOnly')}</option>
                  <option value="true">BYOK</option>
                </Select>
              )}
              <Button variant="outline" size="sm" onClick={loadLogs}>
                {t('common.refresh')}
              </Button>
            </div>
          </div>
        </CardHeader>
        <CardContent>
          {logs.length === 0 ? (
            <EmptyState
              icon={<Activity className="h-9 w-9" />}
              title={t('logs.emptyUserTitle')}
              description={t('logs.noLogs')}
              action={
                <Button asChild variant="outline" size="sm">
                  <Link to="/keys">{t('nav.apiKeys')}</Link>
                </Button>
              }
            />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('common.createdAt')}</TableHead>
                  <TableHead>{t('logs.filterKey')}</TableHead>
                  <TableHead>{t('logs.requestedModel')}</TableHead>
                  <TableHead>{t('logs.protocol')}</TableHead>
                  <TableHead>{t('common.tokens')} (in / out)</TableHead>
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
                    <TableCell className="text-xs">{l.api_key_name || '-'}</TableCell>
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
                    </TableCell>
                    <TableCell className="text-xs">{formatAdapterLabel(t, l.ingress_protocol)}</TableCell>
                    <TableCell className="text-xs">
                      {formatTokens(l.total_tokens)}{' '}
                      <span className="text-muted-foreground">
                        ({formatTokens(l.input_tokens)} / {formatTokens(l.output_tokens)})
                      </span>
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
                          <Button variant="outline" size="sm" onClick={() => openBody(l.id)}>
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
          {total > PAGE_SIZE && (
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
        </CardContent>
      </Card>

      <ConversationBodyDialog
        open={bodyOpen}
        onOpenChange={setBodyOpen}
        body={bodyPayload}
        loading={bodyLoading}
        error={bodyError}
      />
    </div>
  );
}
