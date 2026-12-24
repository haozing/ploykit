import { useJsonLd, useSEO } from '@ploykit/hooks';
import { ArrowLeft, Compass } from 'lucide-react';
import { SiteShell } from '../shell';
import { SITE_COLLECTIONS, SITE_NAME } from '../lib/site-config';
import { SITE_SEO_DEFAULTS } from '../lib/seo';

/** Catch-all route: rendered client-side with noindex and a way back home. */
export function NotFound() {
  useSEO({
    title: `Page not found · ${SITE_NAME}`,
    description: `The page you requested could not be found on ${SITE_NAME}.`,
    canonical: false,
    robots: 'noindex, follow',
    ...SITE_SEO_DEFAULTS,
  });
  useJsonLd(false);
  return (
    <SiteShell>
      <main className="flex flex-1 flex-col">
      <section className="site-hero-mesh flex flex-1 items-center">
        <div className="site-container py-20 text-center md:py-28">
          <span className="mx-auto flex size-14 items-center justify-center rounded-2xl bg-primary/10 text-primary">
            <Compass size={26} aria-hidden="true" />
          </span>
          <p className="mt-6 text-xs font-semibold uppercase tracking-[0.2em] text-primary">404</p>
          <h1 className="mt-3 text-3xl font-bold tracking-tight text-foreground md:text-5xl">
            Page not found
          </h1>
          <p className="mx-auto mt-4 max-w-md text-base leading-7 text-muted-foreground">
            The link may be outdated, or the page has moved. Try one of these instead:
          </p>
          <div className="mt-8 flex flex-wrap items-center justify-center gap-3">
            <a
              href="/"
              className="inline-flex items-center gap-2 rounded-xl bg-primary px-5 py-3 text-sm font-semibold text-primary-foreground shadow-sm transition-opacity hover:opacity-90"
            >
              <ArrowLeft size={16} aria-hidden="true" />
              Back to {SITE_NAME}
            </a>
            {SITE_COLLECTIONS.slice(0, 2).map((collection) => (
              <a
                key={collection.key}
                href={collection.base}
                className="inline-flex items-center rounded-xl border border-border bg-card px-5 py-3 text-sm font-semibold text-foreground shadow-sm transition-colors hover:border-primary/35 hover:text-primary"
              >
                {collection.label}
              </a>
            ))}
          </div>
        </div>
      </section>
      </main>
    </SiteShell>
  );
}
