import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Eye } from 'lucide-react';
import {
  APIError,
  type ConversationSessionDetail,
  type UserLogEntry,
} from '@/lib/api';
import { mergeOlderTranscript } from '@/lib/transcript';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { formatLogStatusLabel } from '@/lib/labels';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { ConversationTranscript } from '@/components/ConversationTranscript';

const SESSION_PAGE_SIZE = 20;
const SCROLL_LOAD_THRESHOLD = 100;

export interface SessionDetailDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  sessionId: string;
  /** Fetches the request page starting at offset (newest requests first). */
  loadPage: (offset: number, limit: number) => Promise<ConversationSessionDetail>;
  canViewBody: boolean;
  onOpenBody?: (log: UserLogEntry) => void;
  keyFallback?: string;
}

export function SessionDetailDialog({
  open,
  onOpenChange,
  sessionId,
  loadPage,
  canViewBody,
  onOpenBody,
  keyFallback = '-',
}: SessionDetailDialogProps) {
  const { t } = useTranslation();
  const [detail, setDetail] = useState<ConversationSessionDetail | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState('');
  const [hasMore, setHasMore] = useState(false);
  const [total, setTotal] = useState(0);

  const seqRef = useRef(0);
  const offsetRef = useRef(0);
  const loadingRef = useRef(false);
  const loadingMoreRef = useRef(false);
  const hasMoreRef = useRef(false);
  const detailRef = useRef<ConversationSessionDetail | null>(null);
  const loadPageRef = useRef(loadPage);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const initialScrollRef = useRef(false);
  const preserveScrollRef = useRef<{ height: number; top: number } | null>(null);
  const transcriptGrewRef = useRef(false);

  useEffect(() => {
    loadPageRef.current = loadPage;
  }, [loadPage]);

  useEffect(() => {
    if (!open) return;
    const seq = ++seqRef.current;
    loadingRef.current = true;
    loadingMoreRef.current = false;
    hasMoreRef.current = false;
    offsetRef.current = 0;
    detailRef.current = null;
    transcriptGrewRef.current = false;
    setLoading(true);
    setLoadingMore(false);
    setError('');
    setDetail(null);
    setHasMore(false);
    setTotal(0);

    (async () => {
      try {
        const res = await loadPageRef.current(0, SESSION_PAGE_SIZE);
        if (seq !== seqRef.current) return;
        offsetRef.current = res.logs.length;
        const more = res.has_more ?? res.logs.length >= SESSION_PAGE_SIZE;
        detailRef.current = res;
        hasMoreRef.current = more;
        transcriptGrewRef.current = res.transcript.length > 0;
        setHasMore(more);
        setTotal(res.total ?? res.logs.length);
        initialScrollRef.current = true;
        setDetail(res);
      } catch (err) {
        if (seq !== seqRef.current) return;
        setError(err instanceof APIError ? err.message : 'Failed to load session');
      } finally {
        if (seq === seqRef.current) {
          loadingRef.current = false;
          setLoading(false);
        }
      }
    })();

    return () => {
      seqRef.current += 1;
      loadingRef.current = false;
      loadingMoreRef.current = false;
    };
  }, [open, sessionId]);

  const loadMore = useCallback(async () => {
    if (loadingRef.current || loadingMoreRef.current || !hasMoreRef.current) return;
    const seq = seqRef.current;
    loadingMoreRef.current = true;
    setLoadingMore(true);
    setError('');
    const el = scrollRef.current;
    const prevHeight = el?.scrollHeight ?? 0;
    const prevTop = el?.scrollTop ?? 0;
    try {
      const res = await loadPageRef.current(offsetRef.current, SESSION_PAGE_SIZE);
      if (seq !== seqRef.current) return;
      const prevDetail = detailRef.current;
      if (!prevDetail) return;
      offsetRef.current += res.logs.length;
      const more = res.has_more ?? res.logs.length >= SESSION_PAGE_SIZE;
      hasMoreRef.current = more;
      setHasMore(more);
      if (typeof res.total === 'number') setTotal(res.total);
      const mergedTranscript = mergeOlderTranscript(res.transcript, prevDetail.transcript);
      transcriptGrewRef.current = mergedTranscript.length > prevDetail.transcript.length;
      const nextDetail: ConversationSessionDetail = {
        ...prevDetail,
        logs: [...res.logs, ...prevDetail.logs],
        transcript: mergedTranscript,
      };
      preserveScrollRef.current = { height: prevHeight, top: prevTop };
      detailRef.current = nextDetail;
      setDetail(nextDetail);
    } catch (err) {
      if (seq !== seqRef.current) return;
      setError(err instanceof APIError ? err.message : 'Failed to load earlier messages');
    } finally {
      if (seq === seqRef.current) {
        loadingMoreRef.current = false;
        setLoadingMore(false);
      }
    }
  }, []);

  // Start at the latest turn, then restore the viewport when older messages
  // are prepended above it.
  useLayoutEffect(() => {
    const el = scrollRef.current;
    if (!el || !detail || loading) return;
    if (initialScrollRef.current) {
      el.scrollTop = el.scrollHeight;
      initialScrollRef.current = false;
    }
    if (preserveScrollRef.current) {
      const { height, top } = preserveScrollRef.current;
      const delta = el.scrollHeight - height;
      el.scrollTop = top + Math.max(0, delta);
      preserveScrollRef.current = null;
    }
  }, [detail, loading]);

  // If the first page does not fill the viewport, keep loading until it does
  // (or until a page adds no new transcript messages).
  useEffect(() => {
    if (!open || loading || loadingMore || !hasMore || !transcriptGrewRef.current) return;
    const el = scrollRef.current;
    if (el && el.scrollHeight <= el.clientHeight + 8) {
      void loadMore();
    }
  }, [detail, loading, loadingMore, hasMore, open, loadMore]);

  const handleScroll = () => {
    if (loadingRef.current || loadingMoreRef.current || !hasMoreRef.current) return;
    const el = scrollRef.current;
    if (el && el.scrollTop <= SCROLL_LOAD_THRESHOLD) {
      void loadMore();
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-3xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t('logs.sessionDetailTitle')}</DialogTitle>
          <DialogDescription className="font-mono break-all">
            {detail?.session_id || sessionId}
          </DialogDescription>
        </DialogHeader>
        {loading && <div className="text-sm text-muted-foreground py-4">{t('common.loading')}</div>}
        {error && <Alert variant="destructive">{error}</Alert>}
        {detail && !loading && (
          <div className="space-y-4">
            <div>
              <div className="mb-1 text-xs font-semibold uppercase text-muted-foreground">
                {t('logs.sessionTranscript')}
              </div>
              <div className="mb-2 text-[11px] text-muted-foreground">{t('logs.sessionTranscriptNote')}</div>
              <div className="rounded-md border">
                <div className="flex h-7 items-center justify-center border-b bg-muted/40 text-[11px] text-muted-foreground">
                  {loadingMore
                    ? t('logs.sessionLoadingOlder')
                    : hasMore
                      ? t('logs.sessionScrollHint')
                      : detail.transcript.length > 0
                        ? t('logs.sessionStartReached')
                        : ''}
                </div>
                <div
                  ref={scrollRef}
                  onScroll={handleScroll}
                  className="max-h-[52vh] min-h-[10rem] overflow-y-auto p-3"
                >
                  <ConversationTranscript messages={detail.transcript} />
                </div>
              </div>
            </div>
            <div>
              <div className="mb-1 text-xs font-semibold uppercase text-muted-foreground">
                {t('logs.sessionRequestsTitle')} ({detail.logs.length}
                {total > detail.logs.length ? ` / ${total}` : ''})
              </div>
              <div className="max-h-[30vh] space-y-1.5 overflow-y-auto pr-1">
                {detail.logs.map((l) => (
                  <div
                    key={l.id}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="font-mono font-medium truncate">{l.requested_model}</div>
                      <div className="text-[11px] text-muted-foreground">
                        {formatDateTime(l.created_at)} · {l.api_key_name || keyFallback}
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
                      {l.body_logged && !l.body_expired && canViewBody && onOpenBody && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon"
                          onClick={() => onOpenBody(l)}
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
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t('common.close')}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
