import { useNavigate } from '../router'
import type { ReactNode } from 'react'
import { LogOut, Settings, ShieldCheck } from 'lucide-react'
import { Avatar, AvatarFallback, AvatarImage } from './ui/avatar'
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem,
  DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger,
} from './ui/dropdown-menu'
import { useAuthSafe } from '../lib/useAuthSafe'
import { applyKitLabelOverrides, useKitLabels } from '../labels/kit-labels'
import { t, useT } from '../i18n'
import {
  permissionVisible, useIsPlatformAdminSafe, useWorkspaceRoleSafe, type Perm,
} from '../lib/useWorkspaceRoleSafe'
import { toast } from './toast'

export interface UserMenuExtraItem {
  label: string
  onClick?: () => void
  to?: string
  icon?: ReactNode
  destructive?: boolean
  /** Minimum workspace role (owner/admin); hidden when the current role does not satisfy it. */
  perm?: Perm
  /** Fine-grained permission key (e.g. 'billing:read') resolved against the workspace's
   *  effective role_perms. Unknown permission set (legacy payload / no Provider) → visible
   *  (backward compatible, same rule as AppShell's NavItem). */
  permKey?: string
}

/** Optional copy overrides — defaults come from the i18n dictionary (en by
 *  default, zh optional). No i18n system is imposed on consumers; they wire
 *  their own translation function. */
export interface UserMenuLabels {
  accountSettings?: string
  logout?: string
  userMenuAria?: string
  logoutFailedToast?: string
}

// Compatibility export (no in-package consumers; the component actually uses the kit-labels override chain): values come from the i18n dictionary
// default language (read at module load, 'en'). For runtime rendering rely on useT/KitLabelsProvider.
export const DEFAULT_USER_MENU_LABELS = {
  accountSettings: t('ui.userMenu.accountSettings'),
  logout: t('ui.userMenu.logout'),
  userMenuAria: t('ui.userMenu.userMenuAria'),
  logoutFailedToast: t('ui.userMenu.logoutFailedToast'),
} satisfies Required<UserMenuLabels>

export interface UserMenuProps {

  items?: UserMenuExtraItem[]

  logoutRedirect?: string

  /** Copy override (optional): highest priority (prop -> KitLabelsProvider -> built-in Chinese).
   *  When omitted, values come from KitLabelsProvider (built-in Chinese without a Provider),
   *  zero behavior change for existing consumers. */
  labels?: UserMenuLabels
}

export function initialsOf(name: string, email: string): string {
  const src = name.trim() || email.trim()
  if (!src) return '?'
  const parts = src.split(/[\s@._-]+/).filter(Boolean)
  return parts.slice(0, 2).map((p) => p[0]?.toUpperCase() ?? '').join('') || src.slice(0, 2).toUpperCase()
}

export function UserMenu({ items = [], logoutRedirect = '/login', labels }: UserMenuProps) {
  // Provider-safe: renders nothing without AuthContext (AppShell does not force hosts to wrap PloykitProvider).
  // useNavigate / permission reads are called before the conditional return so hook order stays stable when the Provider mounts later.
  const auth = useAuthSafe()
  const navigate = useNavigate()
  const { role, rolePerms } = useWorkspaceRoleSafe()
  const isPlatformAdmin = useIsPlatformAdminSafe()
  // Copy resolution order: prop > KitLabelsProvider > built-in default. useKitLabels without a
  // Provider returns the defaults, so per-key override (skip undefined, matching the Provider merge
  // semantics) is the three-layer fallback; backwards compatible: existing labels prop consumers unchanged.
  const kit = useKitLabels()
  const L = applyKitLabelOverrides(kit, labels)
  const t = useT()
  if (!auth) return null
  const { user, logout } = auth

  // Same visibility rule as the AppShell sidebar (lib/useWorkspaceRoleSafe.permissionVisible):
  // always visible without perm/permKey; perm gates by role; permKey does set containment against known role_perms;
  // when role_perms is unknown (old payload / no Provider) permKey items show by default.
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
    <DropdownMenu>
      <DropdownMenuTrigger
        className="flex items-center gap-2 rounded-md px-2 py-1.5 text-sm text-muted-foreground
                   transition-colors hover:bg-accent hover:text-accent-foreground
                   aria-expanded:bg-accent"
        aria-label={L.userMenuAria}
      >
        <Avatar size="sm">
          {user?.avatar_url ? <AvatarImage src={user.avatar_url} alt={name} /> : null}
          <AvatarFallback>{initialsOf(user?.display_name ?? '', email)}</AvatarFallback>
        </Avatar>
        <span className="hidden max-w-40 truncate md:inline">{name || t('ui.userMenu.signedOut')}</span>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        <DropdownMenuGroup>
          <DropdownMenuLabel className="p-0 font-normal">
            <div className="flex flex-col px-2 py-1.5">
              <span className="truncate text-sm font-medium text-foreground">{name || t('ui.userMenu.signedOut')}</span>
              <span className="truncate text-xs text-muted-foreground">{email}</span>
            </div>
          </DropdownMenuLabel>
        </DropdownMenuGroup>
        <DropdownMenuSeparator />
        <DropdownMenuItem onClick={() => navigate('/account/profile')}>
          <Settings /> {L.accountSettings}
        </DropdownMenuItem>
        {user?.is_platform_admin && (
          <DropdownMenuItem onClick={() => navigate('/admin')}>
            <ShieldCheck /> {t('ui.userMenu.adminConsole')}
          </DropdownMenuItem>
        )}
        {visibleItems.length > 0 && <DropdownMenuSeparator />}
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
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="destructive" onClick={handleLogout}>
          <LogOut /> {L.logout}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
