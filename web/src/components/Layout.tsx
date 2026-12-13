import React, { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import {
  Activity,
  Bot,
  Cpu,
  Database,
  FileText,
  KeyRound,
  LayoutDashboard,
  LogOut,
  Moon,
  ScrollText,
  Settings,
  Shield,
  Sun,
  Users,
} from 'lucide-react';
import { useAuth } from '@/context/AuthContext';
import { Button } from '@/components/ui/button';
import { LegalConsentModal } from '@/components/LegalConsentModal';
import { OnboardingModal } from '@/components/OnboardingModal';
import { LegalViewerModal } from '@/components/LegalViewerModal';
import { cn } from '@/lib/utils';

export function Layout({ children }: { children: React.ReactNode }) {
  const { t, i18n } = useTranslation();
  const { user, status, effectiveLogging, legalConsent, isAdmin, hasPermission, logout } = useAuth();
  const location = useLocation();
  const [dark, setDark] = useState(() => localStorage.getItem('air_theme') === 'dark');
  const [legalViewerOpen, setLegalViewerOpen] = useState(false);

  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark);
    localStorage.setItem('air_theme', dark ? 'dark' : 'light');
  }, [dark]);

  const toggleLang = () => {
    const next = i18n.language === 'ko' ? 'en' : 'ko';
    i18n.changeLanguage(next);
    localStorage.setItem('air_lang', next);
  };

  const userNav = [
    { to: '/', label: t('nav.dashboard'), icon: LayoutDashboard, show: true },
    { to: '/keys', label: t('nav.apiKeys'), icon: KeyRound, show: hasPermission('self.keys') },
    { to: '/logs', label: t('nav.usageLogs'), icon: Activity, show: hasPermission('self.usage') },
  ].filter((x) => x.show);

  const adminNav = [
    { to: '/admin', label: t('nav.adminOverview'), icon: LayoutDashboard, show: hasPermission('admin.logs.metadata') || isAdmin },
    { to: '/admin/providers', label: t('nav.providers'), icon: Cpu, show: hasPermission('admin.providers') || hasPermission('admin.models') },
    { to: '/admin/models', label: t('nav.virtualModels'), icon: Bot, show: hasPermission('admin.models') },
    { to: '/admin/groups', label: t('nav.policyGroups'), icon: Shield, show: hasPermission('admin.groups') },
    { to: '/admin/users', label: t('nav.users'), icon: Users, show: hasPermission('admin.users') || hasPermission('admin.billing') },
    { to: '/admin/logs', label: t('nav.adminLogs'), icon: ScrollText, show: hasPermission('admin.logs.metadata') },
    { to: '/admin/logging', label: t('nav.loggingPolicy'), icon: Database, show: hasPermission('admin.settings') },
    { to: '/admin/legal', label: t('nav.legalDocs'), icon: FileText, show: hasPermission('admin.settings') },
    { to: '/admin/settings', label: t('nav.settings'), icon: Settings, show: hasPermission('admin.settings') },
  ].filter((x) => x.show);

  const showLegalLink = Boolean(legalConsent?.legal_enabled || status?.legal_enabled);

  return (
    <div className="min-h-screen flex bg-muted/30">
      <aside className="w-64 shrink-0 border-r bg-card flex flex-col">
        <div className="p-4 border-b">
          <div className="font-bold text-base tracking-tight">{t('appTitle')}</div>
          <div className="text-xs text-muted-foreground mt-0.5">{t('appSubtitle')}</div>
        </div>

        <nav className="flex-1 p-3 space-y-5 overflow-y-auto">
          <div>
            <div className="px-2 mb-1.5 text-xs font-semibold uppercase tracking-wider text-muted-foreground">
              {t('nav.userSection')}
            </div>
            <div className="space-y-1">
              {userNav.map((item) => {
                const Icon = item.icon;
                const active = location.pathname === item.to;
                return (
                  <Link
                    key={item.to}
                    to={item.to}
                    className={cn(
                      'flex items-center gap-2.5 rounded-md px-2.5 py-2 text-sm font-medium transition-colors',
                      active ? 'bg-primary text-primary-foreground' : 'text-foreground/80 hover:bg-accent',
                    )}
                  >
                    <Icon className="h-4 w-4" />
                    {item.label}
                  </Link>
                );
              })}
            </div>
          </div>

          {isAdmin && adminNav.length > 0 && (
            <div>
              <div className="px-2 mb-1.5 text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                {t('nav.adminSection')}
              </div>
              <div className="space-y-1">
                {adminNav.map((item) => {
                  const Icon = item.icon;
                  const active = location.pathname === item.to;
                  return (
                    <Link
                      key={item.to}
                      to={item.to}
                      className={cn(
                        'flex items-center gap-2.5 rounded-md px-2.5 py-2 text-sm font-medium transition-colors',
                        active ? 'bg-primary text-primary-foreground' : 'text-foreground/80 hover:bg-accent',
                      )}
                    >
                      <Icon className="h-4 w-4" />
                      {item.label}
                    </Link>
                  );
                })}
              </div>
            </div>
          )}
        </nav>

        <div className="p-3 border-t space-y-2">
          <div className="px-2 py-1 text-xs">
            <div className="font-medium truncate">{user?.display_name}</div>
            <div className="text-muted-foreground truncate">{user?.email}</div>
          </div>
          {showLegalLink && (
            <button
              type="button"
              onClick={() => setLegalViewerOpen(true)}
              className="w-full text-left px-2 py-1 text-xs text-muted-foreground hover:text-foreground underline"
            >
              {t('legal.footerLink')}
            </button>
          )}
          <div className="flex items-center gap-1.5">
            <Button variant="outline" size="sm" className="flex-1" onClick={toggleLang}>
              {i18n.language === 'ko' ? 'EN' : '한국어'}
            </Button>
            <Button variant="outline" size="icon" onClick={() => setDark((d) => !d)}>
              {dark ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
            </Button>
            <Button variant="ghost" size="icon" onClick={logout} title={t('auth.logout')}>
              <LogOut className="h-4 w-4" />
            </Button>
          </div>
        </div>
      </aside>

      <main className="flex-1 p-6 overflow-auto max-w-7xl mx-auto w-full">{children}</main>
      <LegalConsentModal />
      <OnboardingModal />
      <LegalViewerModal
        open={legalViewerOpen}
        onOpenChange={setLegalViewerOpen}
        effectiveLogging={effectiveLogging}
      />
    </div>
  );
}
