import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, APIError } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { Alert } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { MarkdownView } from '@/components/MarkdownView';
import { LegalSummaryBanner } from '@/components/LegalSummaryBanner';
import { pickLegalTranslation } from '@/components/LegalViewerModal';

export function LegalConsentModal() {
  const { t, i18n } = useTranslation();
  const { legalConsent, effectiveLogging, refreshProfile, logout } = useAuth();
  const [accepted, setAccepted] = useState<Record<string, boolean>>({});
  const [activeDocId, setActiveDocId] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const open = Boolean(legalConsent?.requires_consent && legalConsent.pending_documents.length > 0);
  const docs = legalConsent?.pending_documents || [];

  useEffect(() => {
    if (open && docs.length > 0) {
      setActiveDocId((prev) => (docs.some((d) => d.id === prev) ? prev : docs[0].id));
    }
  }, [open, docs]);

  if (!open) return null;

  const allAccepted = docs.every((d) => !d.is_required || accepted[d.id]);
  const activeDoc = docs.find((d) => d.id === activeDocId) || docs[0];
  const tr = activeDoc ? pickLegalTranslation(activeDoc, i18n.language) : null;

  const handleSubmit = async () => {
    setError('');
    setSubmitting(true);
    try {
      const acceptedDocs = docs
        .filter((d) => accepted[d.id])
        .map((d) => ({ id: d.id, version: d.version }));
      await api.submitLegalConsent({
        accepted_document_ids: acceptedDocs.map((d) => d.id),
        accepted_documents: acceptedDocs,
        logging_policy_signature: legalConsent?.logging_policy_signature || '',
        locale: i18n.language,
      });
      await refreshProfile();
    } catch (err) {
      if (err instanceof APIError && err.code === 'consent_outdated') {
        setAccepted({});
        await refreshProfile();
        setError(t('legal.consentOutdated'));
      } else {
        setError(err instanceof APIError ? err.message : 'Consent failed');
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={() => {}}>
      <DialogContent className="max-w-3xl max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t('legal.reconsentTitle')}</DialogTitle>
        </DialogHeader>

        <Alert variant="warning">
          {legalConsent?.reason === 'logging_policy_changed'
            ? t('legal.reconsentReasonPolicy')
            : t('legal.reconsentReasonDoc')}
          <div className="text-xs mt-1">{t('legal.apiKeyUnaffectedNotice')}</div>
        </Alert>

        {error && <Alert variant="destructive">{error}</Alert>}

        <div className="flex flex-wrap gap-2">
          {docs.map((d) => {
            const dtr = pickLegalTranslation(d, i18n.language);
            return (
              <Button
                key={d.id}
                type="button"
                variant={d.id === activeDoc?.id ? 'default' : 'outline'}
                size="sm"
                onClick={() => setActiveDocId(d.id)}
              >
                {dtr.title} <Badge variant="secondary" className="ml-1.5">v{d.version}</Badge>
              </Button>
            );
          })}
        </div>

        {activeDoc && tr && (
          <div className="border rounded-md p-4 max-h-72 overflow-y-auto space-y-3 bg-card">
            {activeDoc.doc_type === 'logging_notice' && (
              <LegalSummaryBanner effective={effectiveLogging} />
            )}
            <MarkdownView content={tr.content_md} />
          </div>
        )}

        <div className="space-y-2 border-t pt-3">
          {docs.map((d) => {
            const dtr = pickLegalTranslation(d, i18n.language);
            return (
              <label key={d.id} className="flex items-center gap-2 text-sm cursor-pointer">
                <input
                  type="checkbox"
                  checked={Boolean(accepted[d.id])}
                  onChange={(e) => setAccepted((prev) => ({ ...prev, [d.id]: e.target.checked }))}
                />
                <span>
                  [{d.is_required ? t('legal.required') : t('legal.optional')}] {dtr.title} (v{d.version})
                </span>
              </label>
            );
          })}
        </div>

        <div className="flex justify-between pt-2">
          <Button type="button" variant="outline" onClick={logout}>
            {t('auth.logout')}
          </Button>
          <Button type="button" disabled={!allAccepted || submitting} onClick={handleSubmit}>
            {submitting ? t('common.loading') : t('legal.agreeAndContinue')}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
