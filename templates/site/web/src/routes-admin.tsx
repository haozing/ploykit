import { type ReactNode } from 'react';
import { Navigate, useParams } from '@tanstack/react-router';
import { OverviewPage } from '@ploykit/ui/pages/admin/OverviewPage';
import { UsersPage } from '@ploykit/ui/pages/admin/UsersPage';
import { UserDetailPage } from '@ploykit/ui/pages/admin/UserDetailPage';
import { AuditPage } from '@ploykit/ui/pages/admin/AuditPage';
import { AdminSettingsPage } from '@ploykit/ui/pages/admin/AdminSettingsPage';
import {
  ContentAdminEditor,
  ContentAdminList,
  ContentAdminNew,
} from '@ploykit/ui/pages/admin/ContentAdminPage';
import { AdminConsole } from './shell';

/**
 * Admin console routes (CSR, platform admins only). Only the MountCore surface
 * of app.Site is exposed — no workspaces, plans, orders, webhooks or SSO pages.
 */

function adminPage(children: ReactNode) {
  return <AdminConsole>{children}</AdminConsole>;
}

export function AdminIndex() {
  return (
    <AdminConsole>
      <Navigate to="/admin/overview" replace />
    </AdminConsole>
  );
}

export function AdminOverview() {
  return adminPage(<OverviewPage workspacesEnabled={false} announcementEnabled={false} />);
}

export function AdminUsers() {
  return adminPage(<UsersPage impersonatePath="/" />);
}

export function AdminUserDetail() {
  return adminPage(<UserDetailPage />);
}

export function AdminAudit() {
  return adminPage(<AuditPage />);
}

export function AdminSettings() {
  return adminPage(<AdminSettingsPage signupEnabled={false} />);
}

export function AdminContentList() {
  const { collection = '' } = useParams({ strict: false }) as { collection?: string };
  const adminPath = `/admin/content/${collection}`;
  return adminPage(<ContentAdminList collection={collection} adminPath={adminPath} />);
}

export function AdminContentNew() {
  const { collection = '' } = useParams({ strict: false }) as { collection?: string };
  const adminPath = `/admin/content/${collection}`;
  return adminPage(<ContentAdminNew collection={collection} adminPath={adminPath} />);
}

export function AdminContentEditor() {
  const { collection = '' } = useParams({ strict: false }) as { collection?: string };
  const adminPath = `/admin/content/${collection}`;
  return adminPage(<ContentAdminEditor collection={collection} adminPath={adminPath} />);
}
