import { type ReactNode } from 'react';
import { Navigate, useLocation } from '@tanstack/react-router';
import { BookOpen, ShieldOff } from 'lucide-react';
import { useAuth } from '@ploykit/hooks';
import { AdminShell } from '@ploykit/ui/pages/admin/AdminShell';
import { SITE_COLLECTIONS, SITE_NAME } from './lib/site-config';

/**
 * Public site chrome and the admin console gate/layout. Kept in its own module
 * so lazy admin routes (which import AdminShell) do not drag the console into
 * the public entry chunk.
 */

const SITE_LINKS = [
  { to: '/', label: 'Home' },
  { to: '/tool', label: 'Tool' },
  { to: '/guides', label: 'Guides' },
  { to: '/pricing', label: 'Pricing' },
  { to: '/docs', label: 'Docs' },
  { to: '/about', label: 'About' },
];

export function SiteNav() {
  return (
    <header className="border-b border-border bg-background">
      <div className="mx-auto flex max-w-5xl flex-wrap items-center justify-between gap-x-6 gap-y-2 px-4 py-4">
        <a href="/" className="text-lg font-bold text-foreground">
          {SITE_NAME}
        </a>
        <nav aria-label="Primary" className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-muted-foreground">
          {SITE_LINKS.map((link) => (
            <a key={link.to} href={link.to} className="hover:text-foreground hover:underline">
              {link.label}
            </a>
          ))}
        </nav>
      </div>
    </header>
  );
}

export function SiteFooter() {
  return (
    <footer className="mt-16 border-t border-border pt-6 text-sm text-muted-foreground">
      <div className="mx-auto max-w-5xl px-4">
        <nav aria-label="Footer" className="flex flex-wrap items-center gap-x-5 gap-y-2">
          {SITE_LINKS.map((link) => (
            <a key={link.to} href={link.to} className="hover:text-foreground hover:underline">
              {link.label}
            </a>
          ))}
        </nav>
        <p className="mt-4">© 2026 {SITE_NAME}. All rights reserved.</p>
      </div>
    </footer>
  );
}

export function RequirePlatformAdmin({ children }: { children: ReactNode }) {
  const { user, loading } = useAuth();
  const location = useLocation();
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

export function AdminConsole({ children }: { children: ReactNode }) {
  return (
    <RequirePlatformAdmin>
      <AdminShell
        productPath="/"
        loginPath="/admin/login"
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
