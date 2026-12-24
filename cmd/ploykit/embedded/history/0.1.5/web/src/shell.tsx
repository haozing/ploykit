import { useEffect, type ReactNode } from 'react';
import { Navigate, useLocation as useTanstackLocation } from '@tanstack/react-router';
import { useLocation } from '@ploykit/ui/router';
import {
  ArrowRight,
  BookOpen,
  LayoutDashboard,
  Menu,
  ScrollText,
  Settings,
  ShieldOff,
  Sparkles,
  Users,
} from 'lucide-react';
import { useAuth } from '@ploykit/hooks';
import {
  AdminShell,
  type AdminNavItem,
} from '@ploykit/ui/pages/admin/AdminShell';
import { SITE_COLLECTIONS, SITE_NAME } from './lib/site-config';

/**
 * Public site chrome and the admin console gate/layout. Kept in its own module
 * so lazy admin routes (which import AdminShell) do not drag the console into
 * the public entry chunk.
 */

interface SiteLink {
  to: string;
  label: string;
  /** True only for the root link so `/` never prefixes-match everything. */
  end?: boolean;
}

export const SITE_LINKS: SiteLink[] = [
  { to: '/', label: 'Home', end: true },
  { to: '/tool', label: 'Tool' },
  ...SITE_COLLECTIONS.map((collection) => ({ to: collection.base, label: collection.label })),
  { to: '/pricing', label: 'Pricing' },
  { to: '/docs', label: 'Docs' },
  { to: '/about', label: 'About' },
];

export function isActivePath(pathname: string, to: string, end?: boolean): boolean {
  if (end) return pathname === to;
  return pathname === to || pathname.startsWith(`${to}/`);
}

export function BrandMark({ size = 'md' }: { size?: 'sm' | 'md' }) {
  const initial = Array.from(SITE_NAME.trim())[0]?.toUpperCase() || 'S';
  return (
    <span
      aria-hidden="true"
      className={
        size === 'sm'
          ? 'flex size-7 items-center justify-center rounded-lg bg-primary text-xs font-bold text-primary-foreground shadow-sm'
          : 'flex size-9 items-center justify-center rounded-xl bg-primary text-sm font-bold text-primary-foreground shadow-sm'
      }
    >
      {initial}
    </span>
  );
}

export function SiteNav() {
  const { pathname } = useLocation();
  return (
    <header className="sticky top-0 z-40 border-b border-border/70 bg-background/80 backdrop-blur-xl">
      <div className="site-container flex h-16 items-center justify-between gap-4">
        <a href="/" className="flex items-center gap-2.5 rounded-lg focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring">
          <BrandMark />
          <span className="max-w-[12rem] truncate text-base font-bold tracking-tight text-foreground">
            {SITE_NAME}
          </span>
        </a>

        <nav aria-label="Primary" className="hidden items-center gap-1 md:flex">
          {SITE_LINKS.map((link) => {
            const active = isActivePath(pathname, link.to, link.end);
            return (
              <a
                key={link.to}
                href={link.to}
                aria-current={active ? 'page' : undefined}
                className={
                  active
                    ? 'rounded-full bg-primary/10 px-3 py-1.5 text-sm font-semibold text-primary'
                    : 'rounded-full px-3 py-1.5 text-sm font-medium text-muted-foreground transition-colors hover:bg-muted hover:text-foreground'
                }
              >
                {link.label}
              </a>
            );
          })}
        </nav>

        <div className="flex items-center gap-2">
          <a
            href="/tool"
            className="hidden items-center gap-1.5 rounded-full bg-primary px-4 py-2 text-sm font-semibold text-primary-foreground shadow-sm transition-opacity hover:opacity-90 sm:inline-flex"
          >
            Open tool
            <ArrowRight size={14} aria-hidden="true" />
          </a>
          <details className="group relative md:hidden">
            <summary
              aria-label="Open navigation menu"
              className="flex size-10 cursor-pointer list-none items-center justify-center rounded-xl border border-border/80 bg-card text-foreground shadow-sm marker:content-none"
            >
              <Menu size={18} aria-hidden="true" />
            </summary>
            <nav
              aria-label="Mobile primary"
              className="absolute right-0 top-12 z-50 w-60 rounded-2xl border border-border/80 bg-card p-2 shadow-xl"
            >
              <ul className="space-y-1">
                {SITE_LINKS.map((link) => {
                  const active = isActivePath(pathname, link.to, link.end);
                  return (
                    <li key={link.to}>
                      <a
                        href={link.to}
                        aria-current={active ? 'page' : undefined}
                        className={
                          active
                            ? 'block rounded-xl bg-primary/10 px-3 py-2 text-sm font-semibold text-primary'
                            : 'block rounded-xl px-3 py-2 text-sm text-muted-foreground hover:bg-muted hover:text-foreground'
                        }
                      >
                        {link.label}
                      </a>
                    </li>
                  );
                })}
              </ul>
              <a
                href="/tool"
                className="mt-2 flex items-center justify-center gap-1.5 rounded-xl bg-primary px-3 py-2 text-sm font-semibold text-primary-foreground"
              >
                Open tool
                <ArrowRight size={14} aria-hidden="true" />
              </a>
            </nav>
          </details>
        </div>
      </div>
    </header>
  );
}

