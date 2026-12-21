import React, { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { KeyRound, Mail, ShieldCheck, Ticket } from 'lucide-react';
import { useAuth } from '@/context/AuthContext';
import { api, APIError, type InvitePreview } from '@/lib/api';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Button } from '@/components/ui/button';
import { Alert } from '@/components/ui/alert';
import { LegalViewerModal, pickLegalTranslation } from '@/components/LegalViewerModal';

export function AuthPage() {
  const { t, i18n } = useTranslation();
  const { status, refreshProfile, refreshStatus } = useAuth();
  const initialized = status?.initialized ?? true;
  const selfSignupEnabled = status?.self_signup_enabled ?? true;
  const legalEnabled = Boolean(status?.legal_enabled);
  const requiredDocs = status?.required_documents || [];
  const emailVerifyRequired = Boolean(status?.email_verification_required);

  const [mode, setMode] = useState<'login' | 'signup'>(initialized ? 'login' : 'signup');
  const [email, setEmail] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [inviteCode, setInviteCode] = useState('');
  const [invitePreview, setInvitePreview] = useState<InvitePreview | null>(null);
  const [verificationCode, setVerificationCode] = useState('');
  const [codeSent, setCodeSent] = useState(false);
  const [sendingCode, setSendingCode] = useState(false);

  const [mfaToken, setMfaToken] = useState('');
  const [mfaCode, setMfaCode] = useState('');

  const [acceptedDocs, setAcceptedDocs] = useState<Record<string, boolean>>({});
  const [viewerOpen, setViewerOpen] = useState(false);
  const [viewerSlug, setViewerSlug] = useState<string | undefined>(undefined);
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    const qs = new URLSearchParams(window.location.search);
    const inv = qs.get('invite');
    const ssoErr = qs.get('sso_error');
    const mfaPending = qs.get('mfa_required') === '1';
    if (ssoErr) {
      setError(ssoErr);
    }
    if (mfaPending) {
      // The MFA challenge token stays in an HttpOnly cookie set by the SSO
      // callback; never read it from the URL query.
      setMfaToken('__cookie__');
      setMfaCode('');
    }
    if (inv) {
      setInviteCode(inv);
      setMode('signup');
      api
        .validateInvite(inv)
        .then((res) => {
          if (!res || !res.valid) {
            setInvitePreview(null);
            setInviteCode('');
            setError(t('auth.inviteInvalid'));
            return;
          }
          setInvitePreview(res);
          setInviteCode(res.code || inv);
          if (res.invited_email) {
            setEmail(res.invited_email);
          }
        })
        .catch(() => {
          setInvitePreview(null);
          setInviteCode('');
          setError(t('auth.inviteInvalid'));
        });
    }
  }, [t]);

  const hasValidInvite = Boolean(invitePreview?.valid);
  const effectiveMode = !initialized || hasValidInvite ? 'signup' : mode;
  const canSignup = !initialized || selfSignupEnabled || hasValidInvite;
  const needsSignupLegal = effectiveMode === 'signup' && initialized && legalEnabled && requiredDocs.length > 0;
  const legalPolicySignature =
    (hasValidInvite ? invitePreview?.logging_policy_signature : undefined) ||
    status?.logging_policy_signature ||
    '';
  const allLegalAccepted = !needsSignupLegal || requiredDocs.every((d) => acceptedDocs[d.id]);

  const authErrorText = (err: unknown, context: 'login' | 'signup' | 'mfa') => {
    if (!(err instanceof APIError)) return t('auth.requestFailed');
    if (err.code === 'unauthorized' || err.status === 401) {
      if (context === 'mfa') return t('auth.invalid2FACode');
      return t('auth.invalidCredentials');
    }
    if (context === 'login' && (err.code === 'forbidden' || err.status === 403)) {
      return t('auth.accountDisabled');
    }
    if (context === 'signup') {
      if (err.code === 'signup_disabled') return t('auth.signupDisabled');
      if (err.code === 'invite_invalid') return t('auth.inviteInvalid');
      if (err.code === 'email_verification_required') return t('auth.emailVerificationRequired');
      if (err.code === 'domain_not_allowed') return t('auth.domainNotAllowed');
      if (err.code === 'conflict') return t('auth.emailAlreadyRegistered');
      if (err.code === 'validation_error') {
        const lower = err.message.toLowerCase();
        if (lower.includes('invalid email')) return t('auth.invalidEmail');
        if (lower.includes('required legal documents')) return t('auth.legalRequired');
        if (lower.includes('password')) return t('auth.passwordMin');
      }
    }
    return err.message || t('auth.requestFailed');
  };

  const handleSendCode = async () => {
    setError('');
    setSendingCode(true);
    try {
      await api.sendVerificationCode(email);
      setCodeSent(true);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Failed to send verification code');
    } finally {
      setSendingCode(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setSubmitting(true);
    const flow: 'login' | 'signup' | 'mfa' = mfaToken ? 'mfa' : effectiveMode === 'signup' ? 'signup' : 'login';
    try {
      if (mfaToken) {
        await api.verifyLogin2FA({
          mfa_token: mfaToken === '__cookie__' ? '' : mfaToken,
          code: mfaCode.trim(),
        });
        setMfaToken('');
        setMfaCode('');
        window.history.replaceState({}, '', '/');
        await Promise.all([refreshStatus(), refreshProfile()]);
        return;
      }

      if (effectiveMode === 'signup') {
        const acceptedDocsPayload = needsSignupLegal
          ? requiredDocs
              .filter((d) => acceptedDocs[d.id])
              .map((d) => ({ id: d.id, version: d.version }))
          : [];
        await api.signup({
          email,
          display_name: displayName,
          password,
          accepted_document_ids: needsSignupLegal ? acceptedDocsPayload.map((d) => d.id) : undefined,
          accepted_documents: needsSignupLegal ? acceptedDocsPayload : undefined,
          logging_policy_signature: needsSignupLegal ? legalPolicySignature : undefined,
          locale: i18n.language,
          invite_code:
            hasValidInvite && invitePreview?.valid
              ? (invitePreview.code || inviteCode).trim() || undefined
              : undefined,
          verification_code: verificationCode.trim() || undefined,
        });
        window.history.replaceState({}, '', '/');
        await Promise.all([refreshStatus(), refreshProfile()]);
      } else {
        const res = await api.login({ email, password });
        if (res.mfa_required && res.mfa_token) {
          setMfaToken(res.mfa_token);
          setMfaCode('');
          return;
        }
        await Promise.all([refreshStatus(), refreshProfile()]);
      }
    } catch (err) {
      if (err instanceof APIError && err.code === 'consent_outdated') {
        setAcceptedDocs({});
        await refreshStatus();
        setError(t('legal.consentOutdated'));
      } else {
        setError(authErrorText(err, flow));
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="min-h-screen flex items-center justify-center bg-muted/30 p-4">
      <div className="w-full max-w-md space-y-4">
        <div className="flex items-center justify-between">
          <div>
            <h1 className="text-2xl font-bold">{t('appTitle')}</h1>
            <p className="text-sm text-muted-foreground">{t('appSubtitle')}</p>
          </div>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              const next = i18n.language === 'ko' ? 'en' : 'ko';
              i18n.changeLanguage(next);
              localStorage.setItem('air_lang', next);
            }}
          >
            {i18n.language === 'ko' ? 'EN' : '한국어'}
          </Button>
        </div>

        {!initialized && (
          <Alert variant="warning">
            <div className="font-semibold">{t('auth.firstAdminTitle')}</div>
            <div className="text-xs mt-1">{t('auth.firstAdminDesc')}</div>
          </Alert>
        )}

        {hasValidInvite && invitePreview && (
          <Alert variant="success">
            <div className="flex items-center gap-1.5 font-semibold text-xs">
              <Ticket className="h-4 w-4" />
              {t('auth.inviteActiveTitle', { group: invitePreview.policy_group_name })}
            </div>
            <div className="text-xs mt-1">{t('auth.inviteActiveDesc')}</div>
          </Alert>
        )}

        <Card>
          <CardHeader>
            {!mfaToken && (
              <div className="flex gap-2 mb-2">
                {initialized && (
                  <Button
                    type="button"
                    variant={effectiveMode === 'login' ? 'default' : 'outline'}
                    size="sm"
                    onClick={() => {
                      setMode('login');
                      setInvitePreview(null);
                      setInviteCode('');
                      setError('');
                    }}
                  >
                    {t('auth.login')}
                  </Button>
                )}
                {canSignup && (
                  <Button
                    type="button"
                    variant={effectiveMode === 'signup' ? 'default' : 'outline'}
                    size="sm"
                    onClick={() => {
                      setMode('signup');
                      setError('');
                    }}
                  >
                    {t('auth.signup')}
                  </Button>
                )}
              </div>
            )}
            <CardTitle>
              {mfaToken
                ? t('totp.loginStepTitle')
                : effectiveMode === 'signup'
                  ? t('auth.signup')
                  : t('auth.login')}
            </CardTitle>
            {!mfaToken && !canSignup && <CardDescription>{t('auth.signupDisabled')}</CardDescription>}
            {mfaToken && <CardDescription>{t('totp.loginStepDesc')}</CardDescription>}
          </CardHeader>

          <CardContent>
            <form onSubmit={handleSubmit} className="space-y-4">
              {error && <Alert variant="destructive">{error}</Alert>}

              {mfaToken ? (
                <>
                  <div className="space-y-1.5">
                    <Label>{t('totp.codeOrRecovery')}</Label>
                    <Input
                      required
                      autoFocus
                      value={mfaCode}
                      onChange={(e) => setMfaCode(e.target.value)}
                      placeholder="123456 or ABCD-1234"
                    />
                  </div>
                  <div className="flex gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      className="flex-1"
                      onClick={() => {
                        setMfaToken('');
                        setMfaCode('');
                        setError('');
                      }}
                    >
                      {t('common.cancel')}
                    </Button>
                    <Button type="submit" className="flex-1" disabled={submitting}>
                      <ShieldCheck className="h-4 w-4" />
                      {submitting ? t('common.loading') : t('totp.verifyLogin')}
                    </Button>
                  </div>
                </>
              ) : (
                <>
                  <div className="space-y-1.5">
                    <Label>{t('common.email')}</Label>
                    <Input
                      type="email"
                      required
                      readOnly={Boolean(invitePreview?.invited_email)}
                      value={email}
                      onChange={(e) => setEmail(e.target.value)}
                      placeholder="you@example.com"
                    />
                    {effectiveMode === 'signup' &&
                      initialized &&
                      status?.domain_restriction_enabled &&
                      (status.allowed_email_domains?.length ?? 0) > 0 && (
                        <p className="text-xs text-muted-foreground">
                          {t('auth.allowedDomainsHint', {
                            domains: status.allowed_email_domains!.join(', '),
                          })}
                        </p>
                      )}
                  </div>

                  {effectiveMode === 'signup' && (
                    <div className="space-y-1.5">
                      <Label>{t('auth.displayName')}</Label>
                      <Input
                        value={displayName}
                        onChange={(e) => setDisplayName(e.target.value)}
                        placeholder="Alex"
                      />
                    </div>
                  )}

                  <div className="space-y-1.5">
                    <Label>{t('common.password')}</Label>
                    <Input
                      type="password"
                      required
                      minLength={effectiveMode === 'signup' ? 8 : 1}
                      value={password}
                      onChange={(e) => setPassword(e.target.value)}
                    />
                    {effectiveMode === 'signup' && (
                      <p className="text-xs text-muted-foreground">{t('auth.passwordMin')}</p>
                    )}
                  </div>

                  {effectiveMode === 'signup' && initialized && !hasValidInvite && emailVerifyRequired && (
                    <div className="space-y-1.5 rounded-md border p-3 bg-muted/30">
                      <Label className="text-xs">{t('auth.emailVerifyCodeLabel')}</Label>
                      <div className="flex gap-2">
                        <Input
                          required
                          value={verificationCode}
                          onChange={(e) => setVerificationCode(e.target.value)}
                          placeholder="123456"
                        />
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={!email || sendingCode}
                          onClick={handleSendCode}
                        >
                          <Mail className="h-3.5 w-3.5" />
                          {t('auth.sendCode')}
                        </Button>
                      </div>
                      {codeSent && <p className="text-xs text-emerald-600">{t('auth.codeSentNotice')}</p>}
                    </div>
                  )}

                  {needsSignupLegal && (
                    <div className="space-y-2 rounded-md border p-3 bg-muted/30">
                      <div className="text-xs font-semibold">{t('legal.signupConsentHeader')}</div>
                      {requiredDocs.map((d) => {
                        const tr = pickLegalTranslation(d, i18n.language);
                        return (
                          <div key={d.id} className="flex items-center justify-between gap-2 text-xs">
                            <label className="flex items-center gap-2 cursor-pointer">
                              <input
                                type="checkbox"
                                checked={Boolean(acceptedDocs[d.id])}
                                onChange={(e) =>
                                  setAcceptedDocs((prev) => ({ ...prev, [d.id]: e.target.checked }))
                                }
                              />
                              <span>
                                [{t('legal.required')}] {tr.title} (v{d.version})
                              </span>
                            </label>
                            <button
                              type="button"
                              className="underline text-primary shrink-0"
                              onClick={() => {
                                setViewerSlug(d.slug);
                                setViewerOpen(true);
                              }}
                            >
                              {t('legal.viewDoc')}
                            </button>
                          </div>
                        );
                      })}
                    </div>
                  )}

                  <Button type="submit" className="w-full" disabled={submitting || !allLegalAccepted}>
                    {submitting
                      ? t('common.loading')
                      : effectiveMode === 'signup'
                        ? t('auth.signup')
                        : t('auth.login')}
                  </Button>

                  {initialized && (status?.oidc_enabled || status?.saml_enabled) && (
                    <div className="space-y-2 border-t pt-3">
                      <div className="text-center text-xs text-muted-foreground">{t('auth.ssoDivider')}</div>
                      {status?.oidc_enabled && (
                        <Button
                          type="button"
                          variant="outline"
                          className="w-full"
                          onClick={() => {
                            window.location.href = '/api/auth/sso/oidc/start';
                          }}
                        >
                          <KeyRound className="h-4 w-4" />
                          {t('auth.loginWithOIDC', { provider: status.oidc_provider_name || 'SSO' })}
                        </Button>
                      )}
                      {status?.saml_enabled && (
                        <Button
                          type="button"
                          variant="outline"
                          className="w-full"
                          onClick={() => {
                            window.location.href = '/api/auth/sso/saml/start';
                          }}
                        >
                          <ShieldCheck className="h-4 w-4" />
                          {t('auth.loginWithSAML', { provider: status.saml_provider_name || 'SAML' })}
                        </Button>
                      )}
                    </div>
                  )}
                </>
              )}
            </form>
          </CardContent>
        </Card>

        <Card className="bg-muted/20">
          <CardHeader className="pb-2">
            <CardTitle className="text-sm">{t('auth.startGuideTitle')}</CardTitle>
            <CardDescription className="text-xs">{t('auth.startGuideDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-2 text-xs text-muted-foreground">
            <div className="flex items-start gap-2">
              <span className="font-semibold text-foreground shrink-0">1.</span>
              <span>{t('auth.startGuideStep1')}</span>
            </div>
            <div className="flex items-start gap-2">
              <span className="font-semibold text-foreground shrink-0">2.</span>
              <span>{t('auth.startGuideStep2')}</span>
            </div>
            <div className="flex items-start gap-2">
              <span className="font-semibold text-foreground shrink-0">3.</span>
              <span>{t('auth.startGuideStep3')}</span>
            </div>
          </CardContent>
        </Card>

        {legalEnabled && (
          <div className="text-center">
            <button
              type="button"
              className="text-xs text-muted-foreground hover:text-foreground underline"
              onClick={() => {
                setViewerSlug(undefined);
                setViewerOpen(true);
              }}
            >
              {t('legal.footerLink')}
            </button>
          </div>
        )}
      </div>

      <LegalViewerModal open={viewerOpen} onOpenChange={setViewerOpen} initialSlug={viewerSlug} />
    </div>
  );
}
