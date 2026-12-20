import React, { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import {
  Activity,
  Archive,
  BookOpen,
  Bot,
  ChevronDown,
  ChevronRight,
  Cpu,
  Database,
  FileText,
  Globe,
  KeyRound,
  LayoutDashboard,
  LogOut,
  Menu,
  MessageSquare,
  Moon,
  Network,
  RefreshCw,
  ScrollText,
  Settings,
  Shield,
  ShieldCheck,
  SlidersHorizontal,
  Sun,
  Ticket,
  UserCircle2,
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
import {
  applyThemeMode,
  getThemeMode,
  resolveThemeDark,
  setThemeMode as persistThemeMode,
  subscribeThemeMode,
  type ThemeMode,
} from '@/lib/theme';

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
  const { t } = useTranslation();
  const { user, status, effectiveLogging, legalConsent, totpStatus, byokEnabled, isAdmin, hasPermission, logout } = useAuth();
  const location = useLocation();
  const [themeMode, setThemeModeState] = useState<ThemeMode>(() => getThemeMode());
  const [legalViewerOpen, setLegalViewerOpen] = useState(false);
  const [totpRecoveryPending, setTotpRecoveryPending] = useState(false);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [profileMenuOpen, setProfileMenuOpen] = useState(false);
  const [collapsedSections, setCollapsedSections] = useState<Record<string, boolean>>(loadCollapsedSections);
  const [mobileCollapsed, setMobileCollapsed] = useState<Record<string, boolean>>({});

  useEffect(() => {
    applyThemeMode(themeMode);
    const media = typeof window.matchMedia === 'function' ? window.matchMedia('(prefers-color-scheme: dark)') : null;
    const onSystemChange = () => {
      if (themeMode === 'system') applyThemeMode('system');
    };
    media?.addEventListener('change', onSystemChange);
    const unsubscribe = subscribeThemeMode((mode) => {
      if (mode !== themeMode) setThemeModeState(mode);
    });
    return () => {
      media?.removeEventListener('change', onSystemChange);
      unsubscribe();
    };
  }, [themeMode]);

  useEffect(() => {
    setMobileMenuOpen(false);
    setProfileMenuOpen(false);
  }, [location.pathname, location.search]);

  const toggleTheme = () => {
    persistThemeMode(resolveThemeDark(themeMode) ? 'light' : 'dark');
  };
  const themeDark = resolveThemeDark(themeMode);

  const canViewAdminLogs = hasPermission('admin.logs.metadata') || hasPermission('admin.logs.scoped.metadata');
  const isAdminSpace = isAdmin && location.pathname.startsWith('/admin');

  const userMainNav: NavItem[] = [
    { to: '/', label: t('nav.dashboard'), icon: LayoutDashboard, show: true },
  ].filter((x) => x.show);
  const userDevNav: NavItem[] = [
    { to: '/playground', label: t('nav.playground'), icon: MessageSquare, show: hasPermission('self.playground') },
    { to: '/keys', label: t('nav.apiKeys'), icon: KeyRound, show: hasPermission('self.keys') || byokEnabled },
    { to: '/connect', label: t('nav.connectGuide'), icon: BookOpen, show: true },
  ].filter((x) => x.show);
  const userMonitorNav: NavItem[] = [
    { to: '/logs', label: t('nav.usageLogs'), icon: Activity, show: hasPermission('self.usage') },
  ].filter((x) => x.show);

  const userSections: NavSection[] = [
    { id: 'main', title: '', items: userMainNav },
    { id: 'devtools', title: t('nav.devtoolsSection'), items: userDevNav },
    { id: 'monitoring', title: t('nav.monitoringSection'), items: userMonitorNav },
  ].filter((sec) => sec.items.length > 0);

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
    {
      to: '/admin/users',
      label: t('nav.users'),
      icon: Users,
      show: hasPermission('admin.users') || hasPermission('admin.billing'),
    },
    { to: '/admin/invites', label: t('nav.invites'), icon: Ticket, show: hasPermission('admin.users') },
    { to: '/admin/groups', label: t('nav.policyGroups'), icon: Shield, show: hasPermission('admin.groups') },
  ].filter((x) => x.show);

  const adminSecurityNav: NavItem[] = [
    { to: '/admin/auth', label: t('nav.authSignup'), icon: KeyRound, show: hasPermission('admin.settings') },
    { to: '/admin/auth?tab=oidc', label: t('nav.ssoConfig'), icon: Globe, show: hasPermission('admin.settings') },
    { to: '/admin/auth?tab=network', label: t('nav.adminAccess'), icon: Network, show: hasPermission('admin.settings') },
  ].filter((x) => x.show);

  const adminPrivacyNav: NavItem[] = [
    { to: '/admin/logging', label: t('nav.loggingPolicy'), icon: Database, show: hasPermission('admin.settings') },
    {
      to: '/admin/logging?tab=retention',
      label: t('nav.retentionDelete'),
      icon: Archive,
      show: hasPermission('admin.settings'),
    },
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
    { to: '/admin/settings?tab=update', label: t('nav.systemUpdate'), icon: RefreshCw, show: hasPermission('admin.settings') },
  ].filter((x) => x.show);

  const adminSections: NavSection[] = isAdmin
    ? [
        { id: 'ops', title: t('nav.adminOpsSection'), items: adminOpsNav },
        { id: 'routing', title: t('nav.adminRoutingSection'), items: adminRoutingNav },
        { id: 'users', title: t('nav.adminUsersSection'), items: adminUsersNav },
        { id: 'security', title: t('nav.adminSecuritySection'), items: adminSecurityNav },
        { id: 'privacy', title: t('nav.adminPrivacySection'), items: adminPrivacyNav },
        { id: 'system', title: t('nav.adminSystemSection'), items: adminSystemNav },
      ].filter((sec) => sec.items.length > 0)
    : [];
  const navSections: NavSection[] = isAdminSpace ? adminSections : userSections;


  const showLegalLink = Boolean(legalConsent?.legal_enabled || status?.legal_enabled);

  let activeSection = navSections.find((sec) =>
    sec.items.some((item) => isItemActive(item.to, location.pathname, location.search)),
  );
  let activeNavItem = activeSection?.items.find((item) =>
    isItemActive(item.to, location.pathname, location.search),
  );
  if (!activeSection) {
    const fallback = navSections
      .flatMap((sec) => sec.items.map((item) => ({ sec, item })))
      .find(({ item }) => item.to.split('?')[0] === location.pathname);
    if (fallback) {
      activeSection = fallback.sec;
      activeNavItem = fallback.item;
    }
  }
  const activeSectionId = activeSection?.id;
  const loggingRetentionSubcrumb =
    location.pathname === '/admin/logging' &&
    new URLSearchParams(location.search).get('tab') === 'retention';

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

  useEffect(() => {
    if (!mobileMenuOpen) return;
    const collapsed: Record<string, boolean> = {};
    for (const sec of navSections) {
      collapsed[sec.id] = sec.id !== activeSectionId && sec.title !== '';
    }
    setMobileCollapsed(collapsed);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mobileMenuOpen]);

  const toggleSection = (id: string, isMobile: boolean) => {
    if (isMobile) {
      setMobileCollapsed((prev) => ({ ...prev, [id]: !prev[id] }));
      return;
    }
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

  const renderSection = (section: NavSection, isMobile: boolean) => {
    const { id, title, items } = section;
    if (items.length === 0) return null;
    const isCollapsed = Boolean((isMobile ? mobileCollapsed : collapsedSections)[id]);
    return (
      <div key={id} className={title ? '' : 'pb-1'}>
        {title && (
          <button
            type="button"
            aria-expanded={!isCollapsed}
            onClick={() => toggleSection(id, isMobile)}
            className="w-full flex items-center justify-between px-2 py-3 md:py-0.5 mb-0 text-xs md:text-[10.5px] font-semibold uppercase tracking-wider text-muted-foreground hover:text-foreground transition-colors rounded"
          >
            <span className="truncate">{title}</span>
            {isCollapsed ? (
              <ChevronRight className="h-3.5 w-3.5 shrink-0 opacity-70" />
            ) : (
              <ChevronDown className="h-3.5 w-3.5 shrink-0 opacity-70" />
            )}
          </button>
        )}
        {!isCollapsed && (
          <div className="space-y-0.5">
            {items.map((item) => {
              const Icon = item.icon;
              const active = activeNavItem?.to === item.to;
              return (
                <Link
                  key={item.to}
                  to={item.to}
                  onClick={() => setMobileMenuOpen(false)}
                  className={cn(
                    'flex items-center gap-2 rounded-md px-2.5 py-3 md:px-2 md:py-1.5 text-sm md:text-[12.5px] leading-5 md:leading-4 font-medium transition-colors',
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

  const renderSidebar = (isMobile: boolean) => (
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

      {isAdmin && (
        <div className="px-2 pt-2">
          <div className="grid grid-cols-2 gap-1 rounded-md bg-muted p-1 text-xs font-medium" role="group" aria-label={t('nav.spaceSwitchLabel')}>
            <Link
              to="/"
              className={cn(
                'rounded px-2 py-1.5 text-center transition-colors',
                !isAdminSpace ? 'bg-background text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground',
              )}
            >
              {t('nav.personalSpace')}
            </Link>
            <Link
              to="/admin"
              className={cn(
                'rounded px-2 py-1.5 text-center transition-colors',
                isAdminSpace ? 'bg-background text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground',
              )}
            >
              {t('nav.adminSpace')}
            </Link>
          </div>
        </div>
      )}

      <nav className={cn('flex-1 px-2 space-y-1.5 overflow-y-auto', isMobile ? 'py-2' : 'py-1.5')}>
        {navSections.map((sec) => renderSection(sec, isMobile))}
      </nav>

      <div className="relative px-2.5 py-2 border-t space-y-1.5">
        <div className="flex items-center gap-1">
          <Button
            asChild
            variant={location.pathname === '/account' ? 'default' : 'outline'}
            size="sm"
            className="flex-1 h-8 text-xs"
          >
            <Link to="/account?tab=general" aria-label={t('nav.userSettings')}>
              <Settings className="h-3.5 w-3.5" />
              {t('nav.userSettings')}
            </Link>
          </Button>
          <Button
            variant="outline"
            size="icon"
            className="h-8 w-8"
            onClick={toggleTheme}
            aria-label={t('common.toggleTheme')}
            title={t('common.toggleTheme')}
          >
            {themeDark ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
          </Button>
        </div>
        <button
          type="button"
          aria-haspopup="menu"
          aria-expanded={profileMenuOpen}
          aria-label={t('nav.profileMenu')}
          onClick={() => setProfileMenuOpen((v) => !v)}
          className="w-full flex items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left hover:bg-accent transition-colors"
        >
          <span className="min-w-0">
            <span className="block text-xs font-medium truncate">{user?.display_name}</span>
            <span className="block text-[11px] text-muted-foreground truncate">{user?.email}</span>
          </span>
          <ChevronDown className={cn('h-3.5 w-3.5 shrink-0 transition-transform', profileMenuOpen && 'rotate-180')} />
        </button>
        {profileMenuOpen && (
          <>
            <div className="fixed inset-0 z-40" onClick={() => setProfileMenuOpen(false)} aria-hidden="true" />
            <div
              role="menu"
              className="absolute bottom-full left-2 right-2 z-50 mb-1 rounded-md border bg-card p-1 shadow-lg"
            >
              <Link
                to="/account?tab=profile"
                role="menuitem"
                onClick={() => setProfileMenuOpen(false)}
                className="flex items-center gap-2 rounded px-2 py-2 text-xs hover:bg-accent"
              >
                <UserCircle2 className="h-3.5 w-3.5" />
                {t('nav.profile')}
              </Link>
              <Link
                to="/account?tab=general"
                role="menuitem"
                onClick={() => setProfileMenuOpen(false)}
                className="flex items-center gap-2 rounded px-2 py-2 text-xs hover:bg-accent"
              >
                <Settings className="h-3.5 w-3.5" />
                {t('nav.userSettings')}
              </Link>
              {showLegalLink && (
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setProfileMenuOpen(false);
                    setLegalViewerOpen(true);
                  }}
                  className="flex w-full items-center gap-2 rounded px-2 py-2 text-left text-xs hover:bg-accent"
                >
                  <FileText className="h-3.5 w-3.5" />
                  {t('legal.footerLink')}
                </button>
              )}
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  setProfileMenuOpen(false);
                  void logout();
                }}
                className="flex w-full items-center gap-2 rounded px-2 py-2 text-left text-xs text-destructive hover:bg-accent"
              >
                <LogOut className="h-3.5 w-3.5" />
                {t('auth.logout')}
              </button>
            </div>
          </>
        )}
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
          <Button
            variant="outline"
            size="icon"
            onClick={toggleTheme}
            aria-label={t('common.toggleTheme')}
            title={t('common.toggleTheme')}
          >
            {themeDark ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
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
            {renderSidebar(true)}
          </aside>
        </div>
      )}

      {/* Desktop persistent left sidebar */}
      <aside className="hidden md:flex w-64 shrink-0 border-r bg-card flex-col sticky top-0 h-screen">
        {renderSidebar(false)}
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
            {loggingRetentionSubcrumb && (
              <>
                <ChevronRight className="h-3 w-3 shrink-0" aria-hidden="true" />
                <span className="font-medium text-foreground">{t('logging.tabRetention')}</span>
              </>
            )}
          </nav>
        )}
        {children}
      </main>
      <LegalConsentModal />
      <OnboardingModal />
      <TotpModal
        open={Boolean(totpStatus?.enrollment_required) || totpRecoveryPending}
        onOpenChange={() => {}}
        onRecoveryPendingChange={setTotpRecoveryPending}
        mandatory
      />
      <LegalViewerModal
        open={legalViewerOpen}
        onOpenChange={setLegalViewerOpen}
        effectiveLogging={effectiveLogging}
      />
    </div>
  );
}
