import React, { createContext, useCallback, useContext, useEffect, useState } from 'react';
import {
  api,
  setCSRFToken,
  type AuthStatusResponse,
  type EffectiveLoggingPolicy,
  type LegalConsentStatus,
  type TOTPStatus,
  type User,
} from '@/lib/api';
import type { DisplaySettings } from '@/lib/currency';

interface AuthContextValue {
  loading: boolean;
  status: AuthStatusResponse | null;
  user: User | null;
  display?: DisplaySettings;
  effectiveLogging?: EffectiveLoggingPolicy;
  legalConsent?: LegalConsentStatus;
  totpStatus?: TOTPStatus;
  byokEnabled: boolean;
  byokSystemEnabled: boolean;
  refreshProfile: () => Promise<void>;
  refreshStatus: () => Promise<void>;
  hasPermission: (perm: string) => boolean;
  isAdmin: boolean;
  logout: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

const ADMIN_PERMS = [
  'admin.settings',
  'admin.update',
  'admin.providers',
  'admin.models',
  'admin.users',
  'admin.groups',
  'admin.billing',
  'admin.logs.metadata',
  'admin.logs.body',
  'admin.logs.scoped.metadata',
  'admin.logs.scoped.body',
  'admin.logs.delete',
  'admin.logs.export',
];

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [loading, setLoading] = useState(true);
  const [status, setStatus] = useState<AuthStatusResponse | null>(null);
  const [user, setUser] = useState<User | null>(null);
  const [display, setDisplay] = useState<DisplaySettings | undefined>(undefined);
  const [effectiveLogging, setEffectiveLogging] = useState<EffectiveLoggingPolicy | undefined>(undefined);
  const [legalConsent, setLegalConsent] = useState<LegalConsentStatus | undefined>(undefined);
  const [totpStatus, setTotpStatus] = useState<TOTPStatus | undefined>(undefined);
  const [byokEnabled, setByokEnabled] = useState(false);
  const [byokSystemEnabled, setByokSystemEnabled] = useState(false);

  const refreshStatus = useCallback(async () => {
    try {
      const s = await api.authStatus();
      setStatus(s);
    } catch {
      // ignore
    }
  }, []);

  const refreshProfile = useCallback(async () => {
    try {
      const p = await api.profile();
      setUser(p.user);
      setCSRFToken(p.csrf_token);
      setDisplay(p.display);
      setEffectiveLogging(p.effective_logging);
      setLegalConsent(p.legal_consent);
      setTotpStatus(p.totp_status);
      setByokEnabled(Boolean(p.byok_enabled));
      setByokSystemEnabled(Boolean(p.byok_system_enabled));
    } catch {
      setUser(null);
      setCSRFToken('');
      setEffectiveLogging(undefined);
      setLegalConsent(undefined);
      setTotpStatus(undefined);
      setByokEnabled(false);
      setByokSystemEnabled(false);
    }
  }, []);

  useEffect(() => {
    let active = true;
    (async () => {
      await Promise.all([refreshStatus(), refreshProfile()]);
      if (active) setLoading(false);
    })();
    return () => {
      active = false;
    };
  }, [refreshStatus, refreshProfile]);

  const hasPermission = useCallback(
    (perm: string) => {
      const perms = user?.policy_group?.permissions || [];
      return perms.includes('*') || perms.includes(perm);
    },
    [user],
  );

  const isAdmin = Boolean(
    user?.policy_group?.permissions?.some((p) => p === '*' || ADMIN_PERMS.includes(p)),
  );

  const logout = useCallback(async () => {
    try {
      await api.logout();
    } finally {
      setUser(null);
      setCSRFToken('');
      setTotpStatus(undefined);
      setByokEnabled(false);
      setByokSystemEnabled(false);
      await refreshStatus();
    }
  }, [refreshStatus]);

  return (
    <AuthContext.Provider
      value={{
        loading,
        status,
        user,
        display,
        effectiveLogging,
        legalConsent,
        totpStatus,
        byokEnabled,
        byokSystemEnabled,
        refreshProfile,
        refreshStatus,
        hasPermission,
        isAdmin,
        logout,
      }}
    >
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth() {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used inside AuthProvider');
  return ctx;
}
