import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ChevronDown, ChevronUp, Download, Eye, MessagesSquare, ScrollText, SlidersHorizontal, Trash2 } from 'lucide-react';
import {
  api,
  APIError,
  type AdminLogEntry,
  type APIKey,
  type AuditLogEntry,
  type ConversationSessionDetail,
  type PolicyGroup,
  type SessionSummary,
  type StoredConversationPayload,
  type User,
  type UserLogEntry,
} from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost } from '@/lib/currency';
import { formatDateTime, formatTokens, localDayEndISO, localDayStartISO } from '@/lib/utils';
import { formatAdapterLabel, formatBodyReasonLabel, formatLogStatusLabel } from '@/lib/labels';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Select } from '@/components/ui/select';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { ConversationBodyDialog } from '@/components/ConversationBodyDialog';
import { ConversationTranscript } from '@/components/ConversationTranscript';
import { EmptyState } from '@/components/EmptyState';

const PROTOCOL_OPTIONS = [
  'openai_chat',
  'openai_responses',
  'anthropic_messages',
  'gemini_native',
  'openai_embeddings',
  'gemini_embeddings',
];

const STATUS_OPTIONS = ['success', 'error', 'quota_exceeded', 'rate_limited', 'aborted'];
const PAGE_SIZE = 50;

