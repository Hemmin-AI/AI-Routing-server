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
  Lock,
  LogOut,
  Menu,
  Moon,
  ScrollText,
  Settings,
  Shield,
  ShieldCheck,
  Sun,
  Users,
  X,
} from 'lucide-react';
import { useAuth } from '@/context/AuthContext';
import { Button } from '@/components/ui/button';
import { LegalConsentModal } from '@/components/LegalConsentModal';
import { OnboardingModal } from '@/components/OnboardingModal';
import { LegalViewerModal } from '@/components/LegalViewerModal';
import { TotpModal } from '@/components/TotpModal';
import { cn } from '@/lib/utils';

interface NavItem {
  to: string;
  label: string;
  icon: React.ComponentType<{ className?: string }>;
  show: boolean;
}

export function Layout({ children }: { children: React.ReactNode }) {
  const { t, i18n } = useTranslation();
  const { user, status, effectiveLogging, legalConsent, totpStatus, isAdmin, hasPermission, logout } = useAuth();
  const location = useLocation();
  const [dark, setDark] = useState(() => localStorage.getItem('air_theme') === 'dark');
  const [legalViewerOpen, setLegalViewerOpen] = useState(false);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);

  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark);
    localStorage.setItem('air_theme', dark ? 'dark' : 'light');
  }, [dark]);

  useEffect(() => {
    setMobileMenuOpen(false);
  }, [location.pathname]);

  const toggleLang = () => {
    const next = i18n.language === 'ko' ? 'en' : 'ko';
    i18n.changeLanguage(next);
    localStorage.setItem('air_lang', next);
  };

  const canViewAdminLogs = hasPermission('admin.logs.metadata') || hasPermission('admin.logs.scoped.metadata');

  const userNav: NavItem[] = [
    { to: '/', label: t('nav.dashboard'), icon: LayoutDashboard, show: true },
    { to: '/keys', label: t('nav.apiKeys'), icon: KeyRound, show: hasPermission('self.keys') || hasPermission('self.byok') },
    { to: '/logs', label: t('nav.usageLogs'), icon: Activity, show: hasPermission('self.usage') },
    { to: '/account', label: t('nav.accountSecurity'), icon: ShieldCheck, show: true },
  ].filter((x) => x.show);

  const adminOpsNav: NavItem[] = [
    { to: '/admin', label: t('nav.adminOverview'), icon: LayoutDashboard, show: canViewAdminLogs || isAdmin },
    { to: '/admin/providers', label: t('nav.providers'), icon: Cpu, show: hasPermission('admin.providers') || hasPermission('admin.models') },
    { to: '/admin/models', label: t('nav.virtualModels'), icon: Bot, show: hasPermission('admin.models') },
  ].filter((x) => x.show);

  const adminUsersNav: NavItem[] = [
    { to: '/admin/users', label: t('nav.users'), icon: Users, show: hasPermission('admin.users') || hasPermission('admin.billing') },
    { to: '/admin/groups', label: t('nav.policyGroups'), icon: Shield, show: hasPermission('admin.groups') },
  ].filter((x) => x.show);

  const adminPrivacyNav: NavItem[] = [
    { to: '/admin/logs', label: t('nav.adminLogs'), icon: ScrollText, show: canViewAdminLogs },
    { to: '/admin/logging', label: t('nav.loggingPolicy'), icon: Database, show: hasPermission('admin.settings') },
    { to: '/admin/legal', label: t('nav.legalDocs'), icon: FileText, show: hasPermission('admin.settings') },
  ].filter((x) => x.show);

  const adminSystemNav: NavItem[] = [
    { to: '/admin/auth', label: t('nav.authSecurity'), icon: Lock, show: hasPermission('admin.settings') },
    { to: '/admin/settings', label: t('nav.settings'), icon: Settings, show: hasPermission('admin.settings') },
  ].filter((x) => x.show);

  const showLegalLink = Boolean(legalConsent?.legal_enabled || status?.legal_enabled);

  const renderSection = (title: string, items: NavItem[]) => {
    if (items.length === 0) return null;
    return (
      <div>
        <div className="px-2 mb-1.5 text-xs font-semibold uppercase tracking-wider text-muted-foreground">
          {title}
        </div>
        <div className="space-y-1">
          {items.map((item) => {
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
                <Icon className="h-4 w-4 shrink-0" />
                <span className="truncate">{item.label}</span>
              </Link>
            );
          })}
        </div>
      </div>
    );
  };

  const sidebarContent = (
    <>
      <div className="p-4 border-b flex items-center justify-between gap-2">
        <div className="min-w-0">
          <div className="font-bold text-base tracking-tight truncate">{t('appTitle')}</div>
          <div className="text-xs text-muted-foreground mt-0.5 truncate">{t('appSubtitle')}</div>
        </div>
        <Button
          variant="ghost"
          size="icon"
          className="md:hidden shrink-0"
          aria-label={t('common.close')}
          onClick={() => setMobileMenuOpen(false)}
        >
          <X className="h-4 w-4" />
        </Button>
      </div>

      <nav className="flex-1 p-3 space-y-5 overflow-y-auto">
        {renderSection(t('nav.userSection'), userNav)}
        {isAdmin && renderSection(t('nav.adminOpsSection'), adminOpsNav)}
        {isAdmin && renderSection(t('nav.adminUsersSection'), adminUsersNav)}
        {isAdmin && renderSection(t('nav.adminPrivacySection'), adminPrivacyNav)}
        {isAdmin && renderSection(t('nav.adminSystemSection'), adminSystemNav)}
      </nav>

      <div className="p-3 border-t space-y-2">
        <Link
          to="/account"
          className="block rounded-md px-2 py-1.5 text-xs hover:bg-accent transition-colors"
        >
          <div className="font-medium truncate">{user?.display_name}</div>
          <div className="text-muted-foreground truncate">{user?.email}</div>
        </Link>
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
    </>
  );

  return (
    <div className="min-h-screen flex flex-col md:flex-row bg-muted/30">
      {/* Mobile sticky top bar */}
      <header className="md:hidden sticky top-0 z-30 flex items-center justify-between gap-2 border-b bg-card px-4 py-3">
        <div className="flex items-center gap-2 min-w-0">
          <Button
            variant="outline"
            size="icon"
            aria-label={t('nav.openMenu')}
            onClick={() => setMobileMenuOpen(true)}
          >
            <Menu className="h-4 w-4" />
          </Button>
          <div className="font-bold text-sm truncate">{t('appTitle')}</div>
        </div>
        <div className="flex items-center gap-1.5 shrink-0">
          <Button variant="outline" size="sm" onClick={toggleLang}>
            {i18n.language === 'ko' ? 'EN' : '한국어'}
          </Button>
          <Button variant="outline" size="icon" onClick={() => setDark((d) => !d)}>
            {dark ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
          </Button>
        </div>
      </header>

      {/* Mobile slide-over drawer */}
      {mobileMenuOpen && (
        <div className="fixed inset-0 z-40 flex md:hidden">
          <div
            className="fixed inset-0 bg-black/50 backdrop-blur-sm"
            onClick={() => setMobileMenuOpen(false)}
          />
          <aside className="relative z-50 w-72 max-w-[85vw] bg-card border-r flex flex-col h-full shadow-xl">
            {sidebarContent}
          </aside>
        </div>
      )}

      {/* Desktop persistent left sidebar */}
      <aside className="hidden md:flex w-64 shrink-0 border-r bg-card flex-col sticky top-0 h-screen">
        {sidebarContent}
      </aside>

      <main className="flex-1 min-w-0 p-4 md:p-6 overflow-x-hidden max-w-7xl mx-auto w-full">
        {children}
      </main>
      <LegalConsentModal />
      <OnboardingModal />
      <TotpModal open={Boolean(totpStatus?.enrollment_required)} onOpenChange={() => {}} mandatory />
      <LegalViewerModal
        open={legalViewerOpen}
        onOpenChange={setLegalViewerOpen}
        effectiveLogging={effectiveLogging}
      />
    </div>
  );
}
