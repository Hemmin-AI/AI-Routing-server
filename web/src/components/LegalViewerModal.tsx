import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, type EffectiveLoggingPolicy, type LegalDocument, type LoggingSummary } from '@/lib/api';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { MarkdownView } from '@/components/MarkdownView';
import { LegalSummaryBanner } from '@/components/LegalSummaryBanner';

export function pickLegalTranslation(doc: LegalDocument, lang: string) {
  const map = doc.translations || {};
  return map[lang] || map['ko'] || map['en'] || Object.values(map)[0] || { title: doc.slug, content_md: '' };
}

export function LegalViewerModal({
  open,
  onOpenChange,
  initialSlug,
  effectiveLogging,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  initialSlug?: string;
  effectiveLogging?: EffectiveLoggingPolicy;
}) {
  const { t, i18n } = useTranslation();
  const [docs, setDocs] = useState<LegalDocument[]>([]);
  const [summary, setSummary] = useState<LoggingSummary | undefined>(undefined);
  const [activeSlug, setActiveSlug] = useState(initialSlug || '');

  useEffect(() => {
    if (!open) return;
    api
      .activeLegal()
      .then((res) => {
        setDocs(res.documents || []);
        setSummary(res.logging_summary);
        if (initialSlug && res.documents.some((d) => d.slug === initialSlug)) {
          setActiveSlug(initialSlug);
        } else if (res.documents[0]) {
          setActiveSlug(res.documents[0].slug);
        }
      })
      .catch(() => {});
  }, [open, initialSlug]);

  const currentDoc = docs.find((d) => d.slug === activeSlug) || docs[0];
  const tr = currentDoc ? pickLegalTranslation(currentDoc, i18n.language) : null;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-3xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t('legal.viewerTitle')}</DialogTitle>
        </DialogHeader>

        <div className="flex flex-wrap gap-2 border-b pb-3">
          {docs.map((d) => {
            const dtr = pickLegalTranslation(d, i18n.language);
            return (
              <Button
                key={d.id}
                variant={d.slug === currentDoc?.slug ? 'default' : 'outline'}
                size="sm"
                onClick={() => setActiveSlug(d.slug)}
              >
                {dtr.title} <Badge variant="secondary" className="ml-1.5">v{d.version}</Badge>
              </Button>
            );
          })}
        </div>

        {currentDoc && tr && (
          <div className="space-y-4 py-2">
            {currentDoc.doc_type === 'logging_notice' && (
              <LegalSummaryBanner summary={summary} effective={effectiveLogging} />
            )}
            <MarkdownView content={tr.content_md} />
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