export function AdminLogsPage() {
  const { t } = useTranslation();
  const { display, hasPermission } = useAuth();
  const canAudit = hasPermission('admin.logs.metadata');
  const canViewBody = hasPermission('admin.logs.body') || hasPermission('admin.logs.scoped.body');
  const canHardDelete = hasPermission('admin.logs.delete');
  const canExport = hasPermission('admin.logs.export');

  const auditOnly = false;
  const tab = 'requests' as const;
  const [scopeAll, setScopeAll] = useState(true);
  const [users, setUsers] = useState<User[]>([]);
  const [policyGroups, setPolicyGroups] = useState<PolicyGroup[]>([]);
  const [providers, setProviders] = useState<Array<{ id: string; name: string }>>([]);

  const [searchParams] = useSearchParams();
  // Primary filters (always visible, compact)
  const [selectedUserID, setSelectedUserID] = useState(() => searchParams.get('user_id') || '');
  const [userKeys, setUserKeys] = useState<APIKey[]>([]);
  const [selectedKeyID, setSelectedKeyID] = useState('');
  const [fromDate, setFromDate] = useState('');
  const [toDate, setToDate] = useState('');
  const [quickRange, setQuickRange] = useState<'' | '1h' | 'today' | '7d' | '30d'>('');
  const [modelFilter, setModelFilter] = useState(() => searchParams.get('model') || '');
  const [statusFilter, setStatusFilter] = useState(() => searchParams.get('status') || '');

  // Collapsible advanced filters
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [selectedGroupID, setSelectedGroupID] = useState('');
  const [selectedProviderID, setSelectedProviderID] = useState('');
  const [protocolFilter, setProtocolFilter] = useState('');
  const [byokFilter, setByokFilter] = useState('');
  const [keyQuery, setKeyQuery] = useState('');
  const [minCostUSD, setMinCostUSD] = useState('');
  const [maxCostUSD, setMaxCostUSD] = useState('');
  const [includeSoftDeleted, setIncludeSoftDeleted] = useState(true);

  const [logs, setLogs] = useState<AdminLogEntry[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const loadSeqRef = useRef(0);
  const [auditLogs, setAuditLogs] = useState<AuditLogEntry[]>([]);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  // Body viewer
  const [bodyOpen, setBodyOpen] = useState(false);
  const [bodyLoading, setBodyLoading] = useState(false);
  const [bodyError, setBodyError] = useState('');
  const [bodyPayload, setBodyPayload] = useState<StoredConversationPayload | null>(null);
  const [bodyLog, setBodyLog] = useState<UserLogEntry | null>(null);
  const [detailLog, setDetailLog] = useState<AdminLogEntry | null>(null);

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

  // Hard delete selection & dialog
  const [selectedLogIDs, setSelectedLogIDs] = useState<string[]>([]);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleteReason, setDeleteReason] = useState('');
  const [deleting, setDeleting] = useState(false);

  // Export dialog
  const [exportOpen, setExportOpen] = useState(false);
  const [exportFormat, setExportFormat] = useState<'messages_jsonl' | 'raw_trace_jsonl'>('messages_jsonl');
  const [exportOnlySuccess, setExportOnlySuccess] = useState(true);
  const [exportExcludeSoftDeleted, setExportExcludeSoftDeleted] = useState(false);
  const [exportReapplyMasking, setExportReapplyMasking] = useState(true);
  const [exportConfirmUnsupported, setExportConfirmUnsupported] = useState(false);
  const [exporting, setExporting] = useState(false);

  useEffect(() => {
    setPage(1);
    setSessionPage(1);
  }, [
    tab,
    selectedGroupID,
    selectedUserID,
    selectedKeyID,
    selectedProviderID,
    protocolFilter,
    statusFilter,
    byokFilter,
    modelFilter,
    keyQuery,
    minCostUSD,
    maxCostUSD,
    fromDate,
    toDate,
    quickRange,
    includeSoftDeleted,
  ]);

  useEffect(() => {
    api
      .adminLogAccounts()
      .then((r) => {
        setScopeAll(r.scope_all);
        setUsers(r.users || []);
        setPolicyGroups(r.policy_groups || []);
        setProviders(r.providers || []);
      })
      .catch(() => {});
  }, []);

  const visibleUsers = useMemo(() => {
    if (!selectedGroupID) return users;
    return users.filter((u) => u.policy_group_id === selectedGroupID);
  }, [users, selectedGroupID]);

  useEffect(() => {
    if (selectedGroupID && selectedUserID && !visibleUsers.some((u) => u.id === selectedUserID)) {
      setSelectedUserID('');
    }
  }, [selectedGroupID, selectedUserID, visibleUsers]);

  useEffect(() => {
    setSelectedKeyID('');
    if (!selectedUserID) {
      setUserKeys([]);
      return;
    }
    api
      .adminLogAccountKeys(selectedUserID)
      .then((r) => setUserKeys(r.keys || []))
      .catch(() => setUserKeys([]));
  }, [selectedUserID]);

  const activeAdvancedCount = useMemo(() => {
    let n = 0;
    if (selectedGroupID) n++;
    if (selectedProviderID) n++;
    if (protocolFilter) n++;
    if (statusFilter) n++;
    if (byokFilter) n++;
    if (keyQuery.trim()) n++;
    if (minCostUSD.trim()) n++;
    if (maxCostUSD.trim()) n++;
    if (!includeSoftDeleted) n++;
    return n;
  }, [
    selectedGroupID,
    selectedProviderID,
    protocolFilter,
    statusFilter,
    byokFilter,
    keyQuery,
    minCostUSD,
    maxCostUSD,
    includeSoftDeleted,
  ]);

  const hasAnyFilter =
    Boolean(selectedUserID || selectedKeyID || fromDate || toDate || modelFilter.trim()) || activeAdvancedCount > 0;

  // The export API only supports group/account/api_key_id/model/date filters.
  const exportUnsupportedFilters = useMemo(() => {
    const list: string[] = [];
    if (selectedProviderID) list.push(t('providers.providerCol'));
    if (protocolFilter) list.push(t('logs.filterProtocol'));
    if (statusFilter) list.push(t('common.status'));
    if (byokFilter) list.push(`${t('byok.sharedLabel')} / BYOK`);
    if (keyQuery.trim()) list.push(t('logs.filterKeyQuery'));
    if (minCostUSD.trim()) list.push(t('logs.filterMinCost'));
    if (maxCostUSD.trim()) list.push(t('logs.filterMaxCost'));
    return list;
  }, [t, selectedProviderID, protocolFilter, statusFilter, byokFilter, keyQuery, minCostUSD, maxCostUSD]);
  const exportUnsupportedKey = exportUnsupportedFilters.join('|');

  useEffect(() => {
    setExportConfirmUnsupported(false);
  }, [exportUnsupportedKey]);

  const load = useCallback(async () => {
    const seq = ++loadSeqRef.current;
    setError('');
    try {
      if (tab === 'requests') {
        const offset = String(Math.max(0, (page - 1) * PAGE_SIZE));
        const params = new URLSearchParams({ limit: String(PAGE_SIZE), offset });
        if (selectedGroupID) params.set('policy_group_id', selectedGroupID);
        if (selectedUserID) params.set('user_id', selectedUserID);
        if (selectedKeyID) params.set('api_key_id', selectedKeyID);
        if (selectedProviderID) params.set('provider_instance_id', selectedProviderID);
        if (protocolFilter) params.set('ingress_protocol', protocolFilter);
        if (statusFilter) params.set('status', statusFilter);
        if (byokFilter) params.set('is_byok', byokFilter);
        if (modelFilter.trim()) params.set('model', modelFilter.trim());
        if (keyQuery.trim()) params.set('key_query', keyQuery.trim());
        if (minCostUSD.trim()) params.set('min_cost_usd', minCostUSD.trim());
        if (maxCostUSD.trim()) params.set('max_cost_usd', maxCostUSD.trim());
        let fromISO = localDayStartISO(fromDate);
        let toISO = localDayEndISO(toDate);
        if (quickRange === '1h') {
          const now = new Date();
          fromISO = new Date(now.getTime() - 60 * 60 * 1000).toISOString();
          toISO = now.toISOString();
        }
        if (fromISO) params.set('from', fromISO);
        if (toISO) params.set('to', toISO);
        if (!includeSoftDeleted) params.set('include_soft_deleted', 'false');
        const res = await api.adminLogs(params);
        if (loadSeqRef.current !== seq) return;
        setLogs(res.logs || []);
        setTotal(res.total);
        setScopeAll(res.scope_all);
        setSelectedLogIDs([]);
      } else if (canAudit) {
        const res = await api.adminAuditLogs();
        if (loadSeqRef.current !== seq) return;
        setAuditLogs(res.audit_logs || []);
      }
    } catch (err) {
      if (loadSeqRef.current !== seq) return;
      setError(err instanceof APIError ? err.message : 'Failed to load logs');
    }
  }, [
    tab,
    page,
    canAudit,
    selectedGroupID,
    selectedUserID,
    selectedKeyID,
    selectedProviderID,
    protocolFilter,
    statusFilter,
    byokFilter,
    modelFilter,
    keyQuery,
    minCostUSD,
    maxCostUSD,
    fromDate,
    toDate,
    quickRange,
    includeSoftDeleted,
  ]);

  useEffect(() => {
    load();
  }, [load]);

  const loadSessions = useCallback(async () => {
    if (tab !== 'requests') return;
    const seq = ++sessionsSeqRef.current;
    setSessionsLoading(true);
    setError('');
    try {
      const offset = String(Math.max(0, (sessionPage - 1) * PAGE_SIZE));
      const params = new URLSearchParams({ limit: String(PAGE_SIZE), offset });
      if (selectedGroupID) params.set('policy_group_id', selectedGroupID);
      if (selectedUserID) params.set('user_id', selectedUserID);
      if (selectedKeyID) params.set('api_key_id', selectedKeyID);
      if (selectedProviderID) params.set('provider_instance_id', selectedProviderID);
      if (protocolFilter) params.set('ingress_protocol', protocolFilter);
      if (statusFilter) params.set('status', statusFilter);
      if (byokFilter) params.set('is_byok', byokFilter);
      if (modelFilter.trim()) params.set('model', modelFilter.trim());
      if (keyQuery.trim()) params.set('key_query', keyQuery.trim());
      if (minCostUSD.trim()) params.set('min_cost_usd', minCostUSD.trim());
      if (maxCostUSD.trim()) params.set('max_cost_usd', maxCostUSD.trim());
      let fromISO = localDayStartISO(fromDate);
      let toISO = localDayEndISO(toDate);
      if (quickRange === '1h') {
        const now = new Date();
        fromISO = new Date(now.getTime() - 60 * 60 * 1000).toISOString();
        toISO = now.toISOString();
      }
      if (fromISO) params.set('from', fromISO);
      if (toISO) params.set('to', toISO);
      if (!includeSoftDeleted) params.set('include_soft_deleted', 'false');
      const res = await api.adminLogSessions(params);
      if (sessionsSeqRef.current !== seq) return;
      setSessions(res.sessions || []);
      setSessionsTotal(res.total);
      setScopeAll(res.scope_all);
    } catch (err) {
      if (sessionsSeqRef.current !== seq) return;
      setError(err instanceof APIError ? err.message : 'Failed to load sessions');
    } finally {
      if (sessionsSeqRef.current === seq) setSessionsLoading(false);
    }
  }, [
    tab,
    sessionPage,
    selectedGroupID,
    selectedUserID,
    selectedKeyID,
    selectedProviderID,
    protocolFilter,
    statusFilter,
    byokFilter,
    modelFilter,
    keyQuery,
    minCostUSD,
    maxCostUSD,
    fromDate,
    toDate,
    quickRange,
    includeSoftDeleted,
  ]);

  useEffect(() => {
    if (viewMode === 'sessions') {
      void loadSessions();
    }
  }, [viewMode, loadSessions]);

  const openAdminSessionDetail = async (sessionId: string) => {
    setSessionDetailOpen(true);
    setSessionDetailLoading(true);
    setSessionDetailError('');
    setSessionDetail(null);
    try {
      const params = new URLSearchParams();
      if (selectedGroupID) params.set('policy_group_id', selectedGroupID);
      if (selectedUserID) params.set('user_id', selectedUserID);
      if (selectedKeyID) params.set('api_key_id', selectedKeyID);
      if (selectedProviderID) params.set('provider_instance_id', selectedProviderID);
      if (protocolFilter) params.set('ingress_protocol', protocolFilter);
      if (statusFilter) params.set('status', statusFilter);
      if (byokFilter) params.set('is_byok', byokFilter);
      if (modelFilter.trim()) params.set('model', modelFilter.trim());
      if (keyQuery.trim()) params.set('key_query', keyQuery.trim());
      if (!includeSoftDeleted) params.set('include_soft_deleted', 'false');
      const res = await api.adminLogSessionDetail(sessionId, params);
      setSessionDetail(res);
    } catch (err) {
      setSessionDetailError(err instanceof APIError ? err.message : 'Failed to load session');
    } finally {
      setSessionDetailLoading(false);
    }
  };

  const openAdminBody = async (id: string, entry?: UserLogEntry) => {
    setBodyOpen(true);
    setBodyLoading(true);
    setBodyError('');
    setBodyPayload(null);
    setBodyLog(entry ?? null);
    try {
      const res = await api.adminLogBody(id);
      setBodyPayload(res.body);
      setBodyLog(res.log ?? entry ?? null);
    } catch (err) {
      setBodyError(err instanceof APIError ? err.message : 'Failed to load conversation body');
    } finally {
      setBodyLoading(false);
    }
  };

  const deletableLogs = useMemo(
    () => logs.filter((l) => l.body_logged && !l.body_hard_deleted_at && !l.body_expired_at),
    [logs],
  );

  const toggleSelectLog = (id: string) => {
    setSelectedLogIDs((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const toggleSelectAll = () => {
    if (selectedLogIDs.length === deletableLogs.length && deletableLogs.length > 0) {
      setSelectedLogIDs([]);
    } else {
      setSelectedLogIDs(deletableLogs.map((l) => l.id));
    }
  };

  const handleHardDelete = async () => {
    if (selectedLogIDs.length === 0) return;
    setDeleting(true);
    setError('');
    setNotice('');
    try {
      const res = await api.hardDeleteLogs({
        log_ids: selectedLogIDs,
        reason: deleteReason.trim(),
      });
      setDeleteOpen(false);
      setDeleteReason('');
      setSelectedLogIDs([]);
      setNotice(t('logs.hardDeleteDone', { count: res.deleted_count }));
      await load();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Hard delete failed');
    } finally {
      setDeleting(false);
    }
  };

  const handleExport = async () => {
    if (exportUnsupportedFilters.length > 0 && !exportConfirmUnsupported) {
      setError(t('logs.exportUnsupportedRequired'));
      return;
    }
    setExporting(true);
    setError('');
    setNotice('');
    try {
      const res = await api.exportLogs({
        format: exportFormat,
        from: localDayStartISO(fromDate),
        to: localDayEndISO(toDate),
        model: modelFilter.trim() || undefined,
        user_id: selectedUserID || undefined,
        policy_group_id: selectedGroupID || undefined,
        api_key_id: selectedKeyID || undefined,
        only_success: exportOnlySuccess,
        exclude_soft_deleted: exportExcludeSoftDeleted,
        reapply_masking: exportReapplyMasking,
      });
      const blob = new Blob([res.text], { type: 'application/x-ndjson;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = res.filename;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
      setExportOpen(false);
      setNotice(t('logs.exportDone', { count: res.count, filename: res.filename }));
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Export failed');
    } finally {
      setExporting(false);
    }
  };

  const formatLocalDate = (date: Date) => {
    const y = date.getFullYear();
    const m = String(date.getMonth() + 1).padStart(2, '0');
    const d = String(date.getDate()).padStart(2, '0');
    return `${y}-${m}-${d}`;
  };
  const applyQuickRange = (range: '' | '1h' | 'today' | '7d' | '30d') => {
    const today = new Date();
    setQuickRange(range);
    if (range === '1h') {
      setFromDate('');
      setToDate('');
      return;
    }
    if (range === 'today') {
      const day = formatLocalDate(today);
      setFromDate(day);
      setToDate(day);
      return;
    }
    if (range === '7d' || range === '30d') {
      const days = range === '7d' ? 6 : 29;
      const from = new Date(today.getFullYear(), today.getMonth(), today.getDate() - days);
      setFromDate(formatLocalDate(from));
      setToDate(formatLocalDate(today));
      return;
    }
    setFromDate('');
    setToDate('');
  };

  const clearFilters = () => {
    setSelectedGroupID('');
    setSelectedUserID('');
    setSelectedKeyID('');
    setSelectedProviderID('');
    setProtocolFilter('');
    setStatusFilter('');
    setByokFilter('');
    setModelFilter('');
    setKeyQuery('');
    setMinCostUSD('');
    setMaxCostUSD('');
    setFromDate('');
    setToDate('');
    setQuickRange('');
    setIncludeSoftDeleted(true);
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-bold">{auditOnly ? t('nav.auditLogs') : t('nav.adminLogs')}</h1>
          <p className="text-sm text-muted-foreground mt-1">
            {auditOnly ? t('logs.auditSubtitle') : t('logs.adminSubtitle')}
          </p>
        </div>
      </div>

      {!scopeAll && <Alert variant="warning">{t('logs.scopedBanner')}</Alert>}
      {error && <Alert variant="destructive">{error}</Alert>}
      {notice && <Alert variant="success">{notice}</Alert>}

      {tab === 'requests' ? (
        <Card>
          <CardHeader className="space-y-3 pb-4">
            {/* Compact Primary Filter Row */}
            <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-12 gap-2 items-center">
              <Select
                className="col-span-1 lg:col-span-2"
                aria-label={t('logs.filterAccount')}
                value={selectedUserID}
                onChange={(e) => setSelectedUserID(e.target.value)}
              >
                <option value="">
                  {t('common.all')} ({t('logs.filterAccount')})
                </option>
                {visibleUsers.map((u) => (
                  <option key={u.id} value={u.id}>
                    {u.email}
                  </option>
                ))}
              </Select>

              <Select
                className="col-span-1 lg:col-span-2"
                aria-label={t('logs.filterKey')}
                disabled={!selectedUserID}
                value={selectedKeyID}
                onChange={(e) => setSelectedKeyID(e.target.value)}
              >
                <option value="">
                  {t('common.all')} ({t('logs.filterKey')})
                </option>
                {userKeys.map((k) => (
                  <option key={k.id} value={k.id}>
                    {k.name} ({k.key_prefix}…)
                    {k.status === 'revoked' ? ` [${t('keys.revoked')}]` : ''}
                  </option>
                ))}
              </Select>

              <Input
                className="col-span-2 sm:col-span-1 lg:col-span-2"
                aria-label={t('logs.filterModel')}
                placeholder={t('logs.filterModel')}
                value={modelFilter}
                onChange={(e) => setModelFilter(e.target.value)}
              />

              <Select
                className="col-span-1 lg:col-span-2"
                aria-label={t('common.status')}
                value={statusFilter}
                onChange={(e) => setStatusFilter(e.target.value)}
              >
                <option value="">{t('common.all')} ({t('common.status')})</option>
                {STATUS_OPTIONS.map((s) => (
                  <option key={s} value={s}>
                    {formatLogStatusLabel(t, s)}
                  </option>
                ))}
              </Select>

              <div className="col-span-2 sm:col-span-2 lg:col-span-2 grid grid-cols-2 gap-1.5">
                <Input
                  type="date"
                  aria-label={t('logs.filterFrom')}
                  title={t('logs.filterFrom')}
                  value={fromDate}
                  onChange={(e) => {
                    setQuickRange('');
                    setFromDate(e.target.value);
                  }}
                />
                <Input
                  type="date"
                  aria-label={t('logs.filterTo')}
                  title={t('logs.filterTo')}
                  value={toDate}
                  onChange={(e) => {
                    setQuickRange('');
                    setToDate(e.target.value);
                  }}
                />
              </div>

              <Button
                type="button"
                variant={showAdvanced || activeAdvancedCount > 0 ? 'secondary' : 'outline'}
                size="sm"
                className="col-span-2 sm:col-span-1 lg:col-span-2 h-9 justify-between"
                onClick={() => setShowAdvanced((v) => !v)}
              >
                <span className="flex items-center gap-1.5 truncate">
                  <SlidersHorizontal className="h-3.5 w-3.5 shrink-0" />
                  <span>{t('logs.advancedFilters')}</span>
                  {activeAdvancedCount > 0 && (
                    <Badge variant="default" className="h-4 px-1.5 text-[10px]">
                      {activeAdvancedCount}
                    </Badge>
                  )}
                </span>
                {showAdvanced ? <ChevronUp className="h-3.5 w-3.5 shrink-0" /> : <ChevronDown className="h-3.5 w-3.5 shrink-0" />}
              </Button>
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-xs text-muted-foreground">{t('logs.quickRange')}</span>
              {([
                ['1h', t('logs.rangeLastHour')],
                ['today', t('logs.rangeToday')],
                ['7d', t('logs.range7d')],
                ['30d', t('logs.range30d')],
              ] as Array<['1h' | 'today' | '7d' | '30d', string]>).map(([value, label]) => (
                <Button
                  key={value}
                  type="button"
                  variant={quickRange === value ? 'default' : 'outline'}
                  size="sm"
                  className="h-7 px-2 text-xs"
                  aria-pressed={quickRange === value}
                  onClick={() => applyQuickRange(value)}
                >
                  {label}
                </Button>
              ))}
              {quickRange !== '' && (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="h-7 px-2 text-xs"
                  onClick={() => applyQuickRange('')}
                >
                  {t('common.reset')}
                </Button>
              )}
            </div>

            {/* Collapsible Advanced Filters Panel */}
            {showAdvanced && (
              <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-2 rounded-md border bg-muted/20 p-3">
                <Select value={selectedGroupID} onChange={(e) => setSelectedGroupID(e.target.value)}>
                  <option value="">
                    {t('common.all')} ({t('users.policyGroup')})
                  </option>
                  {policyGroups.map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name}
                    </option>
                  ))}
                </Select>

                <Select value={selectedProviderID} onChange={(e) => setSelectedProviderID(e.target.value)}>
                  <option value="">
                    {t('common.all')} ({t('providers.providerCol')})
                  </option>
                  {providers.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </Select>

                <Select value={protocolFilter} onChange={(e) => setProtocolFilter(e.target.value)}>
                  <option value="">
                    {t('common.all')} ({t('logs.filterProtocol')})
                  </option>
                  {PROTOCOL_OPTIONS.map((p) => (
                    <option key={p} value={p}>
                      {formatAdapterLabel(t, p)}
                    </option>
                  ))}
                </Select>

                <Select value={byokFilter} onChange={(e) => setByokFilter(e.target.value)}>
                  <option value="">
                    {t('common.all')} ({t('byok.sharedLabel')} / BYOK)
                  </option>
                  <option value="false">{t('logs.sharedOnly')}</option>
                  <option value="true">BYOK</option>
                </Select>

                <Input
                  placeholder={t('logs.filterKeyQuery')}
                  value={keyQuery}
                  onChange={(e) => setKeyQuery(e.target.value)}
                />

                <Input
                  type="number"
                  step="0.0001"
                  min="0"
                  placeholder={t('logs.filterMinCost')}
                  value={minCostUSD}
                  onChange={(e) => setMinCostUSD(e.target.value)}
                />

                <Input
                  type="number"
                  step="0.0001"
                  min="0"
                  placeholder={t('logs.filterMaxCost')}
                  value={maxCostUSD}
                  onChange={(e) => setMaxCostUSD(e.target.value)}
                />

                <div className="sm:col-span-2 lg:col-span-4 flex items-center gap-2 pt-1">
                  <Switch checked={includeSoftDeleted} onCheckedChange={setIncludeSoftDeleted} />
                  <span className="text-xs text-muted-foreground">{t('logs.includeSoftDeleted')}</span>
                </div>
              </div>
            )}

            {/* Results Summary & Contextual Actions Bar */}
            <div className="flex flex-wrap items-center justify-between gap-2 border-t pt-3">
              <div className="flex items-center gap-2">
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
            <span className="text-sm font-medium">
              {t('logs.resultCount', { count: viewMode === 'requests' ? total : sessionsTotal })}
            </span>
                {hasAnyFilter && (
                  <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={clearFilters}>
                    {t('common.reset')}
                  </Button>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-2">
                {canHardDelete && selectedLogIDs.length > 0 && (
                  <Button variant="destructive" size="sm" onClick={() => setDeleteOpen(true)}>
                    <Trash2 className="h-3.5 w-3.5" />
                    {t('logs.hardDeleteButton', { count: selectedLogIDs.length })}
                  </Button>
                )}
                {canExport && (
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      setExportConfirmUnsupported(false);
                      setExportOpen(true);
                    }}
                  >
                    <Download className="h-3.5 w-3.5" />
                    {t('logs.exportButton')}
                  </Button>
                )}
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    void load();
                    if (viewMode === 'sessions') void loadSessions();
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
                sessionsLoading ? (
                  <div className="text-sm text-muted-foreground py-4">{t('common.loading')}</div>
                ) : (
                  <EmptyState
                    icon={<MessagesSquare className="h-9 w-9" />}
                    title={t('logs.sessionListEmpty')}
                    description={t('logs.emptyDesc')}
                  />
                )
              ) : (
                <>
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
                        onClick={() => void openAdminSessionDetail(sess.session_id)}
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
                              void openAdminSessionDetail(sess.session_id);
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
                {sessionsTotal > PAGE_SIZE && (
                  <div className="mt-3 flex flex-wrap items-center justify-between gap-2 text-xs">
                    <span className="text-muted-foreground">
                      {t('logs.pageInfo', {
                        page: sessionPage,
                        totalPages: Math.max(1, Math.ceil(sessionsTotal / PAGE_SIZE)),
                      })}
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
                )}
                </>
              )
            ) : logs.length === 0 ? (
              <EmptyState
                icon={<ScrollText className="h-9 w-9" />}
                title={t('logs.emptyTitle')}
                description={t('logs.emptyDesc')}
              />
            ) : (
              <CardContent>
                <Table>
                  <TableHeader>
                    <TableRow>
                      {canHardDelete && (
                        <TableHead className="w-8">
                          <input
                            type="checkbox"
                            aria-label="Select all deletable logs"
                            checked={deletableLogs.length > 0 && selectedLogIDs.length === deletableLogs.length}
                            disabled={deletableLogs.length === 0}
                            onChange={toggleSelectAll}
                          />
                        </TableHead>
                      )}
                      <TableHead>{t('common.createdAt')}</TableHead>
                      <TableHead>{t('logs.accountKeyCol')}</TableHead>
                      <TableHead>{t('logs.requestedModel')}</TableHead>
                      <TableHead>{t('common.tokens')}</TableHead>
                      <TableHead>{t('logs.cacheColumn')}</TableHead>
                      <TableHead>{t('common.cost')}</TableHead>
                      <TableHead>{t('common.status')}</TableHead>
                      <TableHead>{t('logs.bodyColumn')}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {logs.map((l) => {
                      const bodyAvailable = l.body_logged && !l.body_hard_deleted_at && !l.body_expired_at;
                      return (
                        <TableRow key={l.id} className="cursor-pointer" onClick={() => setDetailLog(l)}>
                          {canHardDelete && (
                            <TableCell onClick={(e) => e.stopPropagation()}>
                              <input
                                type="checkbox"
                                disabled={!bodyAvailable}
                                checked={selectedLogIDs.includes(l.id)}
                                onChange={() => toggleSelectLog(l.id)}
                              />
                            </TableCell>
                          )}
                          <TableCell className="text-xs whitespace-nowrap">{formatDateTime(l.created_at)}</TableCell>
                          <TableCell className="text-xs">
                            <div className="font-medium">{l.user_email}</div>
                            <div className="text-muted-foreground">{l.api_key_name || '-'}</div>
                          </TableCell>
                          <TableCell className="font-mono text-xs">
                            <div className="flex flex-wrap items-center gap-1">
                              <span>{l.requested_model}</span>
                              {l.context_1m && <Badge variant="outline">1M</Badge>}
                              {l.is_byok && <Badge variant="secondary">BYOK</Badge>}
                              {l.session_id && (
                                <button
                                  type="button"
                                  className="inline-flex max-w-[140px] truncate rounded border px-1.5 py-0.5 font-sans text-[10px] text-muted-foreground hover:bg-accent hover:text-foreground"
                                  title={`${t('logs.sessionId')}: ${l.session_id}`}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    void openAdminSessionDetail(l.session_id!);
                                  }}
                                >
                                  {l.session_id.slice(0, 14)}
                                  {l.session_id.length > 14 ? '…' : ''}
                                </button>
                              )}
                            </div>
                          </TableCell>
                          <TableCell className="text-xs">{formatTokens(l.total_tokens)}</TableCell>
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
                          <TableCell className="text-xs">
                            {l.usage_status === 'unknown' ? (
                              <Badge variant="warning">{t('logs.unknown')}</Badge>
                            ) : (
                              formatCost(l.cost_nano_usd, display)
                            )}
                          </TableCell>
                          <TableCell>
                            <div className="flex flex-wrap gap-1">
                              <Badge variant={l.status === 'success' ? 'success' : 'destructive'} className="whitespace-nowrap">
                                {formatLogStatusLabel(t, l.status)} ({l.http_status})
                              </Badge>
                              {l.user_deleted_at && <Badge variant="warning">{t('logs.userSoftDeletedBadge')}</Badge>}
                            </div>
                          </TableCell>
                          <TableCell className="text-xs">
                            <div className="flex flex-wrap items-center gap-1">
                              <Badge variant="outline">{formatBodyReasonLabel(t, l.body_log_reason)}</Badge>
                              {bodyAvailable && canViewBody && (
                                <Button
                                  variant="outline"
                                  size="sm"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    void openAdminBody(l.id, l);
                                  }}
                                >
                                  <Eye className="h-3.5 w-3.5" />
                                  {t('logs.viewBody')}
                                </Button>
                              )}
                              {l.body_hard_deleted_at && (
                                <Badge variant="destructive">{t('logs.bodyHardDeleted')}</Badge>
                              )}
                              {l.body_expired_at && !l.body_hard_deleted_at && (
                                <Badge variant="secondary">{t('logs.bodyExpired')}</Badge>
                              )}
                            </div>
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
                {(viewMode === 'requests' ? total : sessionsTotal) > PAGE_SIZE && (
                  <div className="mt-3 flex flex-wrap items-center justify-between gap-2 text-xs">
                    <span className="text-muted-foreground">
                      {viewMode === 'requests'
                        ? t('logs.pageInfo', { page, totalPages: Math.max(1, Math.ceil(total / PAGE_SIZE)) })
                        : t('logs.pageInfo', {
                            page: sessionPage,
                            totalPages: Math.max(1, Math.ceil(sessionsTotal / PAGE_SIZE)),
                          })}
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
            )}
          </CardContent>
        </Card>
      ) : (
        <Card>
          <CardHeader>
            <CardTitle>{t('logs.auditLogsTab')}</CardTitle>
          </CardHeader>
          <CardContent>
            {auditLogs.length === 0 ? (
              <EmptyState
                icon={<ScrollText className="h-9 w-9" />}
                title={t('logs.auditEmptyTitle')}
                description={t('logs.auditEmptyDesc')}
              />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('common.createdAt')}</TableHead>
                    <TableHead>{t('logs.auditActorCol')}</TableHead>
                    <TableHead>{t('logs.auditActionCol')}</TableHead>
                    <TableHead>{t('logs.auditTargetCol')}</TableHead>
                    <TableHead>{t('logs.auditDetailsCol')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {auditLogs.map((a) => (
                    <TableRow key={a.id}>
                      <TableCell className="text-xs whitespace-nowrap">{formatDateTime(a.created_at)}</TableCell>
                      <TableCell className="text-xs">{a.actor_email || '-'}</TableCell>
                      <TableCell className="font-mono text-xs">{a.action}</TableCell>
                      <TableCell className="text-xs">
                        {a.target_type} ({a.target_id.slice(0, 8)})
                      </TableCell>
                      <TableCell className="font-mono text-xs max-w-md truncate">{JSON.stringify(a.details)}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </CardContent>
        </Card>
      )}

      <Dialog open={detailLog !== null} onOpenChange={(open) => !open && setDetailLog(null)}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>{t('logs.detailTitle')}</DialogTitle>
            <DialogDescription>{detailLog?.request_id}</DialogDescription>
          </DialogHeader>
          {detailLog && (
            <div className="space-y-3 text-xs">
              <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5">
                <dt className="text-muted-foreground">{t('common.createdAt')}</dt>
                <dd>{formatDateTime(detailLog.created_at)}</dd>
                <dt className="text-muted-foreground">{t('logs.filterAccount')}</dt>
                <dd>{detailLog.user_email || '-'} · {detailLog.api_key_name || '-'}</dd>
                <dt className="text-muted-foreground">{t('logs.requestedModel')}</dt>
                <dd className="font-mono break-all">{detailLog.requested_model}</dd>
                <dt className="text-muted-foreground">{t('logs.protocol')}</dt>
                <dd>{formatAdapterLabel(t, detailLog.ingress_protocol)} → {formatAdapterLabel(t, detailLog.egress_protocol)}</dd>
                <dt className="text-muted-foreground">{t('logs.routingTarget')}</dt>
                <dd className="break-all">{detailLog.provider_name || '-'} / {detailLog.upstream_model_id || '-'}</dd>
                <dt className="text-muted-foreground">{t('common.status')}</dt>
                <dd>{formatLogStatusLabel(t, detailLog.status)} ({detailLog.http_status}){detailLog.error_code ? ` · ${detailLog.error_code}` : ''}</dd>
                <dt className="text-muted-foreground">{t('common.tokens')}</dt>
                <dd>
                  {t('logs.detailTokens', {
                    total: formatTokens(detailLog.total_tokens),
                    input: formatTokens(detailLog.input_tokens),
                    output: formatTokens(detailLog.output_tokens),
                    cache: formatTokens((detailLog.cache_read_tokens || 0) + (detailLog.cache_write_tokens || 0)),
                    reasoning: formatTokens(detailLog.reasoning_tokens || 0),
                  })}
                </dd>
                <dt className="text-muted-foreground">{t('common.cost')}</dt>
                <dd>{detailLog.usage_status === 'unknown' ? t('logs.unknown') : formatCost(detailLog.cost_nano_usd, display)}</dd>
                <dt className="text-muted-foreground">{t('logs.latency')}</dt>
                <dd>{detailLog.latency_ms}ms{detailLog.fallback_attempts ? ` · ${t('logs.fallbackCount', { count: detailLog.fallback_attempts })}` : ''}</dd>
                <dt className="text-muted-foreground">{t('logs.bodyColumn')}</dt>
                <dd>{formatBodyReasonLabel(t, detailLog.body_log_reason)}</dd>
              </dl>
              {detailLog.body_logged && !detailLog.body_hard_deleted_at && !detailLog.body_expired_at && canViewBody && (
                <div className="flex justify-end">
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      const target = detailLog;
                      setDetailLog(null);
                      void openAdminBody(target.id, target);
                    }}
                  >
                    <Eye className="h-3.5 w-3.5" />
                    {t('logs.viewBody')}
                  </Button>
                </div>
              )}
            </div>
          )}
        </DialogContent>
      </Dialog>

      <Dialog open={sessionDetailOpen} onOpenChange={setSessionDetailOpen}>
        <DialogContent className="max-w-3xl max-h-[85vh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{t('logs.sessionDetailTitle')}</DialogTitle>
            <DialogDescription className="font-mono break-all">{sessionDetail?.session_id || ''}</DialogDescription>
          </DialogHeader>
          {sessionDetailLoading && <div className="text-sm text-muted-foreground py-4">{t('common.loading')}</div>}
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
                          {formatDateTime(l.created_at)} · {l.api_key_name || '-'}
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                        <span className="text-muted-foreground">{formatTokens(l.total_tokens)} tok</span>
                        <span className="text-muted-foreground">
                          {t('logs.cacheColumn')}: {formatTokens(l.cache_read_tokens || 0)} /{' '}
                          {formatTokens(l.cache_write_tokens || 0)}
                        </span>
                        <Badge variant={l.status === 'success' ? 'success' : 'destructive'}>
                          {formatLogStatusLabel(t, l.status)}
                        </Badge>
                        {l.body_logged && !l.body_expired && canViewBody && (
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            onClick={() => {
                              setSessionDetailOpen(false);
                              void openAdminBody(l.id, l);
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

      {/* Hard Delete Confirmation Dialog */}
      <Dialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{t('logs.hardDeleteTitle')}</DialogTitle>
            <DialogDescription>{t('logs.hardDeleteDesc', { count: selectedLogIDs.length })}</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <Alert variant="warning">{t('logs.hardDeleteWarning')}</Alert>
            <div className="space-y-1.5">
              <Label>{t('logs.hardDeleteReasonLabel')}</Label>
              <Input
                value={deleteReason}
                onChange={(e) => setDeleteReason(e.target.value)}
                placeholder={t('logs.hardDeleteReasonPlaceholder')}
              />
            </div>
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => setDeleteOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button type="button" variant="destructive" disabled={deleting} onClick={handleHardDelete}>
                {deleting ? t('common.loading') : t('logs.hardDeleteConfirm')}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>

      {/* Dataset Export Dialog */}
      <Dialog
        open={exportOpen}
        onOpenChange={(o) => {
          setExportOpen(o);
          if (!o) setExportConfirmUnsupported(false);
        }}
      >
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>{t('logs.exportTitle')}</DialogTitle>
            <DialogDescription>{t('logs.exportDesc')}</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <div className="space-y-1.5">
              <Label>{t('logs.exportFormatLabel')}</Label>
              <Select
                value={exportFormat}
                onChange={(e) => setExportFormat(e.target.value as 'messages_jsonl' | 'raw_trace_jsonl')}
              >
                <option value="messages_jsonl">{t('logs.exportFormatMessages')}</option>
                <option value="raw_trace_jsonl">{t('logs.exportFormatRawTrace')}</option>
              </Select>
            </div>

            <div className="space-y-2 border rounded-md p-3">
              <div className="flex items-center justify-between gap-3">
                <div>
                  <div className="text-sm font-medium">{t('logs.exportOnlySuccess')}</div>
                </div>
                <Switch checked={exportOnlySuccess} onCheckedChange={setExportOnlySuccess} />
              </div>
              <div className="flex items-center justify-between gap-3">
                <div>
                  <div className="text-sm font-medium">{t('logs.exportExcludeSoftDeleted')}</div>
                </div>
                <Switch checked={exportExcludeSoftDeleted} onCheckedChange={setExportExcludeSoftDeleted} />
              </div>
              <div className="flex items-center justify-between gap-3">
                <div>
                  <div className="text-sm font-medium">{t('logs.exportReapplyMasking')}</div>
                  <div className="text-xs text-muted-foreground">{t('logs.exportReapplyMaskingDesc')}</div>
                </div>
                <Switch checked={exportReapplyMasking} onCheckedChange={setExportReapplyMasking} />
              </div>
            </div>

            <div className="text-xs text-muted-foreground">{t('logs.exportFilterNote')}</div>

            {exportUnsupportedFilters.length > 0 && (
              <Alert variant="warning">
                <div className="w-full space-y-2">
                  <div className="text-sm font-medium">{t('logs.exportUnsupportedTitle')}</div>
                  <div className="text-xs">
                    {t('logs.exportUnsupportedDesc', { filters: exportUnsupportedFilters.join(', ') })}
                  </div>
                  <label className="flex cursor-pointer items-start gap-2 text-xs">
                    <input
                      type="checkbox"
                      className="mt-0.5"
                      checked={exportConfirmUnsupported}
                      onChange={(e) => setExportConfirmUnsupported(e.target.checked)}
                    />
                    <span>{t('logs.exportUnsupportedConfirm')}</span>
                  </label>
                </div>
              </Alert>
            )}

            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => setExportOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button
                type="button"
                disabled={exporting || (exportUnsupportedFilters.length > 0 && !exportConfirmUnsupported)}
                onClick={handleExport}
              >
                <Download className="h-4 w-4" />
                {exporting ? t('common.loading') : t('logs.exportDownload')}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
