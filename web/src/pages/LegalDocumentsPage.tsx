import React, { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { FileText, Pencil, Plus, RotateCcw, Trash2 } from 'lucide-react';
import {
  api,
  APIError,
  type LegalDocument,
  type LegalTranslation,
  type LoggingSummary,
} from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { formatDocTypeLabel } from '@/lib/labels';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { EmptyState } from '@/components/EmptyState';
import { MarkdownView } from '@/components/MarkdownView';
import { LegalSummaryBanner } from '@/components/LegalSummaryBanner';
import { pickLegalTranslation } from '@/components/LegalViewerModal';

export function LegalDocumentsPage() {
  const { t, i18n } = useTranslation();
  const { refreshProfile, refreshStatus } = useAuth();
  const [legalEnabled, setLegalEnabled] = useState(false);
  const [docs, setDocs] = useState<LegalDocument[]>([]);
  const [templates, setTemplates] = useState<LegalDocument[]>([]);
  const [summary, setSummary] = useState<LoggingSummary | undefined>(undefined);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  // Editor state
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<LegalDocument | null>(null);
  const [slug, setSlug] = useState('');
  const [docType, setDocType] = useState<'terms' | 'privacy' | 'logging_notice' | 'custom'>('custom');
  const [isRequired, setIsRequired] = useState(true);
  const [enabled, setEnabled] = useState(true);
  const [displayOrder, setDisplayOrder] = useState(100);
  const [bumpVersion, setBumpVersion] = useState(true);
  const [activeLocale, setActiveLocale] = useState<'ko' | 'en'>('ko');
  const [previewMode, setPreviewMode] = useState(false);
  const [translations, setTranslations] = useState<Record<string, LegalTranslation>>({
    ko: { title: '', content_md: '' },
    en: { title: '', content_md: '' },
  });

  const load = useCallback(async () => {
    try {
      const [res, tmpl] = await Promise.all([api.adminLegalDocuments(), api.adminLegalTemplates()]);
      setLegalEnabled(res.legal_enabled);
      setDocs(res.documents);
      setSummary(res.logging_summary);
      setTemplates(tmpl.templates);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to load legal documents');
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const toggleLegalMaster = async (val: boolean) => {
    setError('');
    setNotice('');
    try {
      await api.updateAdminSettings({ legal_enabled: val });
      setLegalEnabled(val);
      setNotice(val ? t('legal.enabledNotice') : t('legal.disabledNotice'));
      await Promise.all([refreshProfile(), refreshStatus()]);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to update legal setting');
    }
  };

  const openNew = () => {
    setEditing(null);
    setSlug('');
    setDocType('custom');
    setIsRequired(true);
    setEnabled(true);
    setDisplayOrder(100);
    setBumpVersion(false);
    setActiveLocale('ko');
    setPreviewMode(false);
    setTranslations({
      ko: { title: '', content_md: '' },
      en: { title: '', content_md: '' },
    });
    setOpen(true);
  };

  const openEdit = (d: LegalDocument) => {
    setEditing(d);
    setSlug(d.slug);
    setDocType(d.doc_type);
    setIsRequired(d.is_required);
    setEnabled(d.enabled);
    setDisplayOrder(d.display_order);
    setBumpVersion(false);
    setActiveLocale(i18n.language === 'en' ? 'en' : 'ko');
    setPreviewMode(false);
    setTranslations({
      ko: d.translations?.ko || { title: '', content_md: '' },
      en: d.translations?.en || { title: '', content_md: '' },
      ...d.translations,
    });
    setOpen(true);
  };

  const loadTemplateForType = () => {
    const found = templates.find((tm) => tm.doc_type === docType) || templates[0];
    if (!found) return;
    setTranslations({
      ko: found.translations?.ko || { title: '', content_md: '' },
      en: found.translations?.en || { title: '', content_md: '' },
    });
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setNotice('');
    try {
      if (editing) {
        await api.updateLegalDocument(editing.id, {
          doc_type: docType,
          is_required: isRequired,
          enabled,
          display_order: Number(displayOrder) || 100,
          translations,
          bump_version: bumpVersion,
        });
      } else {
        await api.createLegalDocument({
          slug,
          doc_type: docType,
          is_required: isRequired,
          enabled,
          display_order: Number(displayOrder) || 100,
          translations,
        });
      }
      setOpen(false);
      await Promise.all([load(), refreshProfile(), refreshStatus()]);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save legal document');
    }
  };

  const curTr = translations[activeLocale] || { title: '', content_md: '' };
  const setCurTr = (patch: Partial<LegalTranslation>) => {
    setTranslations((prev) => ({
      ...prev,
      [activeLocale]: { ...(prev[activeLocale] || { title: '', content_md: '' }), ...patch },
    }));
  };

  return (
    <div className="space-y-6 max-w-5xl">
      <div className="flex items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold">{t('legal.adminTitle')}</h1>
          <p className="text-sm text-muted-foreground mt-1">{t('legal.adminSubtitle')}</p>
        </div>
        {docs.length > 0 && (
          <Button onClick={openNew}>
            <Plus className="h-4 w-4" />
            {t('legal.addDocument')}
          </Button>
        )}
      </div>

      <Alert variant="warning">{t('legal.notLegalAdviceDisclaimer')}</Alert>
      {error && <Alert variant="destructive">{error}</Alert>}
      {notice && <Alert variant="success">{notice}</Alert>}

      <Card>
        <CardContent className="pt-6 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <div>
              <div className="font-semibold text-sm">{t('legal.masterToggleTitle')}</div>
              <div className="text-xs text-muted-foreground mt-0.5">{t('legal.masterToggleDesc')}</div>
            </div>
            <div className="flex items-center gap-2">
              <Badge variant={legalEnabled ? 'success' : 'secondary'}>
                {legalEnabled ? t('legal.masterAppliedOn') : t('legal.masterAppliedOff')}
              </Badge>
              <Switch
                aria-label={t('legal.masterToggleTitle')}
                checked={legalEnabled}
                onCheckedChange={toggleLegalMaster}
              />
            </div>
          </div>
          <p className="text-xs text-muted-foreground border-t pt-2">{t('legal.masterScopeNote')}</p>
          {!legalEnabled && <Alert variant="warning">{t('legal.masterOffDocsNote')}</Alert>}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('legal.documentsListTitle')}</CardTitle>
          <CardDescription>{t('legal.documentsListDesc')}</CardDescription>
        </CardHeader>
        <CardContent>
          {docs.length === 0 ? (
            <EmptyState
              icon={<FileText className="h-9 w-9" />}
              title={t('legal.emptyTitle')}
              description={t('legal.emptyDesc')}
              action={
                <Button onClick={openNew}>
                  <Plus className="h-4 w-4" />
                  {t('legal.addDocument')}
                </Button>
              }
            />
          ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('common.name')}</TableHead>
                <TableHead>{t('legal.docType')}</TableHead>
                <TableHead>{t('legal.version')}</TableHead>
                <TableHead>{t('legal.requirement')}</TableHead>
                <TableHead>{t('common.status')}</TableHead>
                <TableHead>{t('legal.appliedStatusCol')}</TableHead>
                <TableHead>{t('common.actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {docs.map((d) => {
                const tr = pickLegalTranslation(d, i18n.language);
                return (
                  <TableRow key={d.id}>
                    <TableCell>
                      <div className="font-medium flex items-center gap-1.5">
                        <FileText className="h-4 w-4 text-muted-foreground" />
                        {tr.title}
                      </div>
                      <div className="text-xs text-muted-foreground font-mono">{d.slug}</div>
                    </TableCell>
                    <TableCell className="text-xs">{formatDocTypeLabel(t, d.doc_type)}</TableCell>
                    <TableCell>
                      <Badge variant="outline">v{d.version}</Badge>
                    </TableCell>
                    <TableCell>
                      <Badge variant={d.is_required ? 'warning' : 'secondary'}>
                        {d.is_required ? t('legal.required') : t('legal.optional')}
                      </Badge>
                    </TableCell>
                    <TableCell>
                      <Badge variant={d.enabled ? 'success' : 'secondary'}>
                        {d.enabled ? t('common.enabled') : t('common.disabled')}
                      </Badge>
                    </TableCell>
                    <TableCell>
                      <Badge variant={legalEnabled && d.enabled ? (d.is_required ? 'warning' : 'success') : 'secondary'}>
                        {!legalEnabled
                          ? t('legal.appliedGlobalDisabled')
                          : !d.enabled
                            ? t('common.disabled')
                            : d.is_required
                              ? t('legal.appliedRequired')
                              : t('legal.appliedOptional')}
                      </Badge>
                    </TableCell>
                    <TableCell className="flex gap-1.5">
                      <Button
                        variant="outline"
                        size="sm"
                        aria-label={t('common.edit')}
                        title={t('common.edit')}
                        onClick={() => openEdit(d)}
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </Button>
                      <Button
                        variant="destructive"
                        size="sm"
                        aria-label={t('common.delete')}
                        title={t('common.delete')}
                        onClick={async () => {
                          try {
                            await api.deleteLegalDocument(d.id);
                            await load();
                          } catch (err) {
                            setError(err instanceof APIError ? err.message : 'Delete failed');
                          }
                        }}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
          )}
        </CardContent>
      </Card>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="max-w-4xl max-h-[90vh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{editing ? `${editing.slug} (v${editing.version})` : t('legal.addDocument')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleSave} className="space-y-4">
            <div className="grid grid-cols-3 gap-3">
              {!editing && (
                <div>
                  <Label>{t('groups.slug')}</Label>
                  <Input required value={slug} onChange={(e) => setSlug(e.target.value)} placeholder="acceptable-use" />
                </div>
              )}
              <div>
                <Label>{t('legal.docType')}</Label>
                <Select
                  value={docType}
                  onChange={(e) => setDocType(e.target.value as 'terms' | 'privacy' | 'logging_notice' | 'custom')}
                >
                  <option value="terms">{formatDocTypeLabel(t, 'terms')}</option>
                  <option value="privacy">{formatDocTypeLabel(t, 'privacy')}</option>
                  <option value="logging_notice">{formatDocTypeLabel(t, 'logging_notice')}</option>
                  <option value="custom">{formatDocTypeLabel(t, 'custom')}</option>
                </Select>
              </div>
              <div>
                <Label>{t('legal.displayOrder')}</Label>
                <Input
                  type="number"
                  value={displayOrder}
                  onChange={(e) => setDisplayOrder(Number(e.target.value) || 100)}
                />
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-6">
              <div className="flex items-center gap-2">
                <Switch checked={enabled} onCheckedChange={setEnabled} />
                <Label>{t('common.enabled')}</Label>
              </div>
              <div className="flex items-center gap-2">
                <Switch checked={isRequired} onCheckedChange={setIsRequired} />
                <Label>{t('legal.requiredConsent')}</Label>
              </div>
              {editing && (
                <div className="flex items-center gap-2">
                  <Switch checked={bumpVersion} onCheckedChange={setBumpVersion} />
                  <Label>{t('legal.bumpVersionReconsent', { next: editing.version + 1 })}</Label>
                </div>
              )}
            </div>

            <div className="flex flex-wrap items-center justify-between gap-2 border-t pt-3">
              <div className="flex gap-2">
                <Button
                  type="button"
                  size="sm"
                  variant={activeLocale === 'ko' ? 'default' : 'outline'}
                  onClick={() => setActiveLocale('ko')}
                >
                  한국어 (ko)
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant={activeLocale === 'en' ? 'default' : 'outline'}
                  onClick={() => setActiveLocale('en')}
                >
                  English (en)
                </Button>
              </div>
              <div className="flex gap-2">
                {docType !== 'custom' && (
                  <Button type="button" size="sm" variant="outline" onClick={loadTemplateForType}>
                    <RotateCcw className="h-3.5 w-3.5" />
                    {t('legal.loadDefaultTemplate')}
                  </Button>
                )}
                <Button type="button" size="sm" variant="outline" onClick={() => setPreviewMode((p) => !p)}>
                  {previewMode ? t('legal.editMarkdown') : t('legal.previewMarkdown')}
                </Button>
              </div>
            </div>

            <div className="space-y-2">
              <Label>{t('legal.docTitle')}</Label>
              <Input
                required
                value={curTr.title}
                onChange={(e) => setCurTr({ title: e.target.value })}
                placeholder={activeLocale === 'ko' ? '서비스 이용약관' : 'Terms of Service'}
              />
            </div>

            {previewMode ? (
              <div className="border rounded-md p-4 min-h-[260px] space-y-3 bg-card">
                {docType === 'logging_notice' && <LegalSummaryBanner summary={summary} />}
                <MarkdownView content={curTr.content_md} />
              </div>
            ) : (
              <div className="space-y-1.5">
                <Label>Markdown ({activeLocale})</Label>
                <textarea
                  className="w-full min-h-[260px] rounded-md border border-input bg-background px-3 py-2 text-xs font-mono"
                  value={curTr.content_md}
                  onChange={(e) => setCurTr({ content_md: e.target.value })}
                />
              </div>
            )}

            <div className="flex justify-end gap-2 pt-2">
              <Button type="button" variant="outline" onClick={() => setOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button type="submit">{t('common.save')}</Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
