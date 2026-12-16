import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteNav } from '../shell';
import { OG_LOCALE, SITE_NAME } from '../lib/site-config';

/** Catch-all route: rendered client-side with noindex and a way back home. */
export function NotFound() {
  useSEO({
    title: `Page not found · ${SITE_NAME}`,
    description: `The page you requested could not be found on ${SITE_NAME}.`,
    canonical: false,
    robots: 'noindex, follow',
    ogSiteName: SITE_NAME,
    ogLocale: OG_LOCALE,
  });
  return (
    <div className="min-h-screen bg-background">
      <SiteNav />
      <main className="mx-auto max-w-3xl px-4 py-20 text-center">
        <p className="text-sm font-semibold uppercase tracking-wide text-primary">404</p>
        <h1 className="mt-3 text-3xl font-bold tracking-tight text-foreground">Page not found</h1>
        <p className="mt-3 text-base text-muted-foreground">
          The link may be outdated, or the page has moved.
        </p>
        <a
          href="/"
          className="mt-8 inline-flex items-center rounded-lg bg-primary px-5 py-2.5 text-sm font-medium text-primary-foreground hover:bg-primary/90"
        >
          Back to {SITE_NAME}
        </a>
      </main>
      <SiteFooter />
    </div>
  );
}
