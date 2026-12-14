import React, { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Check, Copy, Mail, ShieldCheck, KeyRound, Globe, FileCheck } from 'lucide-react';
import { api, APIError, type SystemSettings } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';

type AuthSectionTab = 'general' | 'totp' | 'smtp' | 'oidc' | 'saml';

export function AuthSecurityPage() {
  const { t } = useTranslation();
  const { refreshProfile } = useAuth();
  const [tab, setTab] = useState<AuthSectionTab>('general');
  const [settings, setSettings] = useState<SystemSettings | null>(null);
  const [domainsText, setDomainsText] = useState('');
  const [smtpPassword, setSmtpPassword] = useState('');
  const [oidcClientSecret, setOidcClientSecret] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [savedNotice, setSavedNotice] = useState('');
  const [copiedKey, setCopiedKey] = useState('');

  // Live tests
  const [testEmail, setTestEmail] = useState('');
  const [smtpTestResult, setSmtpTestResult] = useState<{ ok: boolean; msg: string } | null>(null);
  const [smtpTesting, setSmtpTesting] = useState(false);

  const [oidcTestResult, setOidcTestResult] = useState<{ ok: boolean; msg: string } | null>(null);
  const [oidcTesting, setOidcTesting] = useState(false);

  const [samlTestResult, setSamlTestResult] = useState<{ ok: boolean; msg: string } | null>(null);
  const [samlTesting, setSamlTesting] = useState(false);

  useEffect(() => {
    api
      .adminSettings()
      .then((cfg) => {
        setSettings(cfg);
        setDomainsText((cfg.allowed_email_domains || []).join('\n'));
      })
      .catch((err) => setError(err instanceof APIError ? err.message : 'Failed to load settings'));
  }, []);

  if (!settings) {
    return <div className="text-sm text-muted-foreground">{t('common.loading')}</div>;
  }

  const origin = typeof window !== 'undefined' ? window.location.origin : '';
  const defaultOIDCRedirect = `${origin}/api/auth/sso/oidc/callback`;
  const spMetadataURL = `${origin}/api/auth/sso/saml/metadata`;
  const spAcsURL = `${origin}/api/auth/sso/saml/acs`;

  const copyText = (key: string, val: string) => {
    navigator.clipboard?.writeText(val).catch(() => {});
    setCopiedKey(key);
    setTimeout(() => setCopiedKey(''), 1500);
  };

  const parseDomains = (raw: string): string[] =>
    raw
      .split(/[\n,;\s]+/)
      .map((s) => s.trim().replace(/^@/, '').toLowerCase())
      .filter(Boolean);

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setError('');
    setSavedNotice('');
    try {
      const payload: Record<string, unknown> = {
        self_signup_enabled: settings.self_signup_enabled,
        byok_enabled: settings.byok_enabled,
        domain_restriction_enabled: settings.domain_restriction_enabled,
        allowed_email_domains: parseDomains(domainsText),
        email_verification_required: settings.email_verification_required,
        totp_enabled: settings.totp_enabled,
        totp_admin_policy: settings.totp_admin_policy,
        totp_user_policy: settings.totp_user_policy,
        smtp_enabled: settings.smtp_enabled,
        smtp_config: settings.smtp_config,
        oidc_enabled: settings.oidc_enabled,
        oidc_config: settings.oidc_config,
        saml_enabled: settings.saml_enabled,
        saml_config: settings.saml_config,
      };
      if (smtpPassword.trim() !== '') {
        payload.smtp_password = smtpPassword;
      }
      if (oidcClientSecret.trim() !== '') {
        payload.oidc_client_secret = oidcClientSecret;
      }
      const updated = await api.updateAuthConfig(payload);
      setSettings(updated);
      setDomainsText((updated.allowed_email_domains || []).join('\n'));
      setSmtpPassword('');
      setOidcClientSecret('');
      setSavedNotice(t('settings.savedNotice'));
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Save failed');
    } finally {
      setSaving(false);
    }
  };

  const runSMTPTest = async () => {
    if (!testEmail.trim()) return;
    setSmtpTesting(true);
    setSmtpTestResult(null);
    try {
      const res = await api.testSMTP({
        to_email: testEmail.trim(),
        smtp_config: settings.smtp_config,
        smtp_password: smtpPassword.trim() || undefined,
      });
      setSmtpTestResult({
        ok: true,
        msg: t('authSecurity.smtpTestSuccess', { email: res.to_email || testEmail.trim() }),
      });
    } catch (err) {
      setSmtpTestResult({
        ok: false,
        msg: err instanceof APIError ? err.message : 'SMTP test failed',
      });
    } finally {
      setSmtpTesting(false);
    }
  };

  const runOIDCTest = async () => {
    setOidcTesting(true);
    setOidcTestResult(null);
    try {
      const res = await api.testOIDC({ oidc_config: settings.oidc_config });
      setOidcTestResult({
        ok: true,
        msg: t('authSecurity.oidcTestSuccess', { count: res.jwks_count ?? 0 }),
      });
    } catch (err) {
      setOidcTestResult({
        ok: false,
        msg: err instanceof APIError ? err.message : 'OIDC discovery test failed',
      });
    } finally {
      setOidcTesting(false);
    }
  };

  const runSAMLTest = async () => {
    setSamlTesting(true);
    setSamlTestResult(null);
    try {
      const res = await api.testSAML({ saml_config: settings.saml_config });
      if (res.valid) {
        setSamlTestResult({
          ok: true,
          msg: `${res.idp_entity_id} · ${res.cert_subject} (${res.cert_not_after})`,
        });
      } else {
        setSamlTestResult({ ok: false, msg: res.error || 'Invalid SAML configuration' });
      }
    } catch (err) {
      setSamlTestResult({
        ok: false,
        msg: err instanceof APIError ? err.message : 'SAML validation failed',
      });
    } finally {
      setSamlTesting(false);
    }
  };

  const tabs: Array<{ id: AuthSectionTab; label: string; icon: React.ComponentType<{ className?: string }>; activeBadge?: boolean }> = [
    { id: 'general', label: t('authSecurity.tabGeneral'), icon: KeyRound },
    { id: 'totp', label: t('authSecurity.tabTOTP'), icon: ShieldCheck, activeBadge: settings.totp_enabled },
    { id: 'smtp', label: t('authSecurity.tabSMTP'), icon: Mail, activeBadge: settings.smtp_enabled },
    { id: 'oidc', label: t('authSecurity.tabOIDC'), icon: Globe, activeBadge: settings.oidc_enabled },
    { id: 'saml', label: t('authSecurity.tabSAML'), icon: FileCheck, activeBadge: settings.saml_enabled },
  ];

  return (
    <div className="space-y-6 max-w-4xl">
      <div>
        <h1 className="text-2xl font-bold">{t('authSecurity.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('authSecurity.subtitle')}</p>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}
      {savedNotice && <Alert variant="success">{savedNotice}</Alert>}

      <div className="flex flex-wrap gap-2">
        {tabs.map((item) => {
          const Icon = item.icon;
          return (
            <Button
              key={item.id}
              type="button"
              size="sm"
              variant={tab === item.id ? 'default' : 'outline'}
              onClick={() => setTab(item.id)}
            >
              <Icon className="h-3.5 w-3.5" />
              {item.label}
              {item.activeBadge && (
                <Badge variant={tab === item.id ? 'secondary' : 'success'} className="ml-1 text-[10px]">
                  ON
                </Badge>
              )}
            </Button>
          );
        })}
      </div>

      <form onSubmit={handleSave} className="space-y-5">
        {tab === 'general' && (
          <Card>
            <CardHeader>
              <CardTitle>{t('authSecurity.generalTitle')}</CardTitle>
              <CardDescription>{t('authSecurity.generalDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex items-center justify-between gap-4 border rounded-md p-3">
                <div>
                  <Label>{t('settings.selfSignup')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.selfSignupInviteNote')}</div>
                </div>
                <Switch
                  checked={settings.self_signup_enabled}
                  onCheckedChange={(v) => setSettings({ ...settings, self_signup_enabled: v })}
                />
              </div>

              <div className="border rounded-md p-3 space-y-3">
                <div className="flex items-center justify-between gap-4">
                  <div>
                    <Label>{t('authSecurity.domainRestriction')}</Label>
                    <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.domainRestrictionDesc')}</div>
                  </div>
                  <Switch
                    checked={settings.domain_restriction_enabled}
                    onCheckedChange={(v) => setSettings({ ...settings, domain_restriction_enabled: v })}
                  />
                </div>
                {settings.domain_restriction_enabled && (
                  <div className="space-y-1.5">
                    <Label>{t('authSecurity.allowedDomainsLabel')}</Label>
                    <textarea
                      className="w-full min-h-[84px] rounded-md border border-input bg-background px-3 py-2 text-xs font-mono"
                      value={domainsText}
                      onChange={(e) => setDomainsText(e.target.value)}
                      placeholder={'company.com\npartner.org'}
                    />
                    <div className="text-xs text-muted-foreground">{t('authSecurity.allowedDomainsHelp')}</div>
                  </div>
                )}
              </div>

              <div className="border rounded-md p-3 space-y-2">
                <div className="flex items-center justify-between gap-4">
                  <div>
                    <Label>{t('authSecurity.emailVerification')}</Label>
                    <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.emailVerificationDesc')}</div>
                  </div>
                  <Switch
                    disabled={!settings.smtp_enabled}
                    checked={settings.email_verification_required}
                    onCheckedChange={(v) => setSettings({ ...settings, email_verification_required: v })}
                  />
                </div>
                {!settings.smtp_enabled && (
                  <Alert variant="warning">{t('authSecurity.emailVerificationRequiresSMTP')}</Alert>
                )}
              </div>

              <div className="flex items-center justify-between gap-4 border rounded-md p-3">
                <div>
                  <Label>{t('authSecurity.byokEnabled')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.byokEnabledDesc')}</div>
                </div>
                <Switch
                  checked={settings.byok_enabled}
                  onCheckedChange={(v) => setSettings({ ...settings, byok_enabled: v })}
                />
              </div>
            </CardContent>
          </Card>
        )}

        {tab === 'totp' && (
          <Card>
            <CardHeader>
              <CardTitle>{t('authSecurity.totpTitle')}</CardTitle>
              <CardDescription>{t('authSecurity.totpDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex items-center justify-between gap-4 border rounded-md p-3">
                <div>
                  <Label>{t('authSecurity.totpEnabled')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.totpEnabledDesc')}</div>
                </div>
                <Switch
                  checked={settings.totp_enabled}
                  onCheckedChange={(v) => setSettings({ ...settings, totp_enabled: v })}
                />
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div className="space-y-1.5">
                  <Label>{t('authSecurity.totpAdminPolicy')}</Label>
                  <Select
                    disabled={!settings.totp_enabled}
                    value={settings.totp_admin_policy}
                    onChange={(e) =>
                      setSettings({ ...settings, totp_admin_policy: e.target.value as 'optional' | 'required' })
                    }
                  >
                    <option value="optional">{t('authSecurity.policyOptional')}</option>
                    <option value="required">{t('authSecurity.policyRequired')}</option>
                  </Select>
                </div>
                <div className="space-y-1.5">
                  <Label>{t('authSecurity.totpUserPolicy')}</Label>
                  <Select
                    disabled={!settings.totp_enabled}
                    value={settings.totp_user_policy}
                    onChange={(e) =>
                      setSettings({ ...settings, totp_user_policy: e.target.value as 'optional' | 'required' })
                    }
                  >
                    <option value="optional">{t('authSecurity.policyOptional')}</option>
                    <option value="required">{t('authSecurity.policyRequired')}</option>
                  </Select>
                </div>
              </div>

              <Alert>
                <div className="text-xs space-y-1">
                  <div className="font-medium">{t('authSecurity.cliRecoveryTitle')}</div>
                  <div className="font-mono">./ai-routing-server reset-2fa user@example.com</div>
                  <div className="font-mono">./ai-routing-server recover-admin admin@example.com</div>
                </div>
              </Alert>
            </CardContent>
          </Card>
        )}

        {tab === 'smtp' && (
          <Card>
            <CardHeader>
              <CardTitle>{t('authSecurity.smtpTitle')}</CardTitle>
              <CardDescription>{t('authSecurity.smtpDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex items-center justify-between gap-4 border rounded-md p-3">
                <div>
                  <Label>{t('authSecurity.smtpEnabled')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.smtpEnabledDesc')}</div>
                </div>
                <Switch
                  checked={settings.smtp_enabled}
                  onCheckedChange={(v) =>
                    setSettings({
                      ...settings,
                      smtp_enabled: v,
                      email_verification_required: v ? settings.email_verification_required : false,
                    })
                  }
                />
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                <div className="sm:col-span-2 space-y-1.5">
                  <Label>SMTP Host</Label>
                  <Input
                    value={settings.smtp_config.host}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        smtp_config: { ...settings.smtp_config, host: e.target.value },
                      })
                    }
                    placeholder="smtp.gmail.com"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>Port</Label>
                  <Input
                    type="number"
                    value={settings.smtp_config.port}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        smtp_config: { ...settings.smtp_config, port: Number(e.target.value) || 587 },
                      })
                    }
                  />
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                <div className="space-y-1.5">
                  <Label>TLS Mode</Label>
                  <Select
                    value={settings.smtp_config.tls_mode}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        smtp_config: {
                          ...settings.smtp_config,
                          tls_mode: e.target.value as 'starttls' | 'implicit_tls' | 'none',
                        },
                      })
                    }
                  >
                    <option value="starttls">STARTTLS (587)</option>
                    <option value="implicit_tls">Implicit TLS (465)</option>
                    <option value="none">None (Plain)</option>
                  </Select>
                </div>
                <div className="space-y-1.5">
                  <Label>Username</Label>
                  <Input
                    value={settings.smtp_config.username}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        smtp_config: { ...settings.smtp_config, username: e.target.value },
                      })
                    }
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>
                    Password{' '}
                    {settings.smtp_has_password && (
                      <Badge variant="outline" className="ml-1 text-[10px]">
                        {t('authSecurity.secretStored')}
                      </Badge>
                    )}
                  </Label>
                  <Input
                    type="password"
                    value={smtpPassword}
                    onChange={(e) => setSmtpPassword(e.target.value)}
                    placeholder={settings.smtp_has_password ? '••••••••' : ''}
                  />
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div className="space-y-1.5">
                  <Label>{t('authSecurity.smtpFromAddress')}</Label>
                  <Input
                    value={settings.smtp_config.from_address}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        smtp_config: { ...settings.smtp_config, from_address: e.target.value },
                      })
                    }
                    placeholder="noreply@company.com"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>{t('authSecurity.smtpFromName')}</Label>
                  <Input
                    value={settings.smtp_config.from_name}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        smtp_config: { ...settings.smtp_config, from_name: e.target.value },
                      })
                    }
                    placeholder="AI-Routing-server"
                  />
                </div>
              </div>

              <div className="border-t pt-4 space-y-2">
                <Label>{t('authSecurity.smtpTestTitle')}</Label>
                <div className="flex flex-wrap gap-2">
                  <Input
                    className="flex-1 min-w-[220px]"
                    type="email"
                    placeholder="admin@company.com"
                    value={testEmail}
                    onChange={(e) => setTestEmail(e.target.value)}
                  />
                  <Button type="button" variant="outline" disabled={smtpTesting || !testEmail.trim()} onClick={runSMTPTest}>
                    {smtpTesting ? t('common.loading') : t('authSecurity.smtpTestButton')}
                  </Button>
                </div>
                {smtpTestResult && (
                  <Alert variant={smtpTestResult.ok ? 'success' : 'destructive'}>{smtpTestResult.msg}</Alert>
                )}
              </div>
            </CardContent>
          </Card>
        )}

        {tab === 'oidc' && (
          <Card>
            <CardHeader>
              <CardTitle>{t('authSecurity.oidcTitle')}</CardTitle>
              <CardDescription>{t('authSecurity.oidcDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex items-center justify-between gap-4 border rounded-md p-3">
                <div>
                  <Label>{t('authSecurity.oidcEnabled')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.oidcEnabledDesc')}</div>
                </div>
                <Switch
                  checked={settings.oidc_enabled}
                  onCheckedChange={(v) => setSettings({ ...settings, oidc_enabled: v })}
                />
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div className="space-y-1.5">
                  <Label>{t('authSecurity.providerDisplayName')}</Label>
                  <Input
                    value={settings.oidc_config.provider_name}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        oidc_config: { ...settings.oidc_config, provider_name: e.target.value },
                      })
                    }
                    placeholder="Google Workspace / Okta / Keycloak"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>Issuer URL</Label>
                  <Input
                    value={settings.oidc_config.issuer_url}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        oidc_config: { ...settings.oidc_config, issuer_url: e.target.value },
                      })
                    }
                    placeholder="https://accounts.google.com"
                  />
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div className="space-y-1.5">
                  <Label>Client ID</Label>
                  <Input
                    value={settings.oidc_config.client_id}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        oidc_config: { ...settings.oidc_config, client_id: e.target.value },
                      })
                    }
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>
                    Client Secret{' '}
                    {settings.oidc_has_client_secret && (
                      <Badge variant="outline" className="ml-1 text-[10px]">
                        {t('authSecurity.secretStored')}
                      </Badge>
                    )}
                  </Label>
                  <Input
                    type="password"
                    value={oidcClientSecret}
                    onChange={(e) => setOidcClientSecret(e.target.value)}
                    placeholder={settings.oidc_has_client_secret ? '••••••••' : ''}
                  />
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div className="space-y-1.5">
                  <Label>Scopes</Label>
                  <Input
                    value={settings.oidc_config.scopes}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        oidc_config: { ...settings.oidc_config, scopes: e.target.value },
                      })
                    }
                    placeholder="openid email profile"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>Redirect URL (Callback)</Label>
                  <div className="flex gap-1.5">
                    <Input
                      value={settings.oidc_config.redirect_url}
                      onChange={(e) =>
                        setSettings({
                          ...settings,
                          oidc_config: { ...settings.oidc_config, redirect_url: e.target.value },
                        })
                      }
                      placeholder={defaultOIDCRedirect}
                    />
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => copyText('oidc-cb', settings.oidc_config.redirect_url || defaultOIDCRedirect)}
                    >
                      {copiedKey === 'oidc-cb' ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                    </Button>
                  </div>
                </div>
              </div>

              <div className="flex items-center justify-between gap-4 border rounded-md p-3">
                <div>
                  <Label>{t('authSecurity.autoCreateUsers')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.autoCreateUsersDesc')}</div>
                </div>
                <Switch
                  checked={settings.oidc_config.auto_create_users}
                  onCheckedChange={(v) =>
                    setSettings({
                      ...settings,
                      oidc_config: { ...settings.oidc_config, auto_create_users: v },
                    })
                  }
                />
              </div>

              <details className="border rounded-md p-3">
                <summary className="text-xs font-medium cursor-pointer text-muted-foreground">
                  {t('authSecurity.oidcManualOverrides')}
                </summary>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 mt-3">
                  <div className="space-y-1">
                    <Label className="text-xs">Authorization Endpoint</Label>
                    <Input
                      value={settings.oidc_config.authorization_endpoint}
                      onChange={(e) =>
                        setSettings({
                          ...settings,
                          oidc_config: { ...settings.oidc_config, authorization_endpoint: e.target.value },
                        })
                      }
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">Token Endpoint</Label>
                    <Input
                      value={settings.oidc_config.token_endpoint}
                      onChange={(e) =>
                        setSettings({
                          ...settings,
                          oidc_config: { ...settings.oidc_config, token_endpoint: e.target.value },
                        })
                      }
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">UserInfo Endpoint</Label>
                    <Input
                      value={settings.oidc_config.userinfo_endpoint}
                      onChange={(e) =>
                        setSettings({
                          ...settings,
                          oidc_config: { ...settings.oidc_config, userinfo_endpoint: e.target.value },
                        })
                      }
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">JWKS URI</Label>
                    <Input
                      value={settings.oidc_config.jwks_uri}
                      onChange={(e) =>
                        setSettings({
                          ...settings,
                          oidc_config: { ...settings.oidc_config, jwks_uri: e.target.value },
                        })
                      }
                    />
                  </div>
                </div>
              </details>

              <div className="border-t pt-4 space-y-2">
                <Button type="button" variant="outline" disabled={oidcTesting} onClick={runOIDCTest}>
                  {oidcTesting ? t('common.loading') : t('authSecurity.oidcTestButton')}
                </Button>
                {oidcTestResult && (
                  <Alert variant={oidcTestResult.ok ? 'success' : 'destructive'}>{oidcTestResult.msg}</Alert>
                )}
              </div>
            </CardContent>
          </Card>
        )}

        {tab === 'saml' && (
          <Card>
            <CardHeader>
              <CardTitle>{t('authSecurity.samlTitle')}</CardTitle>
              <CardDescription>{t('authSecurity.samlDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex items-center justify-between gap-4 border rounded-md p-3">
                <div>
                  <Label>{t('authSecurity.samlEnabled')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.samlEnabledDesc')}</div>
                </div>
                <Switch
                  checked={settings.saml_enabled}
                  onCheckedChange={(v) => setSettings({ ...settings, saml_enabled: v })}
                />
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 bg-muted/40 rounded-md p-3">
                <div className="space-y-1">
                  <Label className="text-xs">SP Metadata URL</Label>
                  <div className="flex gap-1.5">
                    <Input readOnly className="font-mono text-xs" value={spMetadataURL} />
                    <Button type="button" variant="outline" size="sm" onClick={() => copyText('sp-meta', spMetadataURL)}>
                      {copiedKey === 'sp-meta' ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                    </Button>
                  </div>
                </div>
                <div className="space-y-1">
                  <Label className="text-xs">ACS URL (HTTP-POST)</Label>
                  <div className="flex gap-1.5">
                    <Input readOnly className="font-mono text-xs" value={spAcsURL} />
                    <Button type="button" variant="outline" size="sm" onClick={() => copyText('sp-acs', spAcsURL)}>
                      {copiedKey === 'sp-acs' ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                    </Button>
                  </div>
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                <div className="space-y-1.5">
                  <Label>{t('authSecurity.providerDisplayName')}</Label>
                  <Input
                    value={settings.saml_config.provider_name}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        saml_config: { ...settings.saml_config, provider_name: e.target.value },
                      })
                    }
                    placeholder="Entra ID / Okta SAML"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>SP Entity ID</Label>
                  <Input
                    value={settings.saml_config.sp_entity_id}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        saml_config: { ...settings.saml_config, sp_entity_id: e.target.value },
                      })
                    }
                    placeholder={spMetadataURL}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>ACS URL Override</Label>
                  <Input
                    value={settings.saml_config.acs_url}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        saml_config: { ...settings.saml_config, acs_url: e.target.value },
                      })
                    }
                    placeholder={spAcsURL}
                  />
                </div>
              </div>

              <div className="space-y-1.5">
                <Label>IdP Metadata XML</Label>
                <textarea
                  className="w-full min-h-[100px] rounded-md border border-input bg-background px-3 py-2 text-xs font-mono"
                  value={settings.saml_config.idp_metadata_xml}
                  onChange={(e) =>
                    setSettings({
                      ...settings,
                      saml_config: { ...settings.saml_config, idp_metadata_xml: e.target.value },
                    })
                  }
                  placeholder="<EntityDescriptor ...>"
                />
                <div className="text-xs text-muted-foreground">{t('authSecurity.samlMetadataHint')}</div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div className="space-y-1.5">
                  <Label>IdP Entity ID</Label>
                  <Input
                    value={settings.saml_config.idp_entity_id}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        saml_config: { ...settings.saml_config, idp_entity_id: e.target.value },
                      })
                    }
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>IdP SSO URL (Redirect)</Label>
                  <Input
                    value={settings.saml_config.idp_sso_url}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        saml_config: { ...settings.saml_config, idp_sso_url: e.target.value },
                      })
                    }
                  />
                </div>
              </div>

              <div className="space-y-1.5">
                <Label>IdP X.509 Signing Certificate (PEM)</Label>
                <textarea
                  className="w-full min-h-[96px] rounded-md border border-input bg-background px-3 py-2 text-xs font-mono"
                  value={settings.saml_config.idp_cert_pem}
                  onChange={(e) =>
                    setSettings({
                      ...settings,
                      saml_config: { ...settings.saml_config, idp_cert_pem: e.target.value },
                    })
                  }
                  placeholder="-----BEGIN CERTIFICATE-----"
                />
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div className="space-y-1.5">
                  <Label>Email Attribute Name</Label>
                  <Input
                    value={settings.saml_config.attr_email}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        saml_config: { ...settings.saml_config, attr_email: e.target.value },
                      })
                    }
                    placeholder="email"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>Display Name Attribute</Label>
                  <Input
                    value={settings.saml_config.attr_name}
                    onChange={(e) =>
                      setSettings({
                        ...settings,
                        saml_config: { ...settings.saml_config, attr_name: e.target.value },
                      })
                    }
                    placeholder="name"
                  />
                </div>
              </div>

              <div className="flex items-center justify-between gap-4 border rounded-md p-3">
                <div>
                  <Label>{t('authSecurity.autoCreateUsers')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.autoCreateUsersDesc')}</div>
                </div>
                <Switch
                  checked={settings.saml_config.auto_create_users}
                  onCheckedChange={(v) =>
                    setSettings({
                      ...settings,
                      saml_config: { ...settings.saml_config, auto_create_users: v },
                    })
                  }
                />
              </div>

              <div className="border-t pt-4 space-y-2">
                <Button type="button" variant="outline" disabled={samlTesting} onClick={runSAMLTest}>
                  {samlTesting ? t('common.loading') : t('authSecurity.samlTestButton')}
                </Button>
                {samlTestResult && (
                  <Alert variant={samlTestResult.ok ? 'success' : 'destructive'}>{samlTestResult.msg}</Alert>
                )}
              </div>
            </CardContent>
          </Card>
        )}

        <div className="flex justify-end">
          <Button type="submit" disabled={saving}>
            {saving ? t('common.loading') : t('common.save')}
          </Button>
        </div>
      </form>
    </div>
  );
}
