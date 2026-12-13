import React, { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useAuth } from '@/context/AuthContext';
import { api, APIError } from '@/lib/api';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Button } from '@/components/ui/button';
import { Alert } from '@/components/ui/alert';

export function AuthPage() {
  const { t, i18n } = useTranslation();
  const { status, refreshProfile, refreshStatus } = useAuth();
  const initialized = status?.initialized ?? true;
  const selfSignupEnabled = status?.self_signup_enabled ?? true;

  const [mode, setMode] = useState<'login' | 'signup'>(initialized ? 'login' : 'signup');
  const [email, setEmail] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const effectiveMode = !initialized ? 'signup' : mode;
  const canSignup = !initialized || selfSignupEnabled;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setSubmitting(true);
    try {
      if (effectiveMode === 'signup') {
        await api.signup({ email, display_name: displayName, password });
      } else {
        await api.login({ email, password });
      }
      await Promise.all([refreshStatus(), refreshProfile()]);
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Request failed');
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

        <Card>
          <CardHeader>
            <div className="flex gap-2 mb-2">
              {initialized && (
                <Button
                  type="button"
                  variant={effectiveMode === 'login' ? 'default' : 'outline'}
                  size="sm"
                  onClick={() => {
                    setMode('login');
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
            <CardTitle>{effectiveMode === 'signup' ? t('auth.signup') : t('auth.login')}</CardTitle>
            {!canSignup && <CardDescription>{t('auth.signupDisabled')}</CardDescription>}
          </CardHeader>

          <CardContent>
            <form onSubmit={handleSubmit} className="space-y-4">
              {error && <Alert variant="destructive">{error}</Alert>}

              <div className="space-y-1.5">
                <Label>{t('common.email')}</Label>
                <Input
                  type="email"
                  required
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  placeholder="you@example.com"
                />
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

              <Button type="submit" className="w-full" disabled={submitting}>
                {submitting ? t('common.loading') : effectiveMode === 'signup' ? t('auth.signup') : t('auth.login')}
              </Button>
            </form>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
