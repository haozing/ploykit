import { useJsonLd, useSEO } from '@ploykit/hooks';
import {
  ArrowRight,
  BookOpen,
  Check,
  Compass,
  Layers,
  Sparkles,
  Wrench,
} from 'lucide-react';
import { SiteShell } from '../shell';
import { SITE_COLLECTIONS, SITE_NAME } from '../lib/site-config';
import {
  SITE_DESCRIPTION,
  SITE_SEO_DEFAULTS,
  organizationJsonLd,
  websiteJsonLd,
} from '../lib/seo';

const HIGHLIGHTS = [
  {
    icon: Wrench,
    title: 'One focused tool',
    desc: 'A fast, browser-based utility that works without an account and keeps your input on your device.',
  },
  {
    icon: BookOpen,
    title: 'Practical guides',
    desc: 'Short articles and comparisons that explain the how and why, kept up to date from the admin console.',
  },
  {
    icon: Compass,
    title: 'Built to be found',
    desc: 'Pre-rendered pages, clean metadata and a sitemap make every page easy for search engines to index.',
  },
];

export function Home() {
  const firstCollection = SITE_COLLECTIONS[0];
  const browseHref = firstCollection?.base ?? '/tool';
  const browseLabel = firstCollection ? `Browse ${firstCollection.label}` : 'Open the tool';

  useSEO({
    title: `${SITE_NAME} — Practical tools and clear guides`,
    description: SITE_DESCRIPTION,
    canonical: '/',
    ...SITE_SEO_DEFAULTS,
  });
  useJsonLd([websiteJsonLd(), organizationJsonLd()]);

  return (
    <SiteShell>
      <main className="flex flex-1 flex-col">
      <section className="site-hero-mesh relative overflow-hidden border-b border-border/70">
        <div aria-hidden="true" className="site-dot-grid pointer-events-none absolute inset-0 opacity-50" />
        <div className="site-container relative grid gap-12 py-16 md:grid-cols-[1.08fr_0.92fr] md:items-center md:py-24">
          <div>
            <p className="inline-flex items-center gap-2 rounded-full border border-primary/20 bg-primary/10 px-3 py-1 text-xs font-semibold uppercase tracking-[0.16em] text-primary">
              <Sparkles size={13} aria-hidden="true" />
              Tools and guides
            </p>
            <h1 className="mt-5 max-w-3xl text-4xl font-bold leading-[1.08] tracking-tight text-foreground sm:text-5xl md:text-6xl">
              Practical tools, clear answers
            </h1>
            <p className="mt-5 max-w-2xl text-lg leading-8 text-muted-foreground">
              {SITE_NAME} pairs a focused browser-based tool with concise guides and comparisons,
              so you can get the job done and understand why it works.
            </p>
            <div className="mt-8 flex flex-wrap items-center gap-3">
              <a
                href="/tool"
                className="inline-flex items-center gap-2 rounded-xl bg-primary px-5 py-3 text-sm font-semibold text-primary-foreground shadow-sm transition-all hover:-translate-y-0.5 hover:opacity-95"
              >
                Open the tool
                <ArrowRight size={16} aria-hidden="true" />
              </a>
              <a
                href={browseHref}
                className="inline-flex items-center gap-2 rounded-xl border border-border bg-card px-5 py-3 text-sm font-semibold text-foreground shadow-sm transition-colors hover:border-primary/35 hover:text-primary"
              >
                {browseLabel}
              </a>
            </div>
            <ul className="mt-8 flex flex-wrap gap-x-6 gap-y-2 text-sm text-muted-foreground">
              {['No account needed', 'Works in your browser', 'Updated regularly'].map((item) => (
                <li key={item} className="inline-flex items-center gap-1.5">
                  <Check size={15} className="text-primary" aria-hidden="true" />
                  {item}
                </li>
              ))}
            </ul>
          </div>

          <div className="relative">
            <div
              aria-hidden="true"
              className="absolute -inset-4 rounded-[2rem] bg-primary/10 blur-2xl"
            />
            <div className="relative rounded-3xl border border-border/80 bg-card/90 p-6 shadow-xl backdrop-blur-sm md:p-7">
              <div className="flex items-center justify-between gap-4">
                <div>
                  <p className="text-xs font-semibold uppercase tracking-[0.16em] text-primary">
                    Start here
                  </p>
                  <h2 className="mt-1.5 text-xl font-bold tracking-tight text-foreground">
                    Everything in one place
                  </h2>
                </div>
                <span className="flex size-10 items-center justify-center rounded-2xl bg-primary/10 text-primary">
                  <Layers size={18} aria-hidden="true" />
                </span>
              </div>
              <div className="mt-5 space-y-2.5">
                <a
                  href="/tool"
                  className="site-card-lift flex items-center justify-between rounded-2xl border border-border/70 bg-background/60 px-4 py-3.5"
                >
                  <span className="flex items-center gap-3">
                    <span className="flex size-8 items-center justify-center rounded-xl bg-primary/10 text-primary">
                      <Wrench size={15} aria-hidden="true" />
                    </span>
                    <span>
                      <span className="block text-sm font-semibold text-foreground">Text Counter</span>
                      <span className="block text-xs text-muted-foreground">Fast, private, in-browser</span>
                    </span>
                  </span>
                  <ArrowRight size={15} className="text-muted-foreground" aria-hidden="true" />
                </a>
                {SITE_COLLECTIONS.map((collection) => (
                  <a
                    key={collection.key}
                    href={collection.base}
                    className="site-card-lift flex items-center justify-between rounded-2xl border border-border/70 bg-background/60 px-4 py-3.5"
                  >
                    <span className="flex items-center gap-3">
                      <span className="flex size-8 items-center justify-center rounded-xl bg-primary/10 text-primary">
                        <BookOpen size={15} aria-hidden="true" />
                      </span>
                      <span>
                        <span className="block text-sm font-semibold text-foreground">{collection.label}</span>
                        <span className="block text-xs text-muted-foreground">
                          Guides, comparisons and updates
                        </span>
                      </span>
                    </span>
                    <ArrowRight size={15} className="text-muted-foreground" aria-hidden="true" />
                  </a>
                ))}
              </div>
            </div>
          </div>
        </div>
      </section>

      <section aria-label="Highlights" className="site-container py-16 md:py-20">
        <div className="max-w-2xl">
          <p className="text-xs font-semibold uppercase tracking-[0.16em] text-primary">Why this site</p>
          <h2 className="mt-2 text-2xl font-bold tracking-tight text-foreground md:text-3xl">
            Simple by design, useful by default
          </h2>
        </div>
        <div className="mt-10 grid gap-5 md:grid-cols-3">
          {HIGHLIGHTS.map((item) => {
            const Icon = item.icon;
            return (
              <article
                key={item.title}
                className="site-card-lift rounded-2xl border border-border/80 bg-card p-6 shadow-sm"
              >
                <span className="flex size-10 items-center justify-center rounded-xl bg-primary/10 text-primary">
                  <Icon size={18} aria-hidden="true" />
                </span>
                <h3 className="mt-4 text-base font-semibold text-card-foreground">{item.title}</h3>
                <p className="mt-2 text-sm leading-6 text-muted-foreground">{item.desc}</p>
              </article>
            );
          })}
        </div>

        <div className="mt-10 grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {SITE_COLLECTIONS.map((collection) => (
            <a
              key={collection.key}
              href={collection.base}
              className="site-card-lift group rounded-2xl border border-border/80 bg-card p-6 shadow-sm"
            >
              <div className="flex items-center justify-between gap-4">
                <h3 className="text-lg font-semibold text-card-foreground group-hover:text-primary">
                  {collection.label}
                </h3>
                <ArrowRight
                  size={17}
                  className="text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-primary"
                  aria-hidden="true"
                />
              </div>
              <p className="mt-2 text-sm leading-6 text-muted-foreground">
                Browse the latest {collection.label.toLowerCase()} — concise, practical and easy
                to scan.
              </p>
            </a>
          ))}
        </div>
      </section>

      <section className="border-t border-border/70 bg-muted/25">
        <div className="site-container flex flex-col items-start justify-between gap-6 py-12 md:flex-row md:items-center">
          <div>
            <h2 className="text-2xl font-bold tracking-tight text-foreground">
              Have a question or an idea?
            </h2>
            <p className="mt-2 max-w-xl text-sm leading-6 text-muted-foreground">
              Learn how this site works, what it is built with, and how to get in touch.
            </p>
          </div>
          <div className="flex flex-wrap gap-3">
            <a
              href="/pricing"
              className="inline-flex items-center gap-2 rounded-xl border border-border bg-card px-5 py-2.5 text-sm font-semibold text-foreground shadow-sm transition-colors hover:border-primary/35 hover:text-primary"
            >
              See pricing
            </a>
            <a
              href="/about"
              className="inline-flex items-center gap-2 rounded-xl bg-primary px-5 py-2.5 text-sm font-semibold text-primary-foreground shadow-sm transition-opacity hover:opacity-90"
            >
              About us
              <ArrowRight size={15} aria-hidden="true" />
            </a>
          </div>
        </div>
      </section>
      </main>
    </SiteShell>
  );
}
