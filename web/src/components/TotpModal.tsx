import React, { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Check, Copy, ShieldCheck } from 'lucide-react';
import { api, APIError } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Alert } from '@/components/ui/alert';

interface TotpModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  mandatory?: boolean;
  onRecoveryPendingChange?: (pending: boolean) => void;
}

export function TotpModal({
  open,
  onOpenChange,
  mandatory = false,
  onRecoveryPendingChange,
}: TotpModalProps) {
  const { t } = useTranslation();
  const { totpStatus, refreshProfile } = useAuth();
  const [secret, setSecret] = useState('');
  const [otpauthURL, setOtpauthURL] = useState('');
  const [code, setCode] = useState('');
  const [password, setPassword] = useState('');
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([]);
  const [copiedKey, setCopiedKey] = useState(false);
  const [copiedRecovery, setCopiedRecovery] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const isEnrolled = Boolean(totpStatus?.user_enabled);

  useEffect(() => {
    if (!open) {
      setCode('');
      setPassword('');
      setError('');
      setCopiedKey(false);
      setCopiedRecovery(false);
      return;
    }
    if (!isEnrolled && recoveryCodes.length === 0) {
      setBusy(true);
      setError('');
      api
        .setupTOTP()
        .then((res) => {
          setSecret(res.secret);
          setOtpauthURL(res.otpauth_url);
        })
        .catch((err) => setError(err instanceof APIError ? err.message : 'Failed to start 2FA setup'))
        .finally(() => setBusy(false));
    }
  }, [open, isEnrolled, recoveryCodes.length]);

  const handleVerify = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setBusy(true);
    try {
      const res = await api.verifyTOTP(code.trim());
      setRecoveryCodes(res.recovery_codes);
      onRecoveryPendingChange?.(true);
      setCode('');
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Verification failed');
    } finally {
      setBusy(false);
    }
  };

  const handleDisable = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setBusy(true);
    try {
      await api.disableTOTP({ password, code: code.trim() });
      setPassword('');
      setCode('');
      await refreshProfile();
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Disable failed');
    } finally {
      setBusy(false);
    }
  };

  const handleClose = () => {
    if (mandatory && !isEnrolled && recoveryCodes.length === 0) return;
    if (recoveryCodes.length > 0) {
      onRecoveryPendingChange?.(false);
    }
    setRecoveryCodes([]);
    onOpenChange(false);
  };

  return (
    <Dialog open={open} onOpenChange={(o) => !o && handleClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <ShieldCheck className="h-5 w-5 text-primary" />
            {mandatory ? t('totp.mandatoryTitle') : t('totp.title')}
          </DialogTitle>
          <DialogDescription>
            {mandatory ? t('totp.mandatoryDesc') : t('totp.desc')}
          </DialogDescription>
        </DialogHeader>

        {error && <Alert variant="destructive">{error}</Alert>}

        {recoveryCodes.length > 0 ? (
          <div className="space-y-4">
            <Alert variant="warning">{t('totp.recoveryWarning')}</Alert>
            <div className="grid grid-cols-2 gap-2 rounded-md border bg-muted/40 p-3 font-mono text-xs">
              {recoveryCodes.map((c) => (
                <div key={c} className="rounded bg-background px-2 py-1 text-center border">
                  {c}
                </div>
              ))}
            </div>
            <div className="flex justify-between gap-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={async () => {
                  await navigator.clipboard.writeText(recoveryCodes.join('\n'));
                  setCopiedRecovery(true);
                }}
              >
                {copiedRecovery ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
                {copiedRecovery ? t('common.copied') : t('totp.copyRecovery')}
              </Button>
              <Button type="button" onClick={handleClose}>
                {t('common.close')}
              </Button>
            </div>
          </div>
        ) : !isEnrolled ? (
          <form onSubmit={handleVerify} className="space-y-4">
            <div className="space-y-2 rounded-md border bg-muted/30 p-3 text-xs">
              <div className="font-semibold">{t('totp.secretLabel')}</div>
              <div className="flex items-center gap-2">
                <Input readOnly value={secret} className="font-mono text-xs" />
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={async () => {
                    await navigator.clipboard.writeText(secret);
                    setCopiedKey(true);
                  }}
                >
                  {copiedKey ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                </Button>
              </div>
              <div className="text-muted-foreground break-all font-mono text-[11px]">{otpauthURL}</div>
            </div>

            <div className="space-y-1.5">
              <Label>{t('totp.enterCode')}</Label>
              <Input
                required
                inputMode="numeric"
                maxLength={6}
                placeholder="123456"
                value={code}
                onChange={(e) => setCode(e.target.value)}
              />
            </div>

            <div className="flex justify-end gap-2">
              {!mandatory && (
                <Button type="button" variant="outline" onClick={handleClose}>
                  {t('common.cancel')}
                </Button>
              )}
              <Button type="submit" disabled={busy || code.trim().length < 6}>
                {busy ? t('common.loading') : t('totp.activate')}
              </Button>
            </div>
          </form>
        ) : (
          <form onSubmit={handleDisable} className="space-y-4">
            <Alert variant="success">{t('totp.alreadyEnabled')}</Alert>
            {totpStatus?.policy === 'required' ? (
              <p className="text-xs text-muted-foreground">{t('totp.cannotDisableRequired')}</p>
            ) : (
              <>
                <div className="space-y-1.5">
                  <Label>{t('common.password')}</Label>
                  <Input
                    type="password"
                    required
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>{t('totp.enterCode')}</Label>
                  <Input
                    required
                    inputMode="numeric"
                    maxLength={6}
                    placeholder="123456"
                    value={code}
                    onChange={(e) => setCode(e.target.value)}
                  />
                </div>
                <div className="flex justify-end gap-2">
                  <Button type="button" variant="outline" onClick={handleClose}>
                    {t('common.cancel')}
                  </Button>
                  <Button type="submit" variant="destructive" disabled={busy}>
                    {t('totp.disable')}
                  </Button>
                </div>
              </>
            )}
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
