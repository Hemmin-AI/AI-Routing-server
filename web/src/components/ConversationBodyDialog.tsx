import { useTranslation } from 'react-i18next';
import type { StoredConversationPayload } from '@/lib/api';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

function prettyJSON(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

export function ConversationBodyDialog({
  open,
  onOpenChange,
  body,
  loading,
  error,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  body: StoredConversationPayload | null;
  loading: boolean;
  error: string;
}) {
  const { t } = useTranslation();

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-3xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t('logs.bodyViewerTitle')}</DialogTitle>
        </DialogHeader>

        {loading && <div className="text-sm text-muted-foreground py-4">{t('common.loading')}</div>}
        {error && <div className="text-sm text-destructive py-2">{error}</div>}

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
