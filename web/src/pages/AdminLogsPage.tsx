import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Eye } from 'lucide-react';
import {
  api,
  APIError,
  type AdminLogEntry,
  type APIKey,
  type AuditLogEntry,
  type StoredConversationPayload,
  type User,
} from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Select } from '@/components/ui/select';
import { Input } from '@/components/ui/input';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { ConversationBodyDialog } from '@/components/ConversationBodyDialog';

export function AdminLogsPage() {
  const { t } = useTranslation();
  const { display, hasPermission } = useAuth();
  const [tab, setTab] = useState<'requests' | 'audit'>('requests');
  const [users, setUsers] = useState<User[]>([]);
  const [selectedUserID, setSelectedUserID] = useState('');
  const [userKeys, setUserKeys] = useState<APIKey[]>([]);
  const [selectedKeyID, setSelectedKeyID] = useState('');
  const [modelFilter, setModelFilter] = useState('');
  const [logs, setLogs] = useState<AdminLogEntry[]>([]);
  const [total, setTotal] = useState(0);
  const [auditLogs, setAuditLogs] = useState<AuditLogEntry[]>([]);
  const [error, setError] = useState('');

  const [bodyOpen, setBodyOpen] = useState(false);
  const [bodyLoading, setBodyLoading] = useState(false);
  const [bodyError, setBodyError] = useState('');
  const [bodyPayload, setBodyPayload] = useState<StoredConversationPayload | null>(null);

  useEffect(() => {
    api.adminUsers().then((r) => setUsers(r.users)).catch(() => {});
  }, []);

  useEffect(() => {
    setSelectedKeyID('');
    if (!selectedUserID) {
      setUserKeys([]);
      return;
    }
    api.adminUserKeys(selectedUserID).then((r) => setUserKeys(r.keys)).catch(() => setUserKeys([]));
  }, [selectedUserID]);

  const load = useCallback(async () => {
    setError('');
    try {
      if (tab === 'requests') {
        const params = new URLSearchParams({ limit: '50', offset: '0' });
        if (selectedUserID) params.set('user_id', selectedUserID);
        if (selectedKeyID) params.set('api_key_id', selectedKeyID);
        if (modelFilter.trim()) params.set('model', modelFilter.trim());
        const res = await api.adminLogs(params);
        setLogs(res.logs);
        setTotal(res.total);
      } else {
        const res = await api.adminAuditLogs();
        setAuditLogs(res.audit_logs);
      }
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to load logs');
    }
  }, [tab, selectedUserID, selectedKeyID, modelFilter]);

  useEffect(() => {
    load();
  }, [load]);

  const openAdminBody = async (id: string) => {
    setBodyOpen(true);
    setBodyLoading(true);
    setBodyError('');
    setBodyPayload(null);
    try {
      const res = await api.adminLogBody(id);
      setBodyPayload(res.body);
    } catch (err) {
      setBodyError(err instanceof APIError ? err.message : 'Failed to load conversation body');
    } finally {
      setBodyLoading(false);
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-bold">{t('nav.adminLogs')}</h1>
          <p className="text-sm text-muted-foreground mt-1">{t('logs.adminSubtitle')}</p>
        </div>
        <div className="flex gap-2">
          <Button variant={tab === 'requests' ? 'default' : 'outline'} size="sm" onClick={() => setTab('requests')}>
            {t('logs.requestLogsTab')}
          </Button>
          <Button variant={tab === 'audit' ? 'default' : 'outline'} size="sm" onClick={() => setTab('audit')}>
            {t('logs.auditLogsTab')}
          </Button>
        </div>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}

      {tab === 'requests' ? (
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div>
                <CardTitle>{t('logs.requestLogsTab')}</CardTitle>
                <CardDescription>{total} entries</CardDescription>
              </div>
              <div className="flex flex-wrap gap-2">
                <Select
                  className="w-48"
                  value={selectedUserID}
                  onChange={(e) => setSelectedUserID(e.target.value)}
                >
                  <option value="">{t('common.all')} ({t('logs.filterAccount')})</option>
                  {users.map((u) => (
                    <option key={u.id} value={u.id}>
                      {u.email}
                    </option>
                  ))}
                </Select>

                <Select
                  className="w-48"
                  disabled={!selectedUserID}
                  value={selectedKeyID}
                  onChange={(e) => setSelectedKeyID(e.target.value)}
                >
                  <option value="">{t('common.all')} ({t('logs.filterKey')})</option>
                  {userKeys.map((k) => (
                    <option key={k.id} value={k.id}>
                      {k.name} ({k.key_prefix}…)
                    </option>
                  ))}
                </Select>

                <Input
                  className="w-40"
                  placeholder={t('logs.filterModel')}
                  value={modelFilter}
                  onChange={(e) => setModelFilter(e.target.value)}
                />
                <Button variant="outline" size="sm" onClick={load}>
                  {t('common.refresh')}
                </Button>
              </div>
            </div>
          </CardHeader>
          <CardContent>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('common.createdAt')}</TableHead>
                  <TableHead>Account / Key</TableHead>
                  <TableHead>{t('logs.requestedModel')}</TableHead>
                  <TableHead>{t('logs.routingTarget')}</TableHead>
                  <TableHead>{t('common.tokens')}</TableHead>
                  <TableHead>{t('common.cost')}</TableHead>
                  <TableHead>{t('common.status')}</TableHead>
                  <TableHead>{t('logs.bodyColumn')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {logs.map((l) => (
                  <TableRow key={l.id}>
                    <TableCell className="text-xs whitespace-nowrap">{formatDateTime(l.created_at)}</TableCell>
                    <TableCell className="text-xs">
                      <div className="font-medium">{l.user_email}</div>
                      <div className="text-muted-foreground">{l.api_key_name || '-'}</div>
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      {l.requested_model}
                      {l.context_1m && <Badge variant="outline" className="ml-1">1M</Badge>}
                    </TableCell>
                    <TableCell className="text-xs">
                      <div>{l.provider_name}</div>
                      <div className="font-mono text-muted-foreground">{l.upstream_model_id}</div>
                    </TableCell>
                    <TableCell className="text-xs">{formatTokens(l.total_tokens)}</TableCell>
                    <TableCell className="text-xs">
                      {l.usage_status === 'unknown' ? (
                        <Badge variant="warning">{t('logs.unknown')}</Badge>
                      ) : (
                        formatCost(l.cost_nano_usd, display)
                      )}
                    </TableCell>
                    <TableCell>
                      <Badge variant={l.status === 'success' ? 'success' : 'destructive'}>
                        {l.status} ({l.http_status})
                      </Badge>
                      {l.user_deleted_at && (
                        <Badge variant="warning" className="ml-1">
                          {t('logs.userSoftDeletedBadge')}
                        </Badge>
                      )}
                    </TableCell>
                    <TableCell className="text-xs">
                      <div className="flex flex-wrap items-center gap-1">
                        <Badge variant="outline">{l.body_log_reason}</Badge>
                        {l.body_logged && hasPermission('admin.logs.body') && (
                          <Button variant="outline" size="sm" onClick={() => openAdminBody(l.id)}>
                            <Eye className="h-3.5 w-3.5" />
                            {t('logs.viewBody')}
                          </Button>
                        )}
                        {l.body_expired_at && <Badge variant="secondary">{t('logs.bodyExpired')}</Badge>}
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      ) : (
        <Card>
          <CardHeader>
            <CardTitle>{t('logs.auditLogsTab')}</CardTitle>
          </CardHeader>
          <CardContent>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('common.createdAt')}</TableHead>
                  <TableHead>Actor</TableHead>
                  <TableHead>Action</TableHead>
                  <TableHead>Target</TableHead>
                  <TableHead>Details</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {auditLogs.map((a) => (
                  <TableRow key={a.id}>
                    <TableCell className="text-xs whitespace-nowrap">{formatDateTime(a.created_at)}</TableCell>
                    <TableCell className="text-xs">{a.actor_email || '-'}</TableCell>
                    <TableCell className="font-mono text-xs">{a.action}</TableCell>
                    <TableCell className="text-xs">{a.target_type} ({a.target_id.slice(0, 8)})</TableCell>
                    <TableCell className="font-mono text-xs max-w-md truncate">{JSON.stringify(a.details)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      )}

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
