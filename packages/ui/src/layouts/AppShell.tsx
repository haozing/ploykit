
import { useLocation, useNavigate } from '../router'
import { useEffect, type ReactNode } from 'react'
import { FolderKanban } from 'lucide-react'
import { useT } from '../i18n'
import {
  permissionVisible, useIsPlatformAdminSafe, useWorkspaceRoleSafe, type Perm,
} from '../lib/useWorkspaceRoleSafe'
import {
  Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupContent,
  SidebarGroupLabel, SidebarHeader, SidebarInset, SidebarMenu, SidebarMenuButton, SidebarMenuItem,
  SidebarProvider, SidebarRail, SidebarTrigger, useSidebar,
} from '../components/ui/sidebar'
import {
  Breadcrumb, BreadcrumbList, BreadcrumbItem, BreadcrumbPage, BreadcrumbSeparator,
} from '../components/ui/breadcrumb'
import { Separator } from '../components/ui/separator'
import { UserMenu, type UserMenuExtraItem } from '../components/UserMenu'
import { SidebarUserMenu } from '../components/SidebarUserMenu'
import { ImpersonationBanner } from '../components/ImpersonationBanner'

// The stock SidebarProvider only writes the sidebar_state cookie without reading it (written for SSR frameworks to pass defaultOpen back).
// CSR products read it back at the composition layer to keep collapsed state across sessions (P2-17, lifted here since the stock mirror).
function readSidebarCookieOpen(): boolean {
  if (typeof document === 'undefined') return true // SSR-safe
  return !document.cookie.split('; ').includes('sidebar_state=false')
}

// Defensive read of the workspace role and effective permission set (Provider-safe): the definition was lifted to
// lib/useWorkspaceRoleSafe, shared by the sidebar and user panel menus (UserMenu / SidebarUserMenu) as
// one implementation and one visibility predicate, avoiding semantic drift between the two. Rule summary: without a Provider, role /
// rolePerms are undefined -- perm-only items hide, normal items show; when rolePerms is unknown (old payload without
// role_perms / no Provider) permKey items show by default (backwards compatible).

export interface NavItem {
  path: string
  label: string

  icon?: ReactNode

  /** Minimum role requirement (owner/admin), filtered via useWorkspace().current.role; visible to everyone by default. */
  perm?: Perm

  /** Fine-grained permission key (e.g. 'billing:read'), filtered by the useWorkspace().current.role_perms set:
   *  role_perms known and lacking the key -> hide; unknown (old payload / no Provider) -> show by default (backwards compatible).
   *  owner is not special-cased -- the backend gives owner the full catalog in role_perms, so set containment makes it visible.
   *  When declared together with perm, both must be satisfied. */
  permKey?: string
}

/** Sidebar nav group with a group label (rendered after flat nav items, e.g. the "Workspace" group). */
export interface AppShellNavGroup {
  group: string
  items: NavItem[]
}

export interface AppShellProps {
  children: ReactNode
  nav?: NavItem[]
  brand?: string

  /** Brand graphic (sidebar header, square mark works best, h-7 with auto width); laid out horizontally with the brand text. */
  logo?: string
  /** Dark variant, toggled via prefers-color-scheme -- pass only when the app theme follows the system;
   *  apps with a fixed light theme should not pass it (otherwise dark-system users get the dark variant on a light background). */
  logoDark?: string

  /** Sidebar header slot: when provided, replaces the whole default logo+brand block (typical: WorkspaceSwitcher,
   *  the sidebar-07 "workspace switcher as sidebar header" shape). */
  sidebarHeader?: ReactNode

  /** Grouped navigation (with SidebarGroupLabel, rendered after flat nav items; perm/permKey filtering uses the current
   *  workspace role and role_perms, sharing the same visibility rule as flat nav). */
  navGroups?: AppShellNavGroup[]

  /** Content slot rendered between the flat nav and the nav groups — for
   *  interaction-dense custom lists (e.g. project navigations with row
   *  actions) that the pure path/label/icon nav protocol cannot host.
   *  Collapsible semantics are the consumer's responsibility, same as
   *  sidebarFooter. */
  sidebarMiddle?: ReactNode

  sidebarFooter?: ReactNode

  headerRight?: ReactNode

  /** User menu position: 'header' (default, top-bar avatar) | 'sidebar-footer' (sidebar footer user card +
   *  right-side popup panel; the header no longer renders UserMenu -- sidebar-07 NavUser shape). */
  userMenu?: 'header' | 'sidebar-footer'

