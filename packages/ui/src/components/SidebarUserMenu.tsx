import { useNavigate } from '../router'
import { ChevronsUpDown, LogOut, ShieldCheck } from 'lucide-react'
import { Avatar, AvatarFallback, AvatarImage } from './ui/avatar'
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem,
  DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger,
} from './ui/dropdown-menu'
import {
  SidebarMenu, SidebarMenuButton, SidebarMenuItem, useSidebar,
} from './ui/sidebar'
import { useAuthSafe } from '../lib/useAuthSafe'
import { useT } from '../i18n'
import {
  permissionVisible, useIsPlatformAdminSafe, useWorkspaceRoleSafe,
} from '../lib/useWorkspaceRoleSafe'
import { toast } from './toast'
import { applyKitLabelOverrides, useKitLabels } from '../labels/kit-labels'
import {
  initialsOf,
  type UserMenuExtraItem, type UserMenuLabels,
} from './UserMenu'

export interface SidebarUserMenuProps {
  items?: UserMenuExtraItem[]
  logoutRedirect?: string
  /** Copy override (optional): highest priority (prop -> KitLabelsProvider -> built-in Chinese).
   *  When omitted, values come from KitLabelsProvider (built-in Chinese without a Provider),
   *  zero behavior change for existing consumers. */
  labels?: UserMenuLabels
}

// Sidebar footer user card (sidebar-07 NavUser pattern): collapses to an avatar; clicking opens the right panel.
// Shares the items protocol (UserMenuExtraItem) with the header UserMenu; products pass their own account menu items.
export function SidebarUserMenu({ items = [], logoutRedirect = '/login', labels }: SidebarUserMenuProps) {
  // Provider-safe: renders nothing without AuthContext (AppShell does not force hosts to wrap PloykitProvider).
  // useSidebar/useNavigate/permission reads are called before the conditional return so hook order stays stable when the Provider mounts later.
  const { isMobile } = useSidebar()
  const auth = useAuthSafe()
  const navigate = useNavigate()
  const { role, rolePerms } = useWorkspaceRoleSafe()
  const isPlatformAdmin = useIsPlatformAdminSafe()
  // Copy resolution order: prop > KitLabelsProvider > built-in default (same merge as UserMenu).
  const kit = useKitLabels()
  const L = applyKitLabelOverrides(kit, labels)
  const t = useT()
  if (!auth) return null
  const { user, logout } = auth

  // Same visibility rule as the AppShell sidebar and header UserMenu (permissionVisible):
  // always visible without perm/permKey; when role_perms is unknown (old payload / no Provider) permKey items show by default.
  const visibleItems = items.filter((item) =>
    permissionVisible(item, role, rolePerms, isPlatformAdmin))

  const name = user?.display_name || user?.email || ''
  const email = user?.email ?? ''

  const handleLogout = async () => {
    try {
      await logout()
    } catch {
      toast.error(L.logoutFailedToast)
    }
    navigate(logoutRedirect)
  }

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <SidebarMenuButton
                size="lg"
                className="data-open:bg-sidebar-accent data-open:text-sidebar-accent-foreground"
              />
            }
            aria-label={L.userMenuAria}
          >
            <Avatar className="h-8 w-8 rounded-lg">
              {user?.avatar_url ? <AvatarImage src={user.avatar_url} alt={name} /> : null}
              <AvatarFallback className="rounded-lg">{initialsOf(user?.display_name ?? '', email)}</AvatarFallback>
            </Avatar>
            <span className="grid flex-1 text-left text-sm leading-tight">
              <span className="truncate font-medium">{name || t('ui.sidebarUser.signedOut')}</span>
              <span className="truncate text-xs">{email}</span>
            </span>
            <ChevronsUpDown className="ml-auto size-4" />
          </DropdownMenuTrigger>
          <DropdownMenuContent
            className="w-(--anchor-width) min-w-56 rounded-lg"
            side={isMobile ? 'bottom' : 'right'}
            align="end"
            sideOffset={4}
          >
            <DropdownMenuGroup>
              <DropdownMenuLabel className="p-0 font-normal">
                <div className="flex items-center gap-2 px-1 py-1.5 text-left text-sm">
                  <Avatar className="h-8 w-8 rounded-lg">
                    {user?.avatar_url ? <AvatarImage src={user.avatar_url} alt={name} /> : null}
                    <AvatarFallback className="rounded-lg">{initialsOf(user?.display_name ?? '', email)}</AvatarFallback>
                  </Avatar>
                  <span className="grid flex-1 text-left leading-tight">
                    <span className="truncate font-medium">{name || t('ui.sidebarUser.signedOut')}</span>
                    <span className="truncate text-xs">{email}</span>
                  </span>
                </div>
              </DropdownMenuLabel>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            {visibleItems.length > 0 && (
              <DropdownMenuGroup>
                {visibleItems.map((item) => (
                  <DropdownMenuItem
                    key={item.label}
                    variant={item.destructive ? 'destructive' : 'default'}
                    onClick={() => (item.to ? navigate(item.to) : item.onClick?.())}
                  >
                    {item.icon}
                    {item.label}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuGroup>
            )}
            {/* Platform admin entry: same condition and target as the header UserMenu (/admin is handled by each product's routing) */}
            {user?.is_platform_admin && (
              <DropdownMenuGroup>
                <DropdownMenuItem onClick={() => navigate('/admin')}>
                  <ShieldCheck /> {t('ui.sidebarUser.adminConsole')}
                </DropdownMenuItem>
              </DropdownMenuGroup>
            )}
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuItem variant="destructive" onClick={handleLogout}>
                <LogOut /> {L.logout}
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}
