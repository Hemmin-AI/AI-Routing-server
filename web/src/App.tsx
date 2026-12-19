import { createBrowserRouter, Navigate, Route, RouterProvider, Routes } from 'react-router-dom';
import { AuthProvider, useAuth } from '@/context/AuthContext';
import { Layout } from '@/components/Layout';
import { AuthPage } from '@/pages/AuthPage';
import { DashboardPage } from '@/pages/DashboardPage';
import { ApiKeysPage } from '@/pages/ApiKeysPage';
import { UsageLogsPage } from '@/pages/UsageLogsPage';
import { AccountSecurityPage } from '@/pages/AccountSecurityPage';
import { AdminOverviewPage } from '@/pages/AdminOverviewPage';
import { ProvidersPage } from '@/pages/ProvidersPage';
import { VirtualModelsPage } from '@/pages/VirtualModelsPage';
import { PolicyGroupsPage } from '@/pages/PolicyGroupsPage';
import { UsersPage } from '@/pages/UsersPage';
import { SystemSettingsPage } from '@/pages/SystemSettingsPage';
import { AdminLogsPage } from '@/pages/AdminLogsPage';
import { AuditLogsPage } from '@/pages/AuditLogsPage';
import { LoggingPolicyPage } from '@/pages/LoggingPolicyPage';
import { LegalDocumentsPage } from '@/pages/LegalDocumentsPage';
import { AuthSecurityPage } from '@/pages/AuthSecurityPage';
import { RoutingPolicyPage } from '@/pages/RoutingPolicyPage';
import { PlaygroundPage } from '@/pages/PlaygroundPage';
import { ConnectGuidePage } from '@/pages/ConnectGuidePage';

function AppRoutes() {
  const { loading, user, isAdmin } = useAuth();

  if (loading) {
    return <div className="min-h-screen flex items-center justify-center text-sm text-muted-foreground">Loading...</div>;
  }

  if (!user) {
    return <AuthPage />;
  }

  return (
    <Layout>
      <Routes>
        <Route path="/" element={<DashboardPage />} />
        <Route path="/keys" element={<ApiKeysPage />} />
        <Route path="/logs" element={<UsageLogsPage />} />
        <Route path="/account" element={<AccountSecurityPage />} />
        <Route path="/playground" element={<PlaygroundPage />} />
        <Route path="/connect" element={<ConnectGuidePage />} />

        {isAdmin && (
          <>
            <Route path="/admin" element={<AdminOverviewPage />} />
            <Route path="/admin/providers" element={<ProvidersPage />} />
            <Route path="/admin/models" element={<VirtualModelsPage />} />
            <Route path="/admin/playground" element={<Navigate to="/playground" replace />} />
            <Route path="/admin/routing" element={<RoutingPolicyPage />} />
            <Route path="/admin/groups" element={<PolicyGroupsPage />} />
            <Route path="/admin/users" element={<UsersPage />} />
            <Route path="/admin/logs" element={<AdminLogsPage />} />
            <Route path="/admin/audit" element={<AuditLogsPage />} />
            <Route path="/admin/invites" element={<UsersPage initialTab="invites" />} />
            <Route path="/admin/logging" element={<LoggingPolicyPage />} />
            <Route path="/admin/legal" element={<LegalDocumentsPage />} />
            <Route path="/admin/auth" element={<AuthSecurityPage />} />
            <Route path="/admin/settings" element={<SystemSettingsPage />} />
          </>
        )}

        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </Layout>
  );
}

const router = createBrowserRouter([
  {
    path: '*',
    element: <AppRoutes />,
  },
]);

export default function App() {
  return (
    <AuthProvider>
      <RouterProvider router={router} />
    </AuthProvider>
  );
}
