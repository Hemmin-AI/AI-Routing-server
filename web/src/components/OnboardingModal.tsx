import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api, APIError } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/switch';
import { Label } from '@/components/ui/label';
import { Alert } from '@/components/ui/alert';

export function OnboardingModal() {
  const { t } = useTranslation();
  const { user, effectiveLogging, legalConsent, refreshProfile } = useAuth();
  const [dataSharing, setDataSharing] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  // Show onboarding after any required legal consent is complete,
  // only when policy ② allows user choice and ① is not forced.
  const open = Boolean(
    user &&
      !user.onboarding_completed &&
      !legalConsent?.requires_consent &&
      effectiveLogging &&
      !effectiveLogging.force_logging &&
      effectiveLogging.user_choice_allowed,
  );

  if (!open) return null;

  const handleConfirm = async () => {
    setError('');
    setSaving(true);
    try {
      await api.updateMyPreferences({
        data_sharing_enabled: dataSharing,
        complete_onboarding: true,
      });
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save preference');
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={() => {}}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('onboarding.title')}</DialogTitle>
        </DialogHeader>

        <div className="space-y-4">
          <p className="text-sm text-muted-foreground">{t('onboarding.desc')}</p>

          {error && <Alert variant="destructive">{error}</Alert>}

          <div className="flex items-start justify-between gap-4 rounded-md border p-4 bg-muted/40">
            <div className="space-y-1">
              <Label className="text-sm font-semibold">{t('onboarding.toggleLabel')}</Label>
              <p className="text-xs text-muted-foreground">{t('onboarding.toggleDesc')}</p>
            </div>
            <Switch checked={dataSharing} onCheckedChange={setDataSharing} />
          </div>

          <p className="text-xs text-muted-foreground">{t('onboarding.changeAnytime')}</p>

          <div className="flex justify-end">
            <Button onClick={handleConfirm} disabled={saving}>
              {saving ? t('common.loading') : t('onboarding.confirm')}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
