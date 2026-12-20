import { useTranslation } from 'react-i18next';
import type { AdminLogEntry, StoredConversationPayload, UserLogEntry } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatCost } from '@/lib/currency';
import { formatDateTime, formatTokens } from '@/lib/utils';
import { formatAdapterLabel, formatBodyReasonLabel, formatLogStatusLabel } from '@/lib/labels';
import { budgetToReasoningLevel, extractReasoningInfo } from '@/lib/logReasoning';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

function prettyJSON(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

function isAdminLog(log: UserLogEntry | AdminLogEntry): log is AdminLogEntry {
  return 'egress_protocol' in log || 'user_email' in log;
}

export function ConversationBodyDialog({
  open,
  onOpenChange,
  body,
  loading,
  error,
  log,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  body: StoredConversationPayload | null;
  loading: boolean;
  error: string;
  log?: UserLogEntry | AdminLogEntry | null;
}) {
  const { t } = useTranslation();
  const { display } = useAuth();

  const adminLog = log && isAdminLog(log) ? log : null;
  const reasoning = extractReasoningInfo(body, log);
  const reasoningLevel = !reasoning.enabled
    ? '-'
    : reasoning.effort
      ? reasoning.budgetTokens !== null
        ? t('logs.reasoningLevelBudget', {
            level: reasoning.effort,
            budget: formatTokens(reasoning.budgetTokens),
          })
        : reasoning.effort
      : reasoning.dynamic
        ? t('logs.reasoningLevelAuto')
        : reasoning.budgetTokens !== null
          ? t('logs.reasoningLevelBudget', {
              level: budgetToReasoningLevel(reasoning.budgetTokens),
              budget: formatTokens(reasoning.budgetTokens),
            })
          : t('logs.reasoningLevelDefault');

  const cacheRead = log?.cache_read_tokens || 0;
  const cacheWrite = log?.cache_write_tokens || 0;
  const cacheText =
    cacheRead + cacheWrite === 0
      ? t('logs.cacheHitNone')
      : t('logs.cacheHitSummary', {
          read: formatTokens(cacheRead),
          write: formatTokens(cacheWrite),
        });

  const originText = log
    ? adminLog
      ? `${adminLog.user_email || '-'} · ${
          log.api_key_id ? log.api_key_name || '-' : t('logs.originPlayground')
        }`
      : log.api_key_id
        ? `${log.api_key_name || '-'}${log.api_key_prefix ? ` (${log.api_key_prefix}…)` : ''}`
        : t('logs.originPlayground')
    : '-';
  const egressProtocol = adminLog?.egress_protocol || (adminLog ? body?.egress_protocol : '') || '';
  const usageStatusLabel =
    log?.usage_status === 'settled'
      ? t('logs.settled')
      : log?.usage_status === 'unknown'
        ? t('logs.unknown')
        : log?.usage_status || '-';

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-4xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t('logs.bodyViewerTitle')}</DialogTitle>
          {log?.request_id && (
            <DialogDescription className="font-mono text-xs break-all">{log.request_id}</DialogDescription>
          )}
        </DialogHeader>

        {loading && <div className="text-sm text-muted-foreground py-4">{t('common.loading')}</div>}
        {error && <div className="text-sm text-destructive py-2">{error}</div>}

        {log && (
          <div className="rounded-md border p-3">
            <div className="mb-2 text-xs font-semibold uppercase text-muted-foreground">
              {t('logs.bodyViewerMetaTitle')}
            </div>
            <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-xs">
              <dt className="text-muted-foreground">{t('common.createdAt')}</dt>
              <dd>{formatDateTime(log.created_at)}</dd>

              <dt className="text-muted-foreground">{t('logs.originLabel')}</dt>
              <dd className="break-words">{originText}</dd>

              <dt className="text-muted-foreground">{t('logs.requestedModel')}</dt>
              <dd className="flex flex-wrap items-center gap-1.5 font-mono">
                <span>{log.requested_model}</span>
                {log.context_1m && <Badge variant="outline">1M</Badge>}
                {log.is_byok && <Badge variant="secondary">BYOK</Badge>}
              </dd>

              <dt className="text-muted-foreground">{t('logs.protocol')}</dt>
              <dd>
                {formatAdapterLabel(t, log.ingress_protocol)}
                {egressProtocol ? ` → ${formatAdapterLabel(t, egressProtocol)}` : ''}
              </dd>

              {log.session_id && (
                <>
                  <dt className="text-muted-foreground">{t('logs.sessionId')}</dt>
                  <dd className="break-all">
                    <span className="font-mono">{log.session_id}</span>
                    {log.session_source && (
                      <span className="ml-1.5 text-muted-foreground">
                        ({t(`logs.sessionSource_${log.session_source}`, { defaultValue: log.session_source })})
                      </span>
                    )}
                  </dd>
                </>
              )}

              <dt className="text-muted-foreground">{t('common.tokens')}</dt>
              <dd>
                {t('logs.detailTokensNoCache', {
                  total: formatTokens(log.total_tokens),
                  input: formatTokens(log.input_tokens),
                  output: formatTokens(log.output_tokens),
                  reasoning: formatTokens(log.reasoning_tokens || 0),
                })}
              </dd>

              <dt className="text-muted-foreground">{t('logs.cacheHitLabel')}</dt>
              <dd>{cacheText}</dd>

              <dt className="text-muted-foreground">{t('logs.reasoningEnabledLabel')}</dt>
              <dd>
                <Badge variant={reasoning.enabled ? 'success' : 'secondary'}>
                  {reasoning.enabled ? t('logs.reasoningEnabledOn') : t('logs.reasoningEnabledOff')}
                </Badge>
              </dd>

              <dt className="text-muted-foreground">{t('logs.reasoningLevelLabel')}</dt>
              <dd>{reasoningLevel}</dd>

              <dt className="text-muted-foreground">{t('common.cost')}</dt>
              <dd>
                {log.is_byok ? (
                  <Badge variant="outline">BYOK</Badge>
                ) : log.usage_status === 'unknown' ? (
                  <Badge variant="warning">{t('logs.unknown')}</Badge>
                ) : (
                  formatCost(log.cost_nano_usd, display)
                )}
              </dd>

              <dt className="text-muted-foreground">{t('logs.latency')}</dt>
              <dd>
                {log.latency_ms}ms
                {adminLog?.fallback_attempts
                  ? ` · ${t('logs.fallbackCount', { count: adminLog.fallback_attempts })}`
                  : ''}
              </dd>

              <dt className="text-muted-foreground">{t('common.status')}</dt>
              <dd>
                <Badge variant={log.status === 'success' ? 'success' : 'destructive'}>
                  {formatLogStatusLabel(t, log.status)} ({log.http_status})
                </Badge>
                {adminLog?.error_code && (
                  <span className="ml-1.5 font-mono text-muted-foreground">{adminLog.error_code}</span>
                )}
              </dd>

              <dt className="text-muted-foreground">{t('logs.usageStatus')}</dt>
              <dd>{usageStatusLabel}</dd>

              {adminLog && (
                <>
                  <dt className="text-muted-foreground">{t('logs.routingTarget')}</dt>
                  <dd className="break-all">
                    {adminLog.provider_name || '-'} / {adminLog.upstream_model_id || '-'}
                  </dd>
                  <dt className="text-muted-foreground">{t('logs.bodyColumn')}</dt>
                  <dd>{formatBodyReasonLabel(t, adminLog.body_log_reason)}</dd>
                </>
              )}
            </dl>
          </div>
        )}

        {body && !loading && (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <Badge variant="outline">{body.requested_model}</Badge>
              <Badge variant="secondary">{body.ingress_protocol}</Badge>
              {body.egress_protocol && <Badge variant="secondary">→ {body.egress_protocol}</Badge>}
              {body.masked && <Badge variant="success">{t('logs.maskedBadge')}</Badge>}
              {body.aborted && <Badge variant="warning">{t('logs.abortedStreamBadge')}</Badge>}
            </div>

            <div>
              <div className="text-xs font-semibold uppercase text-muted-foreground mb-1">{t('logs.requestPayload')}</div>
              <pre className="rounded-md bg-muted p-3 text-xs font-mono overflow-x-auto max-h-72">
                {prettyJSON(body.request_body)}
              </pre>
            </div>

            <div>
              <div className="text-xs font-semibold uppercase text-muted-foreground mb-1">{t('logs.responsePayload')}</div>
              <pre className="rounded-md bg-muted p-3 text-xs font-mono overflow-x-auto max-h-72">
                {prettyJSON(body.response_body)}
              </pre>
            </div>

            {body.canonical_json && (
              <div>
                <div className="text-xs font-semibold uppercase text-muted-foreground mb-1">{t('logs.canonicalTrace')}</div>
                <pre className="rounded-md bg-muted p-3 text-xs font-mono overflow-x-auto max-h-60">
                  {prettyJSON(body.canonical_json)}
                </pre>
              </div>
            )}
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
