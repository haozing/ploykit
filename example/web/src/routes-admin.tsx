import { Navigate } from '@tanstack/react-router';
import { AdminShell } from '@ploykit/ui/pages/admin/AdminShell';
import { AdminComplianceCard } from '@ploykit/ui/pages/admin/AdminComplianceCard';
import { OverviewPage } from '@ploykit/ui/pages/admin/OverviewPage';
import { UsersPage } from '@ploykit/ui/pages/admin/UsersPage';
import { UserDetailPage } from '@ploykit/ui/pages/admin/UserDetailPage';
import { WorkspacesPage } from '@ploykit/ui/pages/admin/WorkspacesPage';
import { WorkspaceDetailPage } from '@ploykit/ui/pages/admin/WorkspaceDetailPage';
import { OrdersPage } from '@ploykit/ui/pages/admin/OrdersPage';
import { PlansPage } from '@ploykit/ui/pages/admin/PlansPage';
import { WebhookDeliveriesPage } from '@ploykit/ui/pages/admin/WebhookDeliveriesPage';
import { AuditPage } from '@ploykit/ui/pages/admin/AuditPage';
import { SSOPage } from '@ploykit/ui/pages/admin/SSOPage';
import { AdminSettingsPage } from '@ploykit/ui/pages/admin/AdminSettingsPage';
import { RequirePlatformAdmin, userPanelItems } from './shell';
import { BookOpen } from 'lucide-react';
import { NavVisibilityCard } from './pages/admin/NavVisibilityCard';
import { BlogAdminList, BlogAdminNew, BlogAdminEditor } from './pages/admin/BlogAdmin';

/**
 * 平台管理控制台：一个 chunk，只有平台管理员会下载。
 *
 * 分成独立 chunk 的理由不是体积而是受众：管理台是运维面，产品普通用户
 * 一辈子不会打开它。把 9 个管理页挂在首页的下载路径上，等于让每个访客
 * 为一把自己打不开的门付流量。
 */

function adminPage(children: React.ReactNode) {
  return (
    <RequirePlatformAdmin>
      <AdminShell
        productPath="/app"
        loginPath="/login"
        userMenuItems={userPanelItems}
        extraNav={[
          { to: '/admin/blog', label: 'blog', labelText: '博客', icon: <BookOpen size={16} aria-hidden="true" /> },
        ]}
      >
        {children}
      </AdminShell>
    </RequirePlatformAdmin>
  );
}

export function AdminIndex() {
  return (
    <RequirePlatformAdmin>
      <Navigate to="/admin/overview" replace />
    </RequirePlatformAdmin>
  );
}

export function AdminOverview() {
  return adminPage(<OverviewPage />);
}

export function AdminUsers() {
  return adminPage(<UsersPage impersonatePath="/app" />);
}

export function AdminUserDetail() {
  return adminPage(<UserDetailPage />);
}

export function AdminWorkspaces() {
  return adminPage(<WorkspacesPage />);
}

export function AdminWorkspaceDetail() {
  return adminPage(<WorkspaceDetailPage />);
}

export function AdminOrders() {
  return adminPage(<OrdersPage />);
}

export function AdminWebhookDeliveries() {
  return adminPage(<WebhookDeliveriesPage />);
}

export function AdminAudit() {
  return adminPage(<AuditPage />);
}

export function AdminPlans() {
  return adminPage(<PlansPage />);
}

export function AdminSSO() {
  return adminPage(<SSOPage />);
}

export function AdminSettings() {
  // children 缝（shuijing 2026-10-25 批）：产品卡渲染在框架卡之后，
  // 共用同一页；菜单显隐是产品壳的事，框架页没有它的专属卡。
  return adminPage(
    <AdminSettingsPage>
      <NavVisibilityCard />
      {/* LC-9 合规对账卡：自拉 GET /api/admin/legal/compliance，与 NavVisibilityCard
          同款经 children 缝挂载；LegalAndPrivacySection 不在 example 挂载（plan §9 boundary）。 */}
      <AdminComplianceCard />
    </AdminSettingsPage>,
  );
}

export function AdminBlog() {
  return adminPage(<BlogAdminList />);
}

export function AdminBlogNew() {
  return adminPage(<BlogAdminNew />);
}

export function AdminBlogEditor() {
  return adminPage(<BlogAdminEditor />);
}
