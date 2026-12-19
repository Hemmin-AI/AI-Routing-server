import { useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ShieldCheck, UserCircle2, Database, Lock } from 'lucide-react';
import { api, APIError } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/switch';
import { Label } from '@/components/ui/label';
import { Input } from '@/components/ui/input';
import { Alert } from '@/components/ui/alert';
import { TotpModal } from '@/components/TotpModal';

type AccountTab = 'profile' | 'security' | 'privacy';

function parseAccountTab(raw: string | null): AccountTab {
  if (raw === 'security' || raw === 'privacy') return raw;
  return 'profile';
}

export function AccountSecurityPage() {
  const { t } = useTranslation();
  const [searchParams, setSearchParams] = useSearchParams();
  const tab = parseAccountTab(searchParams.get('tab'));
  const applyTab = (next: AccountTab) => {
    setSearchParams(next === 'profile' ? {} : { tab: next }, { replace: true });
  };
  const { user, effectiveLogging, totpStatus, hasPermission, refreshProfile } = useAuth();
  const [totpOpen, setTotpOpen] = useState(false);
  const [savingPref, setSavingPref] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [currentPw, setCurrentPw] = useState('');
  const [newPw, setNewPw] = useState('');
  const [confirmPw, setConfirmPw] = useState('');
  const [savingPw, setSavingPw] = useState(false);
  const [pwError, setPwError] = useState('');
  const [pwNotice, setPwNotice] = useState('');

  const handleChangePassword = async (e: React.FormEvent) => {
    e.preventDefault();
    setPwError('');
    setPwNotice('');
    if (!currentPw) {
      setPwError(t('account.currentPasswordRequired'));
      return;
    }
    if (newPw.length < 8) {
      setPwError(t('auth.passwordMin'));
      return;
    }
    if (newPw !== confirmPw) {
      setPwError(t('account.passwordsMismatch'));
      return;
    }
    setSavingPw(true);
    try {
      await api.changeMyPassword({ current_password: currentPw, new_password: newPw });
      setCurrentPw('');
      setNewPw('');
      setConfirmPw('');
      setPwNotice(t('account.passwordChanged'));
    } catch (err) {
      if (err instanceof APIError && err.code === 'unauthorized') {
        setPwError(t('account.currentPasswordWrong'));
      } else if (
        err instanceof APIError &&
        err.code === 'validation_error' &&
        err.message.toLowerCase().includes('password')
      ) {
        setPwError(t('auth.passwordMin'));
      } else {
        setPwError(err instanceof APIError ? err.message : t('auth.requestFailed'));
      }
    } finally {
      setSavingPw(false);
    }
  };

  const toggleDataSharing = async (checked: boolean) => {
    setSavingPref(true);
    setError('');
    setNotice('');
    try {
      await api.updateMyPreferences({ data_sharing_enabled: checked, complete_onboarding: true });
      await refreshProfile();
      setNotice(t('account.preferencesSaved'));
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to save preferences');
    } finally {
      setSavingPref(false);
    }
  };

  const canManageAuthSettings = hasPermission('admin.settings');
  const accountTabs: Array<{ id: AccountTab; label: string }> = [
    { id: 'profile', label: t('account.tabProfile') },
    ...(totpStatus?.system_enabled || tab === 'security'
      ? [{ id: 'security' as const, label: t('account.tabSecurity') }]
      : []),
    ...(effectiveLogging || tab === 'privacy'
      ? [{ id: 'privacy' as const, label: t('account.tabPrivacy') }]
      : []),
  ];

  return (
    <div className="space-y-6 max-w-3xl">
      <div>
        <h1 className="text-2xl font-bold">{t('account.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">
          {totpStatus?.system_enabled ? t('account.subtitle') : t('account.subtitleWithoutTotp')}
        </p>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}
      {notice && <Alert variant="success">{notice}</Alert>}

      {accountTabs.length > 1 && (
        <div className="flex flex-wrap gap-2" role="tablist" aria-label={t('account.title')}>
          {accountTabs.map((item) => (
            <Button
              key={item.id}
              type="button"
              role="tab"
              aria-selected={tab === item.id}
              variant={tab === item.id ? 'default' : 'outline'}
              size="sm"
              onClick={() => applyTab(item.id)}
            >
              {item.label}
            </Button>
          ))}
        </div>
      )}

      {/* Profile Summary Card */}
      {tab === 'profile' && (
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <UserCircle2 className="h-5 w-5 text-primary" />
            {t('account.profileTitle')}
          </CardTitle>
          <CardDescription>{t('account.profileDesc')}</CardDescription>
        </CardHeader>
        <CardContent>
          <dl className="grid grid-cols-1 sm:grid-cols-2 gap-4 text-sm">
            <div>
              <dt className="text-xs text-muted-foreground">{t('auth.displayName')}</dt>
              <dd className="font-medium mt-0.5">{user?.display_name || '-'}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">{t('common.email')}</dt>
              <dd className="font-medium mt-0.5">{user?.email || '-'}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">{t('dashboard.policyGroup')}</dt>
              <dd className="mt-1">
                <Badge variant="secondary">{user?.policy_group?.name || '-'}</Badge>
              </dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">{t('account.authMethod')}</dt>
              <dd className="mt-1">
                {user?.external_idp ? (
                  <Badge variant="outline">{user.external_idp.toUpperCase()} SSO</Badge>
                ) : (
                  <Badge variant="outline">{t('account.authMethodPassword')}</Badge>
                )}
              </dd>
            </div>
          </dl>
        </CardContent>
      </Card>
      )}

      {tab === 'profile' && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Lock className="h-5 w-5 text-primary" />
              {t('account.passwordTitle')}
            </CardTitle>
            <CardDescription>{t('account.passwordDesc')}</CardDescription>
          </CardHeader>
          <CardContent>
            {user?.external_idp ? (
              <p className="text-xs text-muted-foreground">{t('account.ssoPasswordManaged')}</p>
            ) : (
              <form onSubmit={handleChangePassword} className="space-y-3">
                {pwError && <Alert variant="destructive">{pwError}</Alert>}
                {pwNotice && <Alert variant="success">{pwNotice}</Alert>}
                <div className="space-y-1.5">
                  <Label htmlFor="account-current-password">{t('account.currentPassword')}</Label>
                  <Input
                    id="account-current-password"
                    type="password"
                    autoComplete="current-password"
                    value={currentPw}
                    onChange={(e) => setCurrentPw(e.target.value)}
                  />
                </div>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div className="space-y-1.5">
                    <Label htmlFor="account-new-password">{t('account.newPassword')}</Label>
                    <Input
                      id="account-new-password"
                      type="password"
                      autoComplete="new-password"
                      value={newPw}
                      onChange={(e) => setNewPw(e.target.value)}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="account-confirm-password">{t('account.confirmPassword')}</Label>
                    <Input
                      id="account-confirm-password"
                      type="password"
                      autoComplete="new-password"
                      value={confirmPw}
                      onChange={(e) => setConfirmPw(e.target.value)}
                    />
                  </div>
                </div>
                <p className="text-xs text-muted-foreground">{t('auth.passwordMin')}</p>
                <div className="flex justify-end">
                  <Button type="submit" disabled={savingPw}>
                    {savingPw ? t('common.loading') : t('account.updatePassword')}
                  </Button>
                </div>
              </form>
            )}
          </CardContent>
        </Card>
      )}

      {/* 2FA Card */}
      {tab === 'security' && (
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle className="flex items-center gap-2">
                <ShieldCheck className="h-5 w-5 text-primary" />
                {t('totp.title')}
              </CardTitle>
              <CardDescription className="mt-1">{t('totp.desc')}</CardDescription>
            </div>
            {totpStatus?.system_enabled ? (
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant={totpStatus.user_enabled ? 'success' : 'secondary'}>
                  {totpStatus.user_enabled ? t('common.enabled') : t('account.totpNotRegistered')}
                </Badge>
                {totpStatus.policy === 'required' && (
                  <Badge variant="warning">{t('legal.required')}</Badge>
                )}
                <Button variant="outline" size="sm" onClick={() => setTotpOpen(true)}>
                  {totpStatus.user_enabled ? t('totp.manage') : t('totp.setupButton')}
                </Button>
              </div>
            ) : (
              <Badge variant="secondary">{t('common.disabled')}</Badge>
            )}
          </div>
        </CardHeader>
        {!totpStatus?.system_enabled && (
          <CardContent className="space-y-3">
            <p className="text-xs text-muted-foreground">{t('account.totpDisabledByAdmin')}</p>
            {canManageAuthSettings && (
              <Button asChild variant="outline" size="sm">
                <Link to="/admin/auth?tab=totp">{t('account.goToAuthSettings')}</Link>
              </Button>
            )}
          </CardContent>
        )}
      </Card>
      )}

      {/* Conversation Logging & Data Sharing Card */}
      {tab === 'privacy' && effectiveLogging && (
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-start justify-between gap-2">
              <div>
                <CardTitle className="flex items-center gap-2">
                  <Database className="h-5 w-5 text-primary" />
                  {t('dashboard.loggingStatusTitle')}
                </CardTitle>
                <CardDescription className="mt-1">{t('dashboard.loggingStatusDesc')}</CardDescription>
              </div>
              <Badge variant={effectiveLogging.should_log ? 'warning' : 'secondary'}>
                {effectiveLogging.should_log
                  ? effectiveLogging.reason === 'forced'
                    ? t('dashboard.loggingActiveForced')
                    : t('dashboard.loggingActiveOptIn')
                  : t('dashboard.loggingInactive')}
              </Badge>
            </div>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="flex flex-wrap gap-2 text-xs text-muted-foreground">
              <span>
                {t('legal.summaryRetention')}:{' '}
                <strong className="text-foreground">
                  {effectiveLogging.retention_days > 0
                    ? t('logging.daysCount', { days: effectiveLogging.retention_days })
                    : t('common.unlimited')}
                </strong>
              </span>
              <span>·</span>
              <span>
                {t('legal.summaryMasking')}:{' '}
                <strong className="text-foreground">
                  {effectiveLogging.masking_enabled ? t('common.enabled') : t('common.disabled')}
                </strong>
              </span>
            </div>

            {!effectiveLogging.force_logging && effectiveLogging.user_choice_allowed ? (
              <div className="flex items-center justify-between gap-4 rounded-md border p-3 bg-muted/30">
                <div>
                  <Label className="text-sm font-medium">{t('onboarding.toggleLabel')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{t('onboarding.toggleDesc')}</div>
                </div>
                <Switch
                  checked={effectiveLogging.data_sharing_enabled}
                  disabled={savingPref}
                  onCheckedChange={toggleDataSharing}
                />
              </div>
            ) : (
              <p className="text-xs text-muted-foreground">
                {effectiveLogging.force_logging
                  ? t('dashboard.loggingControlledForced')
                  : t('dashboard.loggingControlledDisabled')}
              </p>
            )}
          </CardContent>
        </Card>
      )}

      {tab === 'privacy' && !effectiveLogging && (
        <Alert>{t('account.privacyUnavailable')}</Alert>
      )}

      <TotpModal open={totpOpen} onOpenChange={setTotpOpen} />
    </div>
  );
}
