import '@testing-library/jest-dom/vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { RouterTestHarness } from '../../../router'
import { describe, it, expect, vi } from 'vitest'
import { AdminShell, type AdminNavItem } from '../AdminShell'

const mocks = vi.hoisted(() => ({
  user: {
    id: 'u-1',
    email: 'admin@example.com',
    display_name: 'Admin',
    is_platform_admin: true,
  } as {
    id: string
    email: string
    display_name: string
    is_platform_admin: boolean
  } | null,
  loading: false,
}))

// 与 AppShell.test.tsx 同款路径 mock（经 @ploykit/hooks index re-export 生效）。
vi.mock('../../../../../hooks/src/hooks/useAuth', () => ({
  useAuth: () => ({
    user: mocks.user,
    workspaces: [],
    loading: mocks.loading,
    refresh: vi.fn(),
    logout: vi.fn(async () => {}),
  }),
}))

vi.mock('../../../../../hooks/src/hooks/useWorkspace', () => ({
  useWorkspace: () => {
    throw new Error('must be used within PloykitProvider')
  },
}))

async function renderShell(
  navItems?: AdminNavItem[],
  extraNav?: AdminNavItem[],
  path = '/admin/overview',
) {
  const result = render(
    <RouterTestHarness initialEntries={[path]}>
      <AdminShell loginPath="/admin/login" navItems={navItems} extraNav={extraNav}>
        <div>admin-page-body</div>
      </AdminShell>
    </RouterTestHarness>,
  )
  await waitFor(() => expect(screen.getByText('admin-page-body')).toBeInTheDocument())
  return result
}

// The topbar breadcrumb renders the active item as <span role="link">, so
// role queries return both the sidebar anchor and the breadcrumb page;
// select the navigable anchor explicitly.
function queryNavAnchor(name: string): HTMLAnchorElement | undefined {
  return screen
    .queryAllByRole('link', { name })
    .find((el) => el.tagName === 'A') as HTMLAnchorElement | undefined
}

function navAnchor(name: string): HTMLAnchorElement {
  const el = queryNavAnchor(name)
  expect(el, `expected a sidebar anchor link named ${name}`).toBeDefined()
  return el as HTMLAnchorElement
}

function hasNavAnchor(name: string): boolean {
  return queryNavAnchor(name) !== undefined
}

describe('AdminShell navigation', () => {
  it('缺省（不传 navItems）渲染内置九项全量管理台导航', async () => {
    await renderShell()
    for (const [label, href] of [
      ['Overview', '/admin/overview'],
      ['Users', '/admin/users'],
      ['Workspaces', '/admin/workspaces'],
      ['Plans', '/admin/plans'],
      ['Orders', '/admin/orders'],
      ['Webhooks', '/admin/webhook-deliveries'],
      ['SSO', '/admin/sso'],
      ['Audit', '/admin/audit'],
      ['System', '/admin/settings'],
    ] as const) {
      expect(navAnchor(label)).toHaveAttribute('href', href)
    }
  })

  it('navItems 提供时替换内置导航，仅渲染传入项', async () => {
    const core: AdminNavItem[] = [
      {
        to: '/admin/overview',
        label: 'admin.shell.nav.overview',
        labelText: 'Overview',
        icon: <span aria-hidden="true">*</span>,
      },
      {
        to: '/admin/users',
        label: 'admin.shell.nav.users',
        labelText: 'Users',
        icon: <span aria-hidden="true">*</span>,
      },
      {
        to: '/admin/audit',
        label: 'admin.shell.nav.audit',
        labelText: 'Audit',
        icon: <span aria-hidden="true">*</span>,
      },
      {
        to: '/admin/settings',
        label: 'admin.shell.nav.settings',
        labelText: 'System',
        icon: <span aria-hidden="true">*</span>,
      },
    ]
    const { container } = await renderShell(core)

    expect(navAnchor('Overview')).toHaveAttribute('href', '/admin/overview')
    expect(hasNavAnchor('Users')).toBe(true)
    expect(hasNavAnchor('Audit')).toBe(true)
    expect(hasNavAnchor('System')).toBe(true)
    for (const hidden of ['Workspaces', 'Plans', 'Orders', 'Webhooks', 'SSO']) {
      expect(hasNavAnchor(hidden)).toBe(false)
    }
    expect(container.querySelector('a[href="/admin/workspaces"]')).toBeNull()
  })

  it('extraNav 追加在 navItems 之后', async () => {
    const core: AdminNavItem[] = [
      {
        to: '/admin/overview',
        label: 'admin.shell.nav.overview',
        labelText: 'Overview',
        icon: <span aria-hidden="true">*</span>,
      },
    ]
    const extra: AdminNavItem[] = [
      {
        to: '/admin/content/guides',
        label: 'guides',
        labelText: 'Guides',
        icon: <span aria-hidden="true">*</span>,
      },
    ]
    await renderShell(core, extra)

    expect(navAnchor('Overview')).toHaveAttribute('href', '/admin/overview')
    expect(navAnchor('Guides')).toHaveAttribute('href', '/admin/content/guides')
    expect(hasNavAnchor('Workspaces')).toBe(false)
  })

  it('navItems=[] 时不渲染内置项，仅保留 extraNav', async () => {
    const extra: AdminNavItem[] = [
      {
        to: '/admin/content/guides',
        label: 'guides',
        labelText: 'Guides',
        icon: <span aria-hidden="true">*</span>,
      },
    ]
    await renderShell([], extra)

    expect(navAnchor('Guides')).toBeInTheDocument()
    expect(hasNavAnchor('Overview')).toBe(false)
  })
})
