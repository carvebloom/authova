import { Navigate, Outlet, Route, Routes, useLocation } from 'react-router-dom'
import { useSession } from '../features/session/useSession'
import { FullScreenError, FullScreenLoading, Loading } from '../shared/components/States'
import { ConsoleShell } from '../layout/ConsoleShell'
import { LoginPage } from '../features/auth/LoginPage'
import { AppsPage } from '../features/apps/AppsPage'
import { AppLayout } from '../features/apps/AppLayout'
import { OverviewTab } from '../features/apps/OverviewTab'
import { lazy, Suspense } from 'react'

const Dashboard = lazy(() =>
  import('../features/operations/Dashboard').then((m) => ({ default: m.Dashboard })),
)
const OrganizationsPage = lazy(() =>
  import('../features/organizations/OrganizationsPage').then((module) => ({
    default: module.OrganizationsPage,
  })),
)
const AgentsTab = lazy(() =>
  import('../features/agents/AgentsTab').then((module) => ({ default: module.AgentsTab })),
)

const UsersTab = lazy(() =>
  import('../features/users/UsersTab').then((m) => ({ default: m.UsersTab })),
)
const UserDetailPage = lazy(() =>
  import('../features/users/UserDetailPage').then((m) => ({ default: m.UserDetailPage })),
)
const ClientsTab = lazy(() =>
  import('../features/clients/ClientsTab').then((m) => ({ default: m.ClientsTab })),
)
const ConnectionsTab = lazy(() =>
  import('../features/connections/ConnectionsTab').then((m) => ({ default: m.ConnectionsTab })),
)
const PlatformOperatorsPage = lazy(() =>
  import('../features/operators/PlatformOperatorsPage').then((m) => ({
    default: m.PlatformOperatorsPage,
  })),
)
const AuditTab = lazy(() =>
  import('../features/audit/AuditTab').then((m) => ({ default: m.AuditTab })),
)
const AppSettingsTab = lazy(() =>
  import('../features/apps/AppSettingsTab').then((m) => ({ default: m.AppSettingsTab })),
)

function RequireAuth() {
  const { status, bootstrapError, retryBootstrap } = useSession()
  const location = useLocation()
  if (status === 'loading') return <FullScreenLoading />
  if (status === 'unavailable') {
    return <FullScreenError error={bootstrapError} onRetry={retryBootstrap} />
  }
  if (status === 'anonymous') {
    return <Navigate to="/login" state={{ from: location.pathname }} replace />
  }
  return <Outlet />
}

function NotFound() {
  return (
    <div className="empty">
      <p className="empty-title">页面不存在</p>
      <p className="empty-hint">
        <a className="table-link" href="#/apps">
          返回应用列表
        </a>
      </p>
    </div>
  )
}

export default function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route element={<RequireAuth />}>
        <Route element={<ConsoleShell />}>
          <Route
            element={
              <Suspense fallback={<Loading />}>
                <Outlet />
              </Suspense>
            }
          >
            <Route path="/" element={<Navigate to="/dashboard" replace />} />
            <Route path="/dashboard" element={<Dashboard />} />
            <Route path="/apps" element={<AppsPage />} />
            <Route path="/organizations/:orgId?" element={<OrganizationsPage />} />
            <Route path="/platform/operators" element={<PlatformOperatorsPage />} />
            <Route path="/apps/:appId" element={<AppLayout />}>
              <Route index element={<OverviewTab />} />
              <Route path="settings" element={<AppSettingsTab />} />
              <Route path="clients" element={<ClientsTab />} />
              <Route path="users" element={<UsersTab />} />
              <Route path="users/:userId" element={<UserDetailPage />} />
              <Route path="connections" element={<ConnectionsTab />} />
              <Route path="agents" element={<AgentsTab />} />
              <Route path="audit" element={<AuditTab />} />
            </Route>
            <Route path="*" element={<NotFound />} />
          </Route>
        </Route>
      </Route>
    </Routes>
  )
}
