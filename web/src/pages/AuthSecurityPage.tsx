import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Check, Copy, FileCheck, Globe, KeyRound, Network, ShieldCheck } from 'lucide-react';
import { api, APIError, type PolicyGroup, type SystemSettings } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Badge } from '@/components/ui/badge';
import { Alert } from '@/components/ui/alert';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { UnsavedChangesDialog } from '@/components/UnsavedChangesDialog';
import { formatCost } from '@/lib/currency';
import { formatTokens } from '@/lib/utils';

type AuthSectionTab = 'signup' | 'totp' | 'oidc' | 'saml' | 'network';

const VALID_TABS: AuthSectionTab[] = ['signup', 'totp', 'oidc', 'saml', 'network'];

function parseTab(raw: string | null): AuthSectionTab {
  if (raw && (VALID_TABS as string[]).includes(raw)) {
    return raw as AuthSectionTab;
  }
  return 'signup';
}

function parseList(raw: string, stripAt = false): string[] {
  return raw
    .split(/[\n,;\s]+/)
    .map((s) => {
      let v = s.trim();
      if (stripAt) v = v.replace(/^@/, '').toLowerCase();
      return v;
    })
    .filter(Boolean);
}

function sameStringList(a: string[] | undefined, b: string[] | undefined): boolean {
  const aa = a || [];
  const bb = b || [];
  if (aa.length !== bb.length) return false;
  return aa.every((v, i) => v === bb[i]);
}