const FOOTER_SITE_LINKS: SiteLink[] = [
  { to: '/tool', label: 'Tool' },
  { to: '/pricing', label: 'Pricing' },
  { to: '/docs', label: 'Docs' },
  { to: '/about', label: 'About' },
];

export function SiteFooter() {
  return (
    <footer className="mt-auto border-t border-border/70 bg-muted/25">
      <div className="site-container grid gap-10 py-12 md:grid-cols-[1.4fr_1fr_1fr]">
        <div>
          <a href="/" className="inline-flex items-center gap-2.5">
            <BrandMark size="sm" />
            <span className="text-base font-bold tracking-tight text-foreground">{SITE_NAME}</span>
          </a>
          <p className="mt-4 max-w-sm text-sm leading-6 text-muted-foreground">
            Practical tools, clear explanations and thoughtful guides — built to be useful
            without getting in your way.
          </p>
        </div>
        <div>
          <p className="text-xs font-semibold uppercase tracking-[0.16em] text-foreground">Collections</p>
          <ul className="mt-4 space-y-2.5 text-sm">
            {SITE_COLLECTIONS.map((collection) => (
              <li key={collection.key}>
                <a href={collection.base} className="text-muted-foreground transition-colors hover:text-primary">
                  {collection.label}
                </a>
              </li>
            ))}
          </ul>
        </div>
        <div>
          <p className="text-xs font-semibold uppercase tracking-[0.16em] text-foreground">Site</p>
          <ul className="mt-4 space-y-2.5 text-sm">
            {FOOTER_SITE_LINKS.map((link) => (
              <li key={link.to}>
                <a href={link.to} className="text-muted-foreground transition-colors hover:text-primary">
                  {link.label}
                </a>
              </li>
            ))}
            <li>
              <a href="/admin/login" className="text-muted-foreground transition-colors hover:text-primary">
                Admin
              </a>
            </li>
          </ul>
        </div>
      </div>
      <div className="border-t border-border/70">
        <div className="site-container flex flex-wrap items-center justify-between gap-2 py-5 text-xs text-muted-foreground">
          <p>© 2026 {SITE_NAME}. All rights reserved.</p>
          <a href="/sitemap.xml" className="inline-flex items-center gap-1 transition-colors hover:text-primary">
            <Sparkles size={12} aria-hidden="true" />
            Sitemap
          </a>
        </div>
      </div>
    </footer>
  );
}

