
import { useEffect } from 'react';
import { Link, useLocation, useNavigate } from '../../router';
import type { ReactNode } from 'react';
import {
  Building2,
  CreditCard,
  KeyRound,
  LayoutDashboard,
  Receipt,
  ScrollText,
  Settings,
  ShieldCheck,
  Users,
  Webhook,
} from 'lucide-react';
import { PageLoading } from '../../components/Page';
import { SidebarUserMenu } from '../../components/SidebarUserMenu';
import type { UserMenuExtraItem } from '../../components/UserMenu';
import { Button } from '../../components/ui/button';
import { Separator } from '../../components/ui/separator';
import {
  Breadcrumb, BreadcrumbList, BreadcrumbItem, BreadcrumbPage,
} from '../../components/ui/breadcrumb';
import {
  Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupContent,
  SidebarHeader, SidebarInset, SidebarMenu, SidebarMenuButton, SidebarMenuItem,
  SidebarProvider, SidebarRail, SidebarTrigger,
} from '../../components/ui/sidebar';
import { useAuth } from '@ploykit/hooks';
import { useT } from '../../i18n';

export interface AdminNavItem {
  to: string;
  /** i18n key (admin.shell.nav.*), resolved via t() at render time; when labelText is passed use it directly */
  label: string;
  /** Literal label for product-defined admin pages (avoids forcing products to add keys to framework i18n) */
  labelText?: string;
  icon: ReactNode;
}

const NAV: AdminNavItem[] = [
  {
    to: '/admin/overview',
    label: 'admin.shell.nav.overview',
    icon: <LayoutDashboard size={16} aria-hidden="true" />,
  },
  {
    to: '/admin/users',
    label: 'admin.shell.nav.users',
    icon: <Users size={16} aria-hidden="true" />,
  },
  {
    to: '/admin/workspaces',
    label: 'admin.shell.nav.workspaces',
    icon: <Building2 size={16} aria-hidden="true" />,
  },
  {
    to: '/admin/plans',
    label: 'admin.shell.nav.plans',
    icon: <CreditCard size={16} aria-hidden="true" />,
  },
  {
    to: '/admin/orders',
    label: 'admin.shell.nav.orders',
    icon: <Receipt size={16} aria-hidden="true" />,
  },
  {
    to: '/admin/webhook-deliveries',
    label: 'admin.shell.nav.webhooks',
    icon: <Webhook size={16} aria-hidden="true" />,
  },

  {
    to: '/admin/sso',
    label: 'admin.shell.nav.sso',
    icon: <KeyRound size={16} aria-hidden="true" />,
  },
  {
    to: '/admin/audit',
    label: 'admin.shell.nav.audit',
    icon: <ScrollText size={16} aria-hidden="true" />,
  },

  {
    to: '/admin/settings',
    label: 'admin.shell.nav.settings',
    icon: <Settings size={16} aria-hidden="true" />,
  },
];

function isActive(pathname: string, item: AdminNavItem): boolean {
  return pathname === item.to || pathname.startsWith(item.to + '/');
}

export interface AdminShellProps {
  children: ReactNode;

  productPath?: string;

  loginPath?: string;

  /** Account menu items for the user panel (the same set as the product shell AppShell's userMenuItems) */
  userMenuItems?: UserMenuExtraItem[];

  /**
   * Sidebar main navigation items; omitted = the built-in nine full admin-console items (full products like
   * example keep their behavior). When passed, replaces the built-in NAV (pass [] to render no built-in items);
   * extraNav is still appended after it. Slim products (such as app.Site) use it to expose only the admin
   * pages they actually mount.
   */
  navItems?: AdminNavItem[];

  /** Sidebar items for product-defined admin pages (e.g. content/blog); omitted = the existing nine unchanged */
  extraNav?: AdminNavItem[];
}

export function AdminShell({
  children,
  productPath = '/app',
  loginPath = '/login',
  userMenuItems,
  navItems,
  extraNav,
}: AdminShellProps) {
  const { user, loading } = useAuth();
  const { pathname, search } = useLocation();
  const navigate = useNavigate();
  const t = useT();

  // Unauthenticated redirect: the old implementation used react-router's <Navigate replace state>;
  // the adapter layer does not export <Navigate>, so use a useEffect with useNavigate for equivalent behavior
  // (replace semantics and state.from passthrough are both preserved).
  const shouldRedirect = !loading && !user;
  useEffect(() => {
    if (!shouldRedirect) return;
    if (pathname === loginPath) return; // Already on the sign-in page: prevent a repeated navigation loop
    navigate({ to: loginPath, replace: true, state: { from: `${pathname}${search}` } });
  }, [shouldRedirect, loginPath, pathname, search, navigate]);

  if (loading) {
    return (
      <div className="flex min-h-svh items-center justify-center">
        <PageLoading />
      </div>
    );
  }

  if (!user) {
    return null;
  }

  const baseNav = navItems ?? NAV;
  const nav = extraNav && extraNav.length > 0 ? [...baseNav, ...extraNav] : baseNav;
  const navLabel = (item: AdminNavItem) => item.labelText ?? t(item.label);
  const activeItem = nav.find((item) => isActive(pathname, item));

  return (
    <SidebarProvider>
      <Sidebar collapsible="icon">
        <SidebarHeader>
          {/* Brand (admin console has no workspace context, so the sidebar header does not place WorkspaceSwitcher) */}
          <div className="flex items-center gap-2 px-2 pb-1 pt-1 group-data-[collapsible=icon]:justify-center">
            <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary">
              <ShieldCheck size={16} aria-hidden="true" />
            </span>
            <span className="text-sm font-semibold text-foreground group-data-[collapsible=icon]:hidden">
              {t('admin.shell.brand')}
            </span>
          </div>
        </SidebarHeader>
        <SidebarContent>
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                {nav.map((item) => {
                  const active = isActive(pathname, item);
                  return (
                    <SidebarMenuItem key={item.to}>
                      <SidebarMenuButton
                        isActive={active}
                        aria-current={active ? 'page' : undefined}
                        tooltip={navLabel(item)}
                        render={<Link to={item.to} />}
                      >
                        {item.icon}
                        <span className="truncate">{navLabel(item)}</span>
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  );
                })}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        </SidebarContent>
        <SidebarFooter>
          {/* Same as the product shell: the user panel renders the same account menu items passed by the product;
            * the admin console / sign-out entries come from SidebarUserMenu itself. */}
          <SidebarUserMenu logoutRedirect={loginPath} items={userMenuItems} />
        </SidebarFooter>
        <SidebarRail />
      </Sidebar>
      <SidebarInset>
        {/* Top bar spec matches AppShell (h-16 / collapsed h-12); keep the escape hatch back to the product on the right */}
        <header className="flex h-16 shrink-0 items-center gap-2 transition-[width,height] ease-linear group-has-data-[collapsible=icon]/sidebar-wrapper:h-12">
          <div className="flex items-center gap-2 px-4">
            <SidebarTrigger className="-ml-1" />
            <Separator
              orientation="vertical"
              className="data-[orientation=vertical]:h-4"
            />
            {activeItem && (
              <Breadcrumb>
                <BreadcrumbList>
                  <BreadcrumbItem>
                    <BreadcrumbPage>{navLabel(activeItem)}</BreadcrumbPage>
                  </BreadcrumbItem>
                </BreadcrumbList>
              </Breadcrumb>
            )}
          </div>
          <div className="flex-1" />
        </header>
        <div className="flex-1 overflow-auto p-4 lg:p-6">{children}</div>
      </SidebarInset>
    </SidebarProvider>
  );
}