export function AuthSecurityPage() {
  const { t } = useTranslation();
  const { display, refreshProfile } = useAuth();
  const [searchParams, setSearchParams] = useSearchParams();
  const [tab, setTab] = useState<AuthSectionTab>(() => parseTab(searchParams.get('tab')));
  const [pendingTab, setPendingTab] = useState<AuthSectionTab | null>(null);

  const [savedSettings, setSavedSettings] = useState<SystemSettings | null>(null);
  const [draft, setDraft] = useState<SystemSettings | null>(null);
  const [defaultUserGroup, setDefaultUserGroup] = useState<PolicyGroup | null>(null);
  const [domainsText, setDomainsText] = useState('');
  const [cidrsText, setCidrsText] = useState('');
  const [oidcClientSecret, setOidcClientSecret] = useState('');

  const [saving, setSaving] = useState(false);
  const [loadingSettings, setLoadingSettings] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [error, setError] = useState('');
  const [savedNotice, setSavedNotice] = useState('');
  const [copiedKey, setCopiedKey] = useState('');

  const [oidcTestResult, setOidcTestResult] = useState<{ ok: boolean; msg: string } | null>(null);
  const [oidcTesting, setOidcTesting] = useState(false);

  const [samlTestResult, setSamlTestResult] = useState<{ ok: boolean; msg: string } | null>(null);
  const [samlTesting, setSamlTesting] = useState(false);

  const loadSettings = useCallback(async () => {
    setLoadingSettings(true);
    setLoadError('');
    try {
      const cfg = await api.adminSettings();
      setSavedSettings(cfg);
      setDraft(cfg);
      setDomainsText((cfg.allowed_email_domains || []).join('\n'));
      setCidrsText((cfg.admin_allowed_cidrs || []).join('\n'));
    } catch (err) {
      setLoadError(err instanceof APIError ? err.message : 'Failed to load settings');
    } finally {
      setLoadingSettings(false);
    }
  }, []);

  useEffect(() => {
    void loadSettings();
  }, [loadSettings]);

  useEffect(() => {
    api
      .adminPolicyGroups()
      .then((res) => {
        const groups = res.policy_groups || [];
        setDefaultUserGroup(groups.find((g) => g.is_default_group) || groups.find((g) => g.slug === 'user') || null);
      })
      .catch(() => setDefaultUserGroup(null));
  }, []);

  const dirtyByTab = useMemo<Record<AuthSectionTab, boolean>>(() => {
    if (!savedSettings || !draft) {
      return { signup: false, totp: false, oidc: false, saml: false, network: false };
    }
    const signupDirty =
      draft.self_signup_enabled !== savedSettings.self_signup_enabled ||
      draft.domain_restriction_enabled !== savedSettings.domain_restriction_enabled ||
      draft.email_verification_required !== savedSettings.email_verification_required ||
      !sameStringList(parseList(domainsText, true), savedSettings.allowed_email_domains);

    const totpDirty =
      draft.totp_enabled !== savedSettings.totp_enabled ||
      draft.totp_admin_policy !== savedSettings.totp_admin_policy ||
      draft.totp_user_policy !== savedSettings.totp_user_policy;

    const oidcDirty =
      draft.oidc_enabled !== savedSettings.oidc_enabled ||
      oidcClientSecret.trim() !== '' ||
      JSON.stringify(draft.oidc_config) !== JSON.stringify(savedSettings.oidc_config);

    const samlDirty =
      draft.saml_enabled !== savedSettings.saml_enabled ||
      JSON.stringify(draft.saml_config) !== JSON.stringify(savedSettings.saml_config);

    const networkDirty =
      draft.admin_network_mode !== savedSettings.admin_network_mode ||
      draft.admin_separate_addr !== savedSettings.admin_separate_addr ||
      !sameStringList(parseList(cidrsText), savedSettings.admin_allowed_cidrs);

    return {
      signup: signupDirty,
      totp: totpDirty,
      oidc: oidcDirty,
      saml: samlDirty,
      network: networkDirty,
    };
  }, [savedSettings, draft, domainsText, cidrsText, oidcClientSecret]);

  const anyDirty = Object.values(dirtyByTab).some(Boolean);
  const currentTabDirty = dirtyByTab[tab];

  const queryTabParam = searchParams.get('tab');
  useEffect(() => {
    const nextFromQuery = parseTab(queryTabParam);
    if (nextFromQuery === tab) return;
    if (currentTabDirty) {
      setPendingTab(nextFromQuery);
    } else {
      setTab(nextFromQuery);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [queryTabParam]);

  if (!draft || !savedSettings) {
    if (loadError) {
      return (
        <div className="space-y-4">
          <div>
            <h1 className="text-2xl font-bold">{t('nav.authSecurity')}</h1>
          </div>
          <Alert variant="destructive">{loadError}</Alert>
          <Button variant="outline" onClick={() => void loadSettings()} disabled={loadingSettings}>
            {loadingSettings ? t('common.loading') : t('common.retry')}
          </Button>
        </div>
      );
    }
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

  const resetTabDraft = (target: AuthSectionTab) => {
    setError('');
    setSavedNotice('');
    if (target === 'signup') {
      setDraft((prev) =>
        prev
          ? {
              ...prev,
              self_signup_enabled: savedSettings.self_signup_enabled,
              domain_restriction_enabled: savedSettings.domain_restriction_enabled,
              allowed_email_domains: savedSettings.allowed_email_domains,
              email_verification_required: savedSettings.email_verification_required,
            }
          : prev,
      );
      setDomainsText((savedSettings.allowed_email_domains || []).join('\n'));
    } else if (target === 'totp') {
      setDraft((prev) =>
        prev
          ? {
              ...prev,
              totp_enabled: savedSettings.totp_enabled,
              totp_admin_policy: savedSettings.totp_admin_policy,
              totp_user_policy: savedSettings.totp_user_policy,
            }
          : prev,
      );
    } else if (target === 'oidc') {
      setDraft((prev) =>
        prev
          ? {
              ...prev,
              oidc_enabled: savedSettings.oidc_enabled,
              oidc_config: savedSettings.oidc_config,
            }
          : prev,
      );
      setOidcClientSecret('');
      setOidcTestResult(null);
    } else if (target === 'saml') {
      setDraft((prev) =>
        prev
          ? {
              ...prev,
              saml_enabled: savedSettings.saml_enabled,
              saml_config: savedSettings.saml_config,
            }
          : prev,
      );
      setSamlTestResult(null);
    } else if (target === 'network') {
      setDraft((prev) =>
        prev
          ? {
              ...prev,
              admin_network_mode: savedSettings.admin_network_mode,
              admin_separate_addr: savedSettings.admin_separate_addr,
              admin_allowed_cidrs: savedSettings.admin_allowed_cidrs,
            }
          : prev,
      );
      setCidrsText((savedSettings.admin_allowed_cidrs || []).join('\n'));
    }
  };

  const applyTab = (nextTab: AuthSectionTab) => {
    setTab(nextTab);
    setSearchParams(nextTab === 'signup' ? {} : { tab: nextTab }, { replace: true });
  };

  const requestTabChange = (nextTab: AuthSectionTab) => {
    if (nextTab === tab) return;
    setError('');
    setSavedNotice('');
    if (currentTabDirty) {
      setPendingTab(nextTab);
      return;
    }
    applyTab(nextTab);
  };

  const cancelPendingTab = () => {
    setPendingTab(null);
    if (parseTab(searchParams.get('tab')) !== tab) {
      setSearchParams(tab === 'signup' ? {} : { tab }, { replace: true });
    }
  };

  const confirmDiscardAndSwitch = () => {
    if (!pendingTab) return;
    resetTabDraft(tab);
    applyTab(pendingTab);
    setPendingTab(null);
  };

  const handleSaveCurrentTab = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!currentTabDirty) return;
    setSaving(true);
    setError('');
    setSavedNotice('');
    try {
      let updated: SystemSettings;
      if (tab === 'signup') {
        updated = await api.updateAuthConfig({
          self_signup_enabled: draft.self_signup_enabled,
          domain_restriction_enabled: draft.domain_restriction_enabled,
          allowed_email_domains: parseList(domainsText, true),
          email_verification_required: draft.email_verification_required,
        });
        setDomainsText((updated.allowed_email_domains || []).join('\n'));
      } else if (tab === 'totp') {
        updated = await api.updateAuthConfig({
          totp_enabled: draft.totp_enabled,
          totp_admin_policy: draft.totp_admin_policy,
          totp_user_policy: draft.totp_user_policy,
        });
      } else if (tab === 'oidc') {
        const payload: Record<string, unknown> = {
          oidc_enabled: draft.oidc_enabled,
          oidc_config: draft.oidc_config,
        };
        if (oidcClientSecret.trim() !== '') {
          payload.oidc_client_secret = oidcClientSecret;
        }
        updated = await api.updateAuthConfig(payload);
        setOidcClientSecret('');
      } else if (tab === 'saml') {
        updated = await api.updateAuthConfig({
          saml_enabled: draft.saml_enabled,
          saml_config: draft.saml_config,
        });
      } else {
        updated = await api.updateAdminSettings({
          admin_network_mode: draft.admin_network_mode,
          admin_separate_addr: draft.admin_separate_addr,
          admin_allowed_cidrs: parseList(cidrsText),
        });
        setCidrsText((updated.admin_allowed_cidrs || []).join('\n'));
      }
      setSavedSettings(updated);
      setDraft(updated);
      setSavedNotice(t('authSecurity.tabSavedNotice'));
      await refreshProfile();
    } catch (err) {
      setError(err instanceof APIError ? err.message : 'Save failed');
    } finally {
      setSaving(false);
    }
  };

  const runOIDCTest = async () => {
    setOidcTesting(true);
    setOidcTestResult(null);
    try {
      const res = await api.testOIDC({ oidc_config: draft.oidc_config });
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
      const res = await api.testSAML({ saml_config: draft.saml_config });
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

  const hasManualSamlOnly =
    !draft.saml_config.idp_metadata_xml.trim() &&
    Boolean(draft.saml_config.idp_sso_url.trim() || draft.saml_config.idp_cert_pem.trim());

  const tabs: Array<{
    id: AuthSectionTab;
    label: string;
    icon: React.ComponentType<{ className?: string }>;
    activeBadge?: boolean;
  }> = [
    { id: 'signup', label: t('authSecurity.tabSignup'), icon: KeyRound },
    { id: 'totp', label: t('authSecurity.tabTOTP'), icon: ShieldCheck, activeBadge: savedSettings.totp_enabled },
    { id: 'oidc', label: t('authSecurity.tabOIDC'), icon: Globe, activeBadge: savedSettings.oidc_enabled },
    { id: 'saml', label: t('authSecurity.tabSAML'), icon: FileCheck, activeBadge: savedSettings.saml_enabled },
    {
      id: 'network',
      label: t('authSecurity.tabNetwork'),
      icon: Network,
      activeBadge: savedSettings.admin_network_mode !== 'same_port',
    },
  ];
  const activeGroup = tab === 'signup' || tab === 'totp' ? 'signup' : tab === 'oidc' || tab === 'saml' ? 'sso' : 'network';
  const primaryTabs: Array<{ id: 'signup' | 'sso' | 'network'; label: string; target: AuthSectionTab; active: boolean }> = [
    { id: 'signup', label: t('authSecurity.groupSignup'), target: 'signup', active: activeGroup === 'signup' },
    { id: 'sso', label: t('authSecurity.groupSSO'), target: 'oidc', active: activeGroup === 'sso' },
    { id: 'network', label: t('authSecurity.groupNetwork'), target: 'network', active: activeGroup === 'network' },
  ];
  const subTabs =
    activeGroup === 'signup'
      ? tabs.filter((item) => item.id === 'signup' || item.id === 'totp')
      : activeGroup === 'sso'
        ? tabs.filter((item) => item.id === 'oidc' || item.id === 'saml')
        : [];
  const groupQuotaLabel = defaultUserGroup
    ? defaultUserGroup.quota_mode === 'unlimited'
      ? t('common.unlimited')
      : defaultUserGroup.quota_mode === 'tokens'
        ? `${formatTokens(defaultUserGroup.quota_limit)} ${t('common.tokens')}`
        : formatCost(defaultUserGroup.quota_limit, display)
    : '';
  const ssoDefaultGroupDesc = defaultUserGroup
    ? t('authSecurity.autoCreateUsersDescDynamic', {
        group: defaultUserGroup.name,
        quota: groupQuotaLabel,
      })
    : t('authSecurity.autoCreateUsersDesc');

  return (
    <div className="space-y-6 max-w-4xl">
      <div>
        <h1 className="text-2xl font-bold">{t('authSecurity.title')}</h1>
        <p className="text-sm text-muted-foreground mt-1">{t('authSecurity.subtitle')}</p>
      </div>

      {error && <Alert variant="destructive">{error}</Alert>}
      {savedNotice && <Alert variant="success">{savedNotice}</Alert>}

      <div className="flex flex-wrap gap-2" role="tablist" aria-label={t('authSecurity.title')}>
        {primaryTabs.map((item) => (
          <Button
            key={item.id}
            type="button"
            role="tab"
            aria-selected={item.active}
            size="sm"
            variant={item.active ? 'default' : 'outline'}
            onClick={() => requestTabChange(item.target)}
          >
            {item.label}
          </Button>
        ))}
      </div>

      {subTabs.length > 1 && (
        <div className="flex flex-wrap gap-1.5" role="tablist" aria-label={t('authSecurity.title')}>
          {subTabs.map((item) => {
            const Icon = item.icon;
            const isDirty = dirtyByTab[item.id];
            return (
              <Button
                key={item.id}
                type="button"
                role="tab"
                aria-selected={tab === item.id}
                size="sm"
                variant={tab === item.id ? 'default' : 'outline'}
                onClick={() => requestTabChange(item.id)}
                className="relative"
              >
                <Icon className="h-3.5 w-3.5" />
                {item.label}
                {item.activeBadge && (
                  <Badge variant={tab === item.id ? 'secondary' : 'success'} className="ml-1 text-[10px]">
                    ON
                  </Badge>
                )}
                {isDirty && (
                  <span
                    title={t('authSecurity.unsavedBadge')}
                    className="ml-1 inline-block h-2 w-2 rounded-full bg-amber-500"
                  />
                )}
              </Button>
            );
          })}
        </div>
      )}

      <form onSubmit={handleSaveCurrentTab} className="space-y-5">
        {tab === 'signup' && (
          <Card>
            <CardHeader>
              <CardTitle>{t('authSecurity.signupTitle')}</CardTitle>
              <CardDescription>{t('authSecurity.signupDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex items-center justify-between gap-4 border rounded-md p-3">
                <div>
                  <Label>{t('settings.selfSignup')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.selfSignupInviteNote')}</div>
                </div>
                <Switch
                  checked={draft.self_signup_enabled}
                  onCheckedChange={(v) => setDraft({ ...draft, self_signup_enabled: v })}
                />
              </div>

              <div className="border rounded-md p-3 space-y-3">
                <div className="flex items-center justify-between gap-4">
                  <div>
                    <Label>{t('authSecurity.domainRestriction')}</Label>
                    <div className="text-xs text-muted-foreground mt-0.5">{t('authSecurity.domainRestrictionDesc')}</div>
                  </div>
                  <Switch
                    checked={draft.domain_restriction_enabled}
                    onCheckedChange={(v) => setDraft({ ...draft, domain_restriction_enabled: v })}
                  />
                </div>
                {draft.domain_restriction_enabled && (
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
                    disabled={!savedSettings.smtp_enabled}
                    checked={draft.email_verification_required}
                    onCheckedChange={(v) => setDraft({ ...draft, email_verification_required: v })}
                  />
                </div>
                {!savedSettings.smtp_enabled && (
                  <Alert variant="warning">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span>{t('authSecurity.emailVerificationRequiresSMTP')}</span>
                      <Button asChild variant="outline" size="sm">
                        <Link to="/admin/settings?tab=smtp">{t('authSecurity.goToSMTPSettings')}</Link>
                      </Button>
                    </div>
                  </Alert>
                )}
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
                  checked={draft.totp_enabled}
                  onCheckedChange={(v) => setDraft({ ...draft, totp_enabled: v })}
                />
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div className="space-y-1.5">
                  <Label>{t('authSecurity.totpAdminPolicy')}</Label>
                  <Select
                    disabled={!draft.totp_enabled}
                    value={draft.totp_admin_policy}
                    onChange={(e) =>
                      setDraft({ ...draft, totp_admin_policy: e.target.value as 'optional' | 'required' })
                    }
                  >
                    <option value="optional">{t('authSecurity.policyOptional')}</option>
                    <option value="required">{t('authSecurity.policyRequired')}</option>
                  </Select>
                </div>
                <div className="space-y-1.5">
                  <Label>{t('authSecurity.totpUserPolicy')}</Label>
                  <Select
                    disabled={!draft.totp_enabled}
                    value={draft.totp_user_policy}
                    onChange={(e) =>
                      setDraft({ ...draft, totp_user_policy: e.target.value as 'optional' | 'required' })
                    }
                  >
                    <option value="optional">{t('authSecurity.policyOptional')}</option>
                    <option value="required">{t('authSecurity.policyRequired')}</option>
                  </Select>
                </div>
              </div>

              <details className="rounded-md border bg-muted/20 p-3">
                <summary className="cursor-pointer text-xs font-medium">
                  {t('authSecurity.cliRecoveryAdvancedTitle')}
                </summary>
                <div className="text-xs space-y-1 mt-2 text-muted-foreground">
                  <div className="font-medium text-foreground">{t('authSecurity.cliRecoveryTitle')}</div>
                  <div className="font-mono">./ai-routing-server reset-2fa user@example.com</div>
                  <div className="font-mono">./ai-routing-server recover-admin admin@example.com</div>
                </div>
              </details>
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
                  checked={draft.oidc_enabled}
                  onCheckedChange={(v) => setDraft({ ...draft, oidc_enabled: v })}
                />
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div className="space-y-1.5">
                  <Label>{t('authSecurity.providerDisplayName')}</Label>
                  <Input
                    value={draft.oidc_config.provider_name}
                    onChange={(e) =>
                      setDraft({
                        ...draft,
                        oidc_config: { ...draft.oidc_config, provider_name: e.target.value },
                      })
                    }
                    placeholder="Google Workspace / Okta / Keycloak"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>Issuer URL</Label>
                  <Input
                    value={draft.oidc_config.issuer_url}
                    onChange={(e) =>
                      setDraft({
                        ...draft,
                        oidc_config: { ...draft.oidc_config, issuer_url: e.target.value },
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
                    value={draft.oidc_config.client_id}
                    onChange={(e) =>
                      setDraft({
                        ...draft,
                        oidc_config: { ...draft.oidc_config, client_id: e.target.value },
                      })
                    }
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>
                    Client Secret{' '}
                    {savedSettings.oidc_has_client_secret && (
                      <Badge variant="outline" className="ml-1 text-[10px]">
                        {t('authSecurity.secretStored')}
                      </Badge>
                    )}
                  </Label>
                  <Input
                    type="password"
                    value={oidcClientSecret}
                    onChange={(e) => setOidcClientSecret(e.target.value)}
                    placeholder={savedSettings.oidc_has_client_secret ? '••••••••' : ''}
                  />
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div className="space-y-1.5">
                  <Label>{t('authSecurity.oidcScopes')}</Label>
                  <Input
                    value={draft.oidc_config.scopes}
                    onChange={(e) =>
                      setDraft({
                        ...draft,
                        oidc_config: { ...draft.oidc_config, scopes: e.target.value },
                      })
                    }
                    placeholder="openid email profile"
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>{t('authSecurity.oidcRedirectUrl')}</Label>
                  <div className="flex gap-1.5">
                    <Input
                      value={draft.oidc_config.redirect_url}
                      onChange={(e) =>
                        setDraft({
                          ...draft,
                          oidc_config: { ...draft.oidc_config, redirect_url: e.target.value },
                        })
                      }
                      placeholder={defaultOIDCRedirect}
                    />
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => copyText('oidc-cb', draft.oidc_config.redirect_url || defaultOIDCRedirect)}
                    >
                      {copiedKey === 'oidc-cb' ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                    </Button>
                  </div>
                </div>
              </div>

              <div className="flex items-center justify-between gap-4 border rounded-md p-3">
                <div>
                  <Label>{t('authSecurity.autoCreateUsers')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{ssoDefaultGroupDesc}</div>
                </div>
                <Switch
                  checked={draft.oidc_config.auto_create_users}
                  onCheckedChange={(v) =>
                    setDraft({
                      ...draft,
                      oidc_config: { ...draft.oidc_config, auto_create_users: v },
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
                      value={draft.oidc_config.authorization_endpoint}
                      onChange={(e) =>
                        setDraft({
                          ...draft,
                          oidc_config: { ...draft.oidc_config, authorization_endpoint: e.target.value },
                        })
                      }
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">Token Endpoint</Label>
                    <Input
                      value={draft.oidc_config.token_endpoint}
                      onChange={(e) =>
                        setDraft({
                          ...draft,
                          oidc_config: { ...draft.oidc_config, token_endpoint: e.target.value },
                        })
                      }
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">UserInfo Endpoint</Label>
                    <Input
                      value={draft.oidc_config.userinfo_endpoint}
                      onChange={(e) =>
                        setDraft({
                          ...draft,
                          oidc_config: { ...draft.oidc_config, userinfo_endpoint: e.target.value },
                        })
                      }
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">JWKS URI</Label>
                    <Input
                      value={draft.oidc_config.jwks_uri}
                      onChange={(e) =>
                        setDraft({
                          ...draft,
                          oidc_config: { ...draft.oidc_config, jwks_uri: e.target.value },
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
                  checked={draft.saml_enabled}
                  onCheckedChange={(v) => setDraft({ ...draft, saml_enabled: v })}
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

              <div className="space-y-1.5">
                <Label>{t('authSecurity.providerDisplayName')}</Label>
                <Input
                  value={draft.saml_config.provider_name}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      saml_config: { ...draft.saml_config, provider_name: e.target.value },
                    })
                  }
                  placeholder="Entra ID / Okta SAML"
                />
              </div>

              <div className="space-y-1.5">
                <Label>{t('authSecurity.samlIdpMetadataXml')}</Label>
                <textarea
                  className="w-full min-h-[110px] rounded-md border border-input bg-background px-3 py-2 text-xs font-mono"
                  value={draft.saml_config.idp_metadata_xml}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      saml_config: { ...draft.saml_config, idp_metadata_xml: e.target.value },
                    })
                  }
                  placeholder="<EntityDescriptor ...>"
                />
                <div className="text-xs text-muted-foreground">{t('authSecurity.samlMetadataHint')}</div>
              </div>

              <div className="flex items-center justify-between gap-4 border rounded-md p-3">
                <div>
                  <Label>{t('authSecurity.autoCreateUsers')}</Label>
                  <div className="text-xs text-muted-foreground mt-0.5">{ssoDefaultGroupDesc}</div>
                </div>
                <Switch
                  checked={draft.saml_config.auto_create_users}
                  onCheckedChange={(v) =>
                    setDraft({
                      ...draft,
                      saml_config: { ...draft.saml_config, auto_create_users: v },
                    })
                  }
                />
              </div>

              <details className="border rounded-md p-3" open={hasManualSamlOnly}>
                <summary className="text-xs font-medium cursor-pointer text-muted-foreground">
                  {t('authSecurity.samlManualOverrides')}
                </summary>
                <div className="space-y-3 mt-3">
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                    <div className="space-y-1">
                      <Label className="text-xs">SP Entity ID</Label>
                      <Input
                        value={draft.saml_config.sp_entity_id}
                        onChange={(e) =>
                          setDraft({
                            ...draft,
                            saml_config: { ...draft.saml_config, sp_entity_id: e.target.value },
                          })
                        }
                        placeholder={spMetadataURL}
                      />
                    </div>
                    <div className="space-y-1">
                      <Label className="text-xs">{t('authSecurity.samlAcsUrlOverride')}</Label>
                      <Input
                        value={draft.saml_config.acs_url}
                        onChange={(e) =>
                          setDraft({
                            ...draft,
                            saml_config: { ...draft.saml_config, acs_url: e.target.value },
                          })
                        }
                        placeholder={spAcsURL}
                      />
                    </div>
                    <div className="space-y-1">
                      <Label className="text-xs">IdP Entity ID</Label>
                      <Input
                        value={draft.saml_config.idp_entity_id}
                        onChange={(e) =>
                          setDraft({
                            ...draft,
                            saml_config: { ...draft.saml_config, idp_entity_id: e.target.value },
                          })
                        }
                      />
                    </div>
                    <div className="space-y-1">
                      <Label className="text-xs">IdP SSO URL (Redirect)</Label>
                      <Input
                        value={draft.saml_config.idp_sso_url}
                        onChange={(e) =>
                          setDraft({
                            ...draft,
                            saml_config: { ...draft.saml_config, idp_sso_url: e.target.value },
                          })
                        }
                      />
                    </div>
                  </div>

                  <div className="space-y-1">
                    <Label className="text-xs">{t('authSecurity.samlIdpCertPem')}</Label>
                    <textarea
                      className="w-full min-h-[96px] rounded-md border border-input bg-background px-3 py-2 text-xs font-mono"
                      value={draft.saml_config.idp_cert_pem}
                      onChange={(e) =>
                        setDraft({
                          ...draft,
                          saml_config: { ...draft.saml_config, idp_cert_pem: e.target.value },
                        })
                      }
                      placeholder="-----BEGIN CERTIFICATE-----"
                    />
                  </div>

                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                    <div className="space-y-1">
                      <Label className="text-xs">{t('authSecurity.samlAttrEmail')}</Label>
                      <Input
                        value={draft.saml_config.attr_email}
                        onChange={(e) =>
                          setDraft({
                            ...draft,
                            saml_config: { ...draft.saml_config, attr_email: e.target.value },
                          })
                        }
                        placeholder="email"
                      />
                    </div>
                    <div className="space-y-1">
                      <Label className="text-xs">{t('authSecurity.samlAttrName')}</Label>
                      <Input
                        value={draft.saml_config.attr_name}
                        onChange={(e) =>
                          setDraft({
                            ...draft,
                            saml_config: { ...draft.saml_config, attr_name: e.target.value },
                          })
                        }
                        placeholder="name"
                      />
                    </div>
                  </div>
                </div>
              </details>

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

        {tab === 'network' && (
          <Card>
            <CardHeader>
              <CardTitle>{t('settings.sectionNetworkTitle')}</CardTitle>
              <CardDescription>{t('settings.sectionNetworkDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <Alert variant="warning">
                <div className="space-y-1 text-xs">
                  <div className="font-medium">{t('authSecurity.networkCurrentEnvTitle')}</div>
                  <div className="break-all font-mono">{origin}</div>
                  <p>{t('authSecurity.networkCurrentEnvDesc')}</p>
                </div>
              </Alert>
              <div className="space-y-1.5">
                <Label htmlFor="auth-network-mode">{t('settings.networkModeLabel')}</Label>
                <Select
                  id="auth-network-mode"
                  value={draft.admin_network_mode}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      admin_network_mode: e.target.value as 'same_port' | 'internal_only' | 'separate_port',
                    })
                  }
                >
                  <option value="same_port">{t('settings.networkModeSamePort')}</option>
                  <option value="internal_only">{t('settings.networkModeInternalOnly')}</option>
                  <option value="separate_port">{t('settings.networkModeSeparatePort')}</option>
                </Select>
              </div>

              {draft.admin_network_mode === 'internal_only' && (
                <div className="space-y-2">
                  <Label>{t('settings.networkCIDRsLabel')}</Label>
                  <textarea
                    className="w-full min-h-[96px] rounded-md border border-input bg-background px-3 py-2 text-xs font-mono"
                    value={cidrsText}
                    onChange={(e) => setCidrsText(e.target.value)}
                    placeholder={'127.0.0.1/32\n::1/128\n10.0.0.0/8\n192.168.0.0/16'}
                  />
                  <Alert variant="warning">{t('settings.networkInternalWarning')}</Alert>
                </div>
              )}

              {draft.admin_network_mode === 'separate_port' && (
                <div className="space-y-2">
                  <Label>{t('settings.networkSeparateAddrLabel')}</Label>
                  <Input
                    className="font-mono text-xs"
                    value={draft.admin_separate_addr}
                    onChange={(e) => setDraft({ ...draft, admin_separate_addr: e.target.value })}
                    placeholder="127.0.0.1:9090"
                  />
                  <p className="text-xs text-muted-foreground">{t('settings.networkSeparateAddrHelp')}</p>
                </div>
              )}
            </CardContent>
          </Card>
        )}

        <div className="flex flex-wrap items-center justify-between gap-2 border-t pt-4">
          <div className="text-xs text-muted-foreground">
            {currentTabDirty ? t('authSecurity.unsavedChangesHint') : t('authSecurity.noChangesHint')}
          </div>
          <div className="flex items-center gap-2">
            {currentTabDirty && (
              <Button type="button" variant="outline" disabled={saving} onClick={() => resetTabDraft(tab)}>
                {t('authSecurity.discardChanges')}
              </Button>
            )}
            <Button type="submit" disabled={!currentTabDirty || saving}>
              {saving ? t('common.loading') : t('authSecurity.saveCurrentTab')}
            </Button>
          </div>
        </div>
      </form>

      <Dialog open={pendingTab !== null} onOpenChange={(open) => !open && cancelPendingTab()}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{t('authSecurity.unsavedDialogTitle')}</DialogTitle>
            <DialogDescription>{t('authSecurity.unsavedDialogDesc')}</DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2 pt-2">
            <Button type="button" variant="outline" onClick={cancelPendingTab}>
              {t('authSecurity.stayAndEdit')}
            </Button>
            <Button type="button" variant="destructive" onClick={confirmDiscardAndSwitch}>
              {t('authSecurity.discardAndLeave')}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      <UnsavedChangesDialog when={anyDirty} />
    </div>
  );
}
