import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { RefreshCw, ScrollText, Search, ShieldCheck } from 'lucide-react';
import { api, APIError, type AuditLogEntry } from '@/lib/api';
import { formatDateTime } from '@/lib/utils';
import {
  formatAuditActionLabel,
  formatAuditTargetTypeLabel,
  summarizeAuditDetails,
} from '@/lib/labels';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { EmptyState } from '@/components/EmptyState';

export function AuditLogsPage() {
  const { t } = useTranslation();
  const [logs, setLogs] = useState<AuditLogEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [search, setSearch] = useState('');
  const [selected, setSelected] = useState<AuditLogEntry | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const res = await api.adminAuditLogs();
      setLogs(res.audit_logs || []);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to load audit logs');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const filteredLogs = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return logs;
    return logs.filter((log) => {
      const action = formatAuditActionLabel(t, log.action).toLowerCase();
      const target = formatAuditTargetTypeLabel(t, log.target_type).toLowerCase();
      return (
        action.includes(q) ||
        target.includes(q) ||
        log.action.toLowerCase().includes(q) ||
        (log.actor_email || '').toLowerCase().includes(q) ||
        log.target_id.toLowerCase().includes(q) ||
        JSON.stringify(log.details || {}).toLowerCase().includes(q)
      );
    });
  }, [logs, search, t]);

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-bold">{t('nav.auditLogs')}</h1>
          <p className="text-sm text-muted-foreground mt-1">{t('logs.auditSubtitle')}</p>
        </div>
        <Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
          <RefreshCw className="h-3.5 w-3.5" />
          {t('common.refresh')}
        </Button>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}

      <Card>
        <CardHeader className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <CardTitle className="flex items-center gap-2">
              <ShieldCheck className="h-4 w-4 text-primary" />
              {t('audit.title')}
            </CardTitle>
            <div className="relative w-full sm:w-64">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                className="pl-8"
                aria-label={t('audit.searchPlaceholder')}
                placeholder={t('audit.searchPlaceholder')}
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
            </div>
          </div>
        </CardHeader>
        <CardContent>
          {loading ? (
            <div className="text-sm text-muted-foreground">{t('common.loading')}</div>
          ) : filteredLogs.length === 0 ? (
            <EmptyState
              icon={<ScrollText className="h-9 w-9" />}
              title={t('logs.auditEmptyTitle')}
              description={t('logs.auditEmptyDesc')}
            />
          ) : (
            <Table className="min-w-[0px]">
              <TableHeader>
                <TableRow>
                  <TableHead className="whitespace-nowrap">{t('common.createdAt')}</TableHead>
                  <TableHead>{t('logs.auditActorCol')}</TableHead>
                  <TableHead>{t('logs.auditActionCol')}</TableHead>
                  <TableHead>{t('logs.auditTargetCol')}</TableHead>
                  <TableHead>{t('audit.detailsCol')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filteredLogs.map((log) => (
                  <TableRow key={log.id}>
                    <TableCell className="whitespace-nowrap text-xs">{formatDateTime(log.created_at)}</TableCell>
                    <TableCell className="max-w-[160px] truncate text-xs" title={log.actor_email || '-'}>
                      {log.actor_email || '-'}
                    </TableCell>
                    <TableCell className="text-xs">
                      <Badge variant="outline" className="whitespace-nowrap">
                        {formatAuditActionLabel(t, log.action)}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-xs">
                      <div>{formatAuditTargetTypeLabel(t, log.target_type)}</div>
                      <div className="font-mono text-[10px] text-muted-foreground">{log.target_id.slice(0, 8)}</div>
                    </TableCell>
                    <TableCell className="text-xs">
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        className="h-7 px-2 text-xs"
                        onClick={() => setSelected(log)}
                      >
                        {summarizeAuditDetails(log.details)}
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Dialog open={selected !== null} onOpenChange={(open) => !open && setSelected(null)}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>{selected ? formatAuditActionLabel(t, selected.action) : ''}</DialogTitle>
            <DialogDescription>
              {selected
                ? `${formatDateTime(selected.created_at)} · ${selected.actor_email || '-'}`
                : ''}
            </DialogDescription>
          </DialogHeader>
          {selected && (
            <div className="space-y-3 text-xs">
              <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5">
                <dt className="text-muted-foreground">{t('logs.auditActionCol')}</dt>
                <dd className="font-mono break-all">{selected.action}</dd>
                <dt className="text-muted-foreground">{t('logs.auditTargetCol')}</dt>
                <dd className="break-all">
                  {formatAuditTargetTypeLabel(t, selected.target_type)} ·{' '}
                  <span className="font-mono">{selected.target_id}</span>
                </dd>
              </dl>
              <div className="space-y-1">
                <div className="font-medium">{t('audit.rawDetails')}</div>
                <pre className="max-h-[50vh] overflow-auto rounded-md bg-muted p-3 font-mono text-[11px]">
                  {JSON.stringify(selected.details || {}, null, 2)}
                </pre>
              </div>
            </div>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
