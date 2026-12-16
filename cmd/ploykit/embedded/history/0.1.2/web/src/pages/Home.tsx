import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteNav } from '../shell';
import { OG_LOCALE, SITE_NAME } from '../lib/site-config';

const HIGHLIGHTS = [
  {
    title: 'One focused tool',
    desc: 'A fast, browser-based utility that works without an account and keeps your input on your device.',
  },
  {
    title: 'Practical guides',
    desc: 'Short articles and comparisons that explain the how and why, updated from the admin console.',
  },
  {
    title: 'Built to be found',
    desc: 'Pre-rendered pages, clean metadata and a sitemap make every guide easy for search engines to index.',
  },
];

export function Home() {
  useSEO({
    title: `${SITE_NAME} — Fast tools and practical guides`,
    description: `${SITE_NAME} is a lightweight site pairing a focused online tool with a growing library of practical guides and comparisons.`,
    canonical: '/',
    ogSiteName: SITE_NAME,
    ogLocale: OG_LOCALE,
  });

  return (
    <div className="min-h-screen bg-background">
      <SiteNav />
      <main className="mx-auto max-w-5xl px-4 py-16">
        <p className="text-sm font-medium uppercase tracking-wide text-primary">
          Tools and guides
        </p>
        <h1 className="mt-3 text-4xl font-bold tracking-tight text-foreground sm:text-5xl">
          Practical tools, clear answers
        </h1>
        <p className="mt-4 max-w-2xl text-lg leading-8 text-muted-foreground">
          {SITE_NAME} pairs a free browser-based tool with concise guides and comparisons,
          so you can get the job done and understand why it works.
        </p>
        <div className="mt-8 flex flex-wrap gap-3">
          <a
            href="/tool"
            className="inline-flex items-center rounded-lg bg-primary px-5 py-2.5 text-sm font-medium text-primary-foreground hover:bg-primary/90"
          >
            Open the tool
          </a>
          <a
            href="/guides"
            className="inline-flex items-center rounded-lg border border-border px-5 py-2.5 text-sm font-medium text-foreground hover:bg-muted"
          >
            Browse guides
          </a>
        </div>

        <section aria-label="Highlights" className="mt-16 grid gap-6 sm:grid-cols-3">
          {HIGHLIGHTS.map((item) => (
            <article key={item.title} className="rounded-xl border border-border bg-card p-6">
              <h2 className="text-base font-semibold text-card-foreground">{item.title}</h2>
              <p className="mt-2 text-sm leading-6 text-muted-foreground">{item.desc}</p>
            </article>
          ))}
        </section>
      </main>
      <SiteFooter />
    </div>
  );
}
