import React, { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import {
  Activity,
  Bot,
  ChevronDown,
  ChevronRight,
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
  SlidersHorizontal,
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

interface NavSection {
  id: string;
  title: string;
  items: NavItem[];
}

function loadCollapsedSections(): Record<string, boolean> {
  try {
    const raw = localStorage.getItem('air_nav_collapsed');
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === 'object' ? parsed : {};
  } catch {
    return {};
  }
}

function isItemActive(to: string, pathname: string, search: string): boolean {
  const [toPath, toQuery] = to.split('?');
  if (pathname !== toPath) return false;
  if (!toQuery) return search === '';
  return search === `?${toQuery}`;
}

export function Layout({ children }: { children: React.ReactNode }) {
  const { t, i18n } = useTranslation();
  const { user, status, effectiveLogging, legalConsent, totpStatus, isAdmin, hasPermission, logout } = useAuth();
  const location = useLocation();
  const [dark, setDark] = useState(() => localStorage.getItem('air_theme') === 'dark');
  const [legalViewerOpen, setLegalViewerOpen] = useState(false);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [collapsedSections, setCollapsedSections] = useState<Record<string, boolean>>(loadCollapsedSections);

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
    { to: '/admin/logs', label: t('nav.adminLogs'), icon: ScrollText, show: canViewAdminLogs },
    { to: '/admin/audit', label: t('nav.auditLogs'), icon: ScrollText, show: hasPermission('admin.logs.metadata') },
  ].filter((x) => x.show);

  const adminRoutingNav: NavItem[] = [
    {
      to: '/admin/providers',
      label: t('nav.providers'),
      icon: Cpu,
      show: hasPermission('admin.providers') || hasPermission('admin.models'),
    },
    {
      to: '/admin/providers?tab=upstreams',
      label: t('nav.upstreamModels'),
      icon: Database,
      show: hasPermission('admin.providers') || hasPermission('admin.models'),
    },
    { to: '/admin/models', label: t('nav.virtualModels'), icon: Bot, show: hasPermission('admin.models') },
    { to: '/admin/routing', label: t('nav.routingPolicy'), icon: SlidersHorizontal, show: hasPermission('admin.settings') },
  ].filter((x) => x.show);

  const adminUsersNav: NavItem[] = [
    { to: '/admin/users', label: t('nav.users'), icon: Users, show: hasPermission('admin.users') || hasPermission('admin.billing') },
    { to: '/admin/groups', label: t('nav.policyGroups'), icon: Shield, show: hasPermission('admin.groups') },
  ].filter((x) => x.show);

  const adminPrivacyNav: NavItem[] = [
    { to: '/admin/auth', label: t('nav.authSecurity'), icon: Lock, show: hasPermission('admin.settings') },
    { to: '/admin/logging', label: t('nav.loggingPolicy'), icon: Database, show: hasPermission('admin.settings') },
    {
      to: '/admin/logging?tab=masking',
      label: t('nav.maskingPolicy'),
      icon: ShieldCheck,
      show: hasPermission('admin.settings'),
    },
    { to: '/admin/legal', label: t('nav.legalDocs'), icon: FileText, show: hasPermission('admin.settings') },
  ].filter((x) => x.show);

  const adminSystemNav: NavItem[] = [
    { to: '/admin/settings', label: t('nav.systemGeneral'), icon: Settings, show: hasPermission('admin.settings') },
    { to: '/admin/settings?tab=currency', label: t('nav.systemCurrency'), icon: Activity, show: hasPermission('admin.settings') },
    { to: '/admin/settings?tab=smtp', label: t('nav.systemSMTP'), icon: Settings, show: hasPermission('admin.settings') },
  ].filter((x) => x.show);

  const showLegalLink = Boolean(legalConsent?.legal_enabled || status?.legal_enabled);

  const navSections: NavSection[] = [
    { id: 'user', title: t('nav.userSection'), items: userNav },
    ...(isAdmin
      ? [
          { id: 'ops', title: t('nav.adminOpsSection'), items: adminOpsNav },
          { id: 'routing', title: t('nav.adminRoutingSection'), items: adminRoutingNav },
          { id: 'users', title: t('nav.adminUsersSection'), items: adminUsersNav },
          { id: 'privacy', title: t('nav.adminPrivacySection'), items: adminPrivacyNav },
          { id: 'system', title: t('nav.adminSystemSection'), items: adminSystemNav },
        ]
      : []),
  ].filter((sec) => sec.items.length > 0);

  const activeSection = navSections.find((sec) =>
    sec.items.some((item) => isItemActive(item.to, location.pathname, location.search)),
  );
  const activeSectionId = activeSection?.id;
  const activeNavItem = activeSection?.items.find((item) =>
    isItemActive(item.to, location.pathname, location.search),
  );

  useEffect(() => {
    if (!activeSectionId) return;
    setCollapsedSections((prev) => {
      if (!prev[activeSectionId]) return prev;
      const next = { ...prev, [activeSectionId]: false };
      try {
        localStorage.setItem('air_nav_collapsed', JSON.stringify(next));
      } catch {
        // ignore storage errors
      }
      return next;
    });
  }, [activeSectionId]);

  const toggleSection = (id: string) => {
    setCollapsedSections((prev) => {
      const next = { ...prev, [id]: !prev[id] };
      try {
        localStorage.setItem('air_nav_collapsed', JSON.stringify(next));
      } catch {
        // ignore storage errors
      }
      return next;
    });
  };

  const renderSection = (section: NavSection) => {
    const { id, title, items } = section;
    if (items.length === 0) return null;
    const isCollapsed = Boolean(collapsedSections[id]);
    return (
      <div key={id}>
        <button
          type="button"
          aria-expanded={!isCollapsed}
          onClick={() => toggleSection(id)}
          className="w-full flex items-center justify-between px-2 py-0.5 mb-0 text-[10.5px] font-semibold uppercase tracking-wider text-muted-foreground hover:text-foreground transition-colors rounded"
        >
          <span className="truncate">{title}</span>
          {isCollapsed ? (
            <ChevronRight className="h-3.5 w-3.5 shrink-0 opacity-70" />
          ) : (
            <ChevronDown className="h-3.5 w-3.5 shrink-0 opacity-70" />
          )}
        </button>
        {!isCollapsed && (
          <div className="space-y-0.5">
            {items.map((item) => {
              const Icon = item.icon;
              const active = isItemActive(item.to, location.pathname, location.search);
              return (
                <Link
                  key={item.to}
                  to={item.to}
                  className={cn(
                    'flex items-center gap-2 rounded-md px-2 py-1 text-[12.5px] leading-4 font-medium transition-colors',
                    active ? 'bg-primary text-primary-foreground' : 'text-foreground/80 hover:bg-accent',
                  )}
                >
                  <Icon className="h-4 w-4 shrink-0" />
                  <span className="truncate">{item.label}</span>
                </Link>
              );
            })}
          </div>
        )}
      </div>
    );
  };

  const sidebarContent = (
    <>
      <div className="px-3.5 py-2.5 border-b flex items-center justify-between gap-2">
        <div className="min-w-0">
          <div className="font-bold text-sm tracking-tight truncate">{t('appTitle')}</div>
          <div className="text-[11px] text-muted-foreground truncate">{t('appSubtitle')}</div>
        </div>
        <Button
          variant="ghost"
          size="icon"
          className="md:hidden shrink-0 h-8 w-8"
          aria-label={t('common.close')}
          onClick={() => setMobileMenuOpen(false)}
        >
          <X className="h-4 w-4" />
        </Button>
      </div>

      <nav className="flex-1 px-2 py-1.5 space-y-1.5 overflow-y-auto">
        {renderSection(navSections[0])}
        {isAdmin && navSections.length > 1 && (
          <>
            <div className="flex items-center gap-1.5 px-2 pt-1.5 pb-0.5 border-t">
              <Shield className="h-3.5 w-3.5 text-primary shrink-0" />
              <span className="text-[11px] font-bold uppercase tracking-wider text-primary/90 truncate">
                {t('nav.adminConsole')}
              </span>
            </div>
            <div className="space-y-1.5">
              {navSections.slice(1).map((sec) => renderSection(sec))}
            </div>
          </>
        )}
      </nav>

      <div className="px-2.5 py-2 border-t space-y-1.5">
        <Link
          to="/account"
          className="block rounded-md px-2 py-1 text-xs leading-tight hover:bg-accent transition-colors"
        >
          <div className="font-medium truncate">{user?.display_name}</div>
          <div className="text-[11px] text-muted-foreground truncate">{user?.email}</div>
        </Link>
        {showLegalLink && (
          <button
            type="button"
            onClick={() => setLegalViewerOpen(true)}
            className="w-full text-left px-2 py-0.5 text-[11px] text-muted-foreground hover:text-foreground underline"
          >
            {t('legal.footerLink')}
          </button>
        )}
        <div className="flex items-center gap-1">
          <Button variant="outline" size="sm" className="flex-1 h-8 text-xs" onClick={toggleLang}>
            {i18n.language === 'ko' ? 'EN' : '한국어'}
          </Button>
          <Button variant="outline" size="icon" className="h-8 w-8" onClick={() => setDark((d) => !d)}>
            {dark ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
          </Button>
          <Button variant="ghost" size="icon" className="h-8 w-8" onClick={logout} title={t('auth.logout')}>
            <LogOut className="h-3.5 w-3.5" />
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
        {location.pathname.startsWith('/admin') && activeSection && activeNavItem && (
          <nav
            aria-label="Breadcrumb"
            className="mb-3 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground"
          >
            <span>{t('nav.adminConsole')}</span>
            <ChevronRight className="h-3 w-3 shrink-0" aria-hidden="true" />
            <span>{activeSection.title}</span>
            <ChevronRight className="h-3 w-3 shrink-0" aria-hidden="true" />
            <span className="font-medium text-foreground">{activeNavItem.label}</span>
          </nav>
        )}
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
