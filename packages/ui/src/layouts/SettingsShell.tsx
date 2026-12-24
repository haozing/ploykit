
import { Link, useLocation, useNavigate } from '../router'
import type { ReactNode } from 'react'
import { cn } from '../lib/utils'
import { useT } from '../i18n'
import type { Perm } from '@ploykit/hooks'
import { permissionVisible, useIsPlatformAdminSafe, useWorkspaceRoleSafe } from '../lib/useWorkspaceRoleSafe'
import { buttonVariants } from '../components/ui/button'
import { Separator } from '../components/ui/separator'
import {
  Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectTrigger, SelectValue,
} from '../components/ui/select'

export interface SettingsNavItem {
  path: string
  label: string

  icon?: ReactNode

  /** Minimum workspace role (owner/admin); hidden when the current role does not satisfy it. */
  perm?: Perm

  /** Fine-grained permission key (e.g. 'billing:read') resolved against the workspace's
   *  effective role_perms. Unknown permission set (legacy payload / no Provider) → visible,
   *  the same backward-compatible rule AppShell's NavItem uses. */
  permKey?: string
}

export interface SettingsNavGroup {
  
  group: string
  items: SettingsNavItem[]
}

export interface SettingsShellProps {
  
  nav?: SettingsNavGroup[]
  children: ReactNode
  title?: string
  description?: string
}

export function SettingsShell({ nav, children, title, description }: SettingsShellProps) {
  const t = useT() // i18n reference template (g7 shard): default title/aria come from the dictionary; the title prop takes precedence
  const location = useLocation()
  const navigate = useNavigate()
  const { role, rolePerms } = useWorkspaceRoleSafe()
  const isPlatformAdmin = useIsPlatformAdminSafe()

  const isActive = (path: string) =>
    location.pathname === path || location.pathname.startsWith(path + '/')

  
  const visibleNav = (nav ?? [])
    .map((g) => ({ ...g, items: g.items.filter((i) => permissionVisible(i, role, rolePerms, isPlatformAdmin)) }))
    .filter((g) => g.items.length > 0)

  const flatItems = visibleNav.flatMap((g) => g.items)
  const activeItem = flatItems.find((i) => isActive(i.path))
  const hasNav = visibleNav.length > 0

  return (
    <div className="mx-auto w-full max-w-6xl">
      <div>
        {/* G7.1 (double H1, reproduced on 9 pages): the shell title is demoted to a non-heading brand block -- the
          * in-page PageHeader h1 is the page's only level-one heading (the audit recommended demoting one of the two,
          * this one yields). Visuals keep text-2xl md:text-3xl and weight unchanged, only heading semantics removed. */}
        <div className="text-2xl md:text-3xl font-bold tracking-tight">{title ?? t('settings.nav.defaultTitle')}</div>
        {description && <p className="mt-1 text-base text-muted-foreground">{description}</p>}
      </div>
      <Separator className="my-4 lg:my-6" />

      <div className={cn('flex flex-col gap-6', hasNav && 'lg:flex-row lg:gap-0 lg:space-x-12')}>
        {/* Narrow screens: grouped nav degrades to a Select (in-page navigation mode only) */}
        {hasNav && (
        <div className="lg:hidden">
          <Select
            value={activeItem?.path ?? null}
            onValueChange={(v) => typeof v === 'string' && v && navigate(v)}
          >
            <SelectTrigger className="w-full" aria-label={t('settings.nav.aria')}>
              <SelectValue>{activeItem?.label ?? t('settings.nav.jumpTo')}</SelectValue>
            </SelectTrigger>
            <SelectContent align="start">
              {visibleNav.map((group) => (
                <SelectGroup key={group.group}>
                  <SelectLabel>{group.group}</SelectLabel>
                  {group.items.map((item) => (
                    <SelectItem key={item.path} value={item.path}>{item.label}</SelectItem>
                  ))}
                </SelectGroup>
              ))}
            </SelectContent>
          </Select>
        </div>
        )}

        {/* Wide screens: left grouped navigation (sticky -- navigation stays visible while a long settings page scrolls;
          * in-page navigation mode only). self-start is required for sticky (flex row items default to stretch and fill
          * the height, leaving no scroll room); top-0 is relative to the AppShell content scroll container (since P3-23 that
          * container is a div (overflow-auto) and the main landmark is in SidebarInset -- scroll responsibility unchanged). */}
        {hasNav && (
        <aside className="hidden lg:block lg:w-1/5 lg:self-start lg:sticky lg:top-0">
          <nav aria-label={t('settings.nav.aria')}>
            {visibleNav.map((group) => (
              <div key={group.group} className="mb-6">
                <p className="mb-2 px-2 text-xs uppercase tracking-wider text-muted-foreground">
                  {group.group}
                </p>
                <ul className="space-y-1">
                  {group.items.map((item) => (
                    <li key={item.path}>
                      <Link
                        to={item.path}
                        aria-current={isActive(item.path) ? 'page' : undefined}
                        className={cn(
                          buttonVariants({ variant: 'ghost' }),
                          'w-full justify-start',
                          isActive(item.path) && 'bg-muted',
                        )}
                      >
                        {item.icon}
                        {item.label}
                      </Link>
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </nav>
        </aside>
        )}

        <div className="min-w-0 flex-1">{children}</div>
      </div>
    </div>
  )
}