/** Shared public page frame: skip link + sticky nav + content slot + footer. */
export function SiteShell({ children }: { children: ReactNode }) {
  return (
    <div className="flex min-h-screen flex-col bg-background">
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-50 focus:rounded-lg focus:bg-primary focus:px-4 focus:py-2 focus:text-sm focus:font-semibold focus:text-primary-foreground"
      >
        Skip to content
      </a>
      <SiteNav />
      <div id="main-content" className="flex flex-1 flex-col">
        {children}
      </div>
      <SiteFooter />
    </div>
  );
}

// AdminShell's built-in NAV includes the full SaaS console (workspaces, plans,
// orders, webhook deliveries, SSO). app.Site mounts only MountCore routes, so
// pass the exact core subset the template serves.
const CORE_ADMIN_NAV: AdminNavItem[] = [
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

export function RequirePlatformAdmin({ children }: { children: ReactNode }) {
  const { user, loading } = useAuth();
  const location = useTanstackLocation();
  if (loading) {
    return (
      <div className="flex min-h-svh items-center justify-center text-sm text-muted-foreground">
        Loading…
      </div>
    );
  }
  if (!user) {
    return <Navigate to="/admin/login" state={{ from: location.pathname } as never} replace />;
  }
  if (!user.is_platform_admin) {
    return (
      <div className="flex min-h-svh flex-col items-center justify-center gap-4 p-6 text-center">
        <ShieldOff size={32} className="text-muted-foreground" aria-hidden="true" />
        <h1 className="text-xl font-semibold">Platform administrator access required</h1>
        <p className="max-w-md text-sm text-muted-foreground">
          This account cannot open the admin console. Ask a platform administrator to grant access.
        </p>
        <a href="/" className="text-sm text-primary underline-offset-4 hover:underline">
          Back to {SITE_NAME}
        </a>
      </div>
    );
  }
  return <>{children}</>;
}

function adminTitleFor(pathname: string): string {
  if (pathname.startsWith('/admin/content/')) {
    const key = pathname.split('/')[3] || '';
    const collection = SITE_COLLECTIONS.find((item) => item.key === key);
    return collection ? collection.label : 'Content';
  }
  if (pathname.startsWith('/admin/users')) return 'Users';
  if (pathname.startsWith('/admin/audit')) return 'Audit';
  if (pathname.startsWith('/admin/settings')) return 'System';
  if (pathname.startsWith('/admin/overview')) return 'Overview';
  return 'Admin';
}

/** Keeps the browser tab title and robots meta correct on CSR admin routes. */
function AdminHeadSync() {
  const { pathname } = useTanstackLocation();
  useEffect(() => {
    const previousTitle = document.title;
    const previousMeta = document.querySelector('meta[name="robots"]');
    const previousRobots = previousMeta?.getAttribute('content') ?? null;
    let robotsMeta = previousMeta;
    if (!robotsMeta) {
      robotsMeta = document.createElement('meta');
      robotsMeta.setAttribute('name', 'robots');
      document.head.appendChild(robotsMeta);
    }
    robotsMeta.setAttribute('content', 'noindex, nofollow');
    document.title = `${adminTitleFor(pathname)} · ${SITE_NAME} Admin`;
    return () => {
      document.title = previousTitle;
      const current = document.querySelector('meta[name="robots"]');
      if (previousRobots === null) current?.remove();
      else current?.setAttribute('content', previousRobots);
    };
  }, [pathname]);
  return null;
}

export function AdminConsole({ children }: { children: ReactNode }) {
  return (
    <RequirePlatformAdmin>
      <AdminHeadSync />
      <AdminShell
        productPath="/"
        loginPath="/admin/login"
        navItems={CORE_ADMIN_NAV}
        extraNav={SITE_COLLECTIONS.map((collection) => ({
          to: `/admin/content/${collection.key}`,
          label: collection.key,
          labelText: collection.label,
          icon: <BookOpen size={16} aria-hidden="true" />,
        }))}
      >
        {children}
      </AdminShell>
    </RequirePlatformAdmin>
  );
}
