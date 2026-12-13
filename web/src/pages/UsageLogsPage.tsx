import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, APIError, type APIKey, type UserLogEntry } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Select } from '@/components/ui/select';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Alert } from '@/components/ui/alert';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';

export function UsageLogsPage() {
  const { t } = useTranslation();
  const { display } = useAuth();
  const [keys, setKeys] = useState<APIKey[]>([]);
  const [logs, setLogs] = useState<UserLogEntry[]>([]);
  const [total, setTotal] = useState(0);
  const [keyFilter, setKeyFilter] = useState('');
  const [modelFilter, setModelFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState('');
  const [error, setError] = useState('');

  useEffect(() => {
    api.myKeys().then((r) => setKeys(r.keys)).catch(() => {});
  }, []);

  const loadLogs = useCallback(async () => {
    setError('');
    const params = new URLSearchParams({ limit: '50', offset: '0' });
    if (keyFilter) params.set('api_key_id', keyFilter);
    if (modelFilter.trim()) params.set('model', modelFilter.trim());
    if (statusFilter) params.set('status', statusFilter);

    try {
      const res = await api.myLogs(params);
      setLogs(res.logs);
      setTotal(res.total);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to load logs');
    }
  }, [keyFilter, modelFilter, statusFilter]);

  useEffect(() => {
    loadLogs();
  }, [loadLogs]);

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold">{t('logs.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('logs.userSubtitle')}</p>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <CardTitle>
              {t('logs.requestLogsTab')} ({total})
            </CardTitle>
            <div className="flex flex-wrap items-center gap-2">
              <Select className="w-48" value={keyFilter} onChange={(e) => setKeyFilter(e.target.value)}>
                <option value="">{t('common.all')} ({t('logs.filterKey')})</option>
                {keys.map((k) => (
                  <option key={k.id} value={k.id}>
                    {k.name} ({k.key_prefix}…)
                  </option>
                ))}
              </Select>
              <Input
                className="w-44"
                placeholder={t('logs.filterModel')}
                value={modelFilter}
                onChange={(e) => setModelFilter(e.target.value)}
              />
              <Select className="w-36" value={statusFilter} onChange={(e) => setStatusFilter(e.target.value)}>
                <option value="">{t('common.all')}</option>
                <option value="success">success</option>
                <option value="error">error</option>
                <option value="aborted">aborted</option>
              </Select>
              <Button variant="outline" size="sm" onClick={loadLogs}>
                {t('common.refresh')}
              </Button>
            </div>
          </div>
        </CardHeader>
        <CardContent>
          {logs.length === 0 ? (
            <div className="text-sm text-muted-foreground">{t('logs.noLogs')}</div>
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
                    </TableCell>
                    <TableCell className="text-xs">{l.ingress_protocol}</TableCell>
                    <TableCell className="text-xs">
                      {formatTokens(l.total_tokens)}{' '}
                      <span className="text-muted-foreground">
                        ({formatTokens(l.input_tokens)} / {formatTokens(l.output_tokens)})
                      </span>
                    </TableCell>
                    <TableCell className="text-xs font-medium">
                      {l.usage_status === 'unknown' ? (
                        <Badge variant="warning">{t('logs.unknown')}</Badge>
                      ) : (
                        formatCost(l.cost_nano_usd, display)
                      )}
                    </TableCell>
                    <TableCell className="text-xs">{l.latency_ms}ms</TableCell>
                    <TableCell>
                      <Badge variant={l.status === 'success' ? 'success' : 'destructive'}>
                        {l.status} ({l.http_status})
                      </Badge>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