  /** Custom items for the userMenu panel (both positions apply; with 'header' they are appended after "Account settings"). */
  userMenuItems?: UserMenuExtraItem[]

  breadcrumbTail?: string | null

  settingsContent?: ReactNode
  /** Path prefixes that switch the sidebar to settingsContent (default /settings,
   *  /account; matched on segment boundaries). */
  settingsBasePaths?: string[]
}

const DEFAULT_SETTINGS_BASE_PATHS = ['/settings', '/account']

function isPathActive(pathname: string, path: string): boolean {
  return pathname === path || pathname.startsWith(path.endsWith('/') ? path : path + '/')
}

export function AppShell(props: AppShellProps) {
  return (
    <SidebarProvider defaultOpen={readSidebarCookieOpen()}>
      <AppShellFrame {...props} />
    </SidebarProvider>
  )
}

function AppShellFrame({
  children, nav, brand, logo, logoDark, sidebarHeader, navGroups, sidebarMiddle, sidebarFooter, headerRight, userMenu = 'header', userMenuItems, breadcrumbTail = null, settingsContent, settingsBasePaths = DEFAULT_SETTINGS_BASE_PATHS,
}: AppShellProps) {
  const location = useLocation()
  const navigate = useNavigate()
  const { setOpenMobile } = useSidebar()
  const { role, rolePerms } = useWorkspaceRoleSafe()
  const isPlatformAdmin = useIsPlatformAdminSafe()
  const t = useT() // i18n (plan B): default nav items / logo alt come from the dictionary; nav label prop takes precedence

  // Close the mobile drawer whenever the route changes (navigation item click,
  // browser back/forward or programmatic navigation).
  useEffect(() => {
    setOpenMobile(false)
  }, [location.pathname, setOpenMobile])

  // Do not hijack Ctrl/Cmd+B when an input has focus (P3-1, lifted here since the stock mirror):
  // intercept shortcuts on editable targets in the capture phase, blocking the stock SidebarProvider's global listener.
  useEffect(() => {
    const guard = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.key.toLowerCase() !== 'b') return
      const t = e.target as HTMLElement | null
      if (t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.isContentEditable)) {
        e.stopImmediatePropagation()
      }
    }
    window.addEventListener('keydown', guard, true)
    return () => window.removeEventListener('keydown', guard, true)
  }, [])

  const items = nav ?? [
    { path: '/app', label: t('app.shell.navOverview'), icon: <FolderKanban size={17} aria-hidden="true" /> },
  ]
  const flatItems: NavItem[] = [
    ...items,
    ...(navGroups?.flatMap((g) => g.items) ?? []),
  ]
  const isSettingsMode =
    settingsContent !== undefined &&
    settingsBasePaths.some((base) => isPathActive(location.pathname, base))
  // Match on a segment boundary (not raw startsWith: /app must not swallow
  // /app/projects) and prefer an exact match, then the longest prefix.
  const matched = flatItems.filter((item) => isPathActive(location.pathname, item.path))
  const selected: NavItem | undefined = isSettingsMode
    ? undefined
    : (matched.find((item) => item.path === location.pathname) ??
      matched.slice().sort((a, b) => b.path.length - a.path.length)[0])

  // Flat nav and navGroups share lib/useWorkspaceRoleSafe.permissionVisible's
  // rule (identical to the user panel menu): perm role gate + permKey set gate -- when rolePerms
  // is known and lacking the key -> hide; unknown (old payload / no Provider) -> show by default, backwards compatible.
  const isNavVisible = (item: NavItem): boolean =>
    permissionVisible(item, role, rolePerms, isPlatformAdmin)

  const renderNavItem = (item: NavItem) => {
    const active = selected?.path === item.path
    return (
      <SidebarMenuItem key={item.path}>
        <SidebarMenuButton
          isActive={active}
          aria-current={active ? 'page' : undefined}
          tooltip={item.label}
          onClick={() => {
            navigate(item.path)
            setOpenMobile(false)
          }}
        >
          {item.icon}
          <span className="truncate">{item.label}</span>
        </SidebarMenuButton>
      </SidebarMenuItem>
    )
  }

  return (
    <>
      <Sidebar collapsible="icon">
        <SidebarHeader>
          {sidebarHeader ?? (
            <div className="flex items-center gap-2 px-2 pb-1 pt-1 group-data-[collapsible=icon]:justify-center">
              {logo && (
                <picture>
                  <source media="(prefers-color-scheme: dark)" srcSet={logoDark ?? logo} />
                  <img
                    src={logo}
                    alt={t('app.shell.logoAlt', { brand: brand ?? 'App' })}
                    className="h-7 w-auto group-data-[collapsible=icon]:w-7 group-data-[collapsible=icon]:object-contain"
                  />
                </picture>
              )}
              <div className="text-lg font-bold text-foreground group-data-[collapsible=icon]:hidden">
                {brand ?? 'App'}
              </div>
            </div>
          )}
        </SidebarHeader>
        <SidebarContent>
          {isSettingsMode ? (
            settingsContent
          ) : (
            <>
              <SidebarGroup>
                <SidebarGroupContent>
                  <SidebarMenu>{items.filter(isNavVisible).map(renderNavItem)}</SidebarMenu>
                </SidebarGroupContent>
              </SidebarGroup>
              {sidebarMiddle !== undefined && (
                <SidebarGroup>
                  <SidebarGroupContent>{sidebarMiddle}</SidebarGroupContent>
                </SidebarGroup>
              )}
              {navGroups?.map((group) => {
                // Visibility uniformly goes through isNavVisible (perm role gate + permKey set gate, same rule as flat nav)
                const visible = group.items.filter(isNavVisible)
                if (visible.length === 0) return null
                return (
                  <SidebarGroup key={group.group}>
                    <SidebarGroupLabel>{group.group}</SidebarGroupLabel>
                    <SidebarGroupContent>
                      <SidebarMenu>{visible.map(renderNavItem)}</SidebarMenu>
                    </SidebarGroupContent>
                  </SidebarGroup>
                )
              })}
            </>
          )}
        </SidebarContent>
        <SidebarFooter
          className={
            // In sidebar-footer mode the user card collapses to an avatar when folded (SidebarUserMenu handles it),
            // only custom footer content stays hidden when folded -- handled by the wrapper above.
            userMenu === 'sidebar-footer'
              ? undefined
              : 'group-data-[collapsible=icon]:hidden'
          }
        >
          {sidebarFooter}
          {userMenu === 'sidebar-footer' && (
            <SidebarUserMenu items={userMenuItems} />
          )}
        </SidebarFooter>
        <SidebarRail />
      </Sidebar>
      <SidebarInset>
        {/* Impersonation session warning bar (ADR 0008): when impersonated_by is non-empty, always shown at the very
          * top of the content area; no exit button -- exit is controlled by the initiating admin. */}
        <ImpersonationBanner />
        {/* Top bar (official sidebar blueprint): h-16, drops to h-12 when the sidebar is collapsed, borderless;
          * trigger and breadcrumb share a group, separated by a sidebar-07-style vertical divider. */}
        <header className="flex h-16 shrink-0 items-center gap-2 transition-[width,height] ease-linear group-has-data-[collapsible=icon]/sidebar-wrapper:h-12">
          <div className="flex items-center gap-2 px-4">
            <SidebarTrigger className="-ml-1" />
            {/* Breadcrumb: the matched nav/navGroups item is level one (rendered even without breadcrumbTail);
              * secondary layouts such as SettingsShell append levels via props.breadcrumbTail. */}
            {(selected || breadcrumbTail !== null) ? (
              <>
                <Separator
                  orientation="vertical"
                  className="data-[orientation=vertical]:h-4"
                />
                <Breadcrumb>
                  <BreadcrumbList>
                    {selected && (
                      <>
                        <BreadcrumbItem>
                          <BreadcrumbPage>{selected.label}</BreadcrumbPage>
                        </BreadcrumbItem>
                        {breadcrumbTail !== null && breadcrumbTail !== selected.label && (
                          <BreadcrumbSeparator />
                        )}
                      </>
                    )}
                    {breadcrumbTail !== null && breadcrumbTail !== selected?.label && (
                      <BreadcrumbItem>
                        <BreadcrumbPage>{breadcrumbTail}</BreadcrumbPage>
                      </BreadcrumbItem>
                    )}
                  </BreadcrumbList>
                </Breadcrumb>
              </>
            ) : null}
          </div>
          <div className="flex-1" />
          <div className="flex items-center gap-2 px-4">
            {headerRight}
            {userMenu !== 'sidebar-footer' && <UserMenu items={userMenuItems} />}
          </div>
        </header>
        {/* P3-23: no longer nests <main> -- SidebarInset is already the <main> landmark, and the document tree
          * must have a single main (nested double main violates landmark uniqueness). Scroll responsibility is
          * unchanged: this element is still the overflow-auto scroll container (the reference for SettingsShell's
          * sticky, see its aside comment), while the semantic landmark belongs to SidebarInset. */}
        <div className="flex-1 overflow-auto p-6">{children}</div>
      </SidebarInset>
    </>
  )
}
