import { useMemo, useState } from 'react';
import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteNav } from '../shell';
import { OG_LOCALE, SITE_NAME } from '../lib/site-config';

/**
 * Interactive island example: pre-rendered HTML (render: 'static') plus a
 * hydrated client component. Replace the body with the site's real tool; keep
 * the useSEO call so the pre-rendered document carries title/description/canonical.
 */
export function Tool() {
  useSEO({
    title: `Text Counter Tool · ${SITE_NAME}`,
    description: 'Count characters, words, lines and estimated reading time in your browser. Nothing leaves your device.',
    canonical: '/tool',
    ogSiteName: SITE_NAME,
    ogLocale: OG_LOCALE,
  });

  const [text, setText] = useState('');
  const stats = useMemo(() => {
    const trimmed = text.trim();
    const words = trimmed === '' ? 0 : trimmed.split(/\s+/).length;
    const chars = text.length;
    const lines = text === '' ? 0 : text.split(/\r?\n/).length;
    const minutes = words === 0 ? 0 : Math.max(1, Math.round(words / 200));
    return { words, chars, lines, minutes };
  }, [text]);

  return (
    <div className="min-h-screen bg-background">
      <SiteNav />
      <main className="mx-auto max-w-3xl px-4 py-12">
        <h1 className="text-3xl font-bold tracking-tight text-foreground">Text counter</h1>
        <p className="mt-2 text-base leading-7 text-muted-foreground">
          Paste or type text below to count characters, words, lines and estimated reading time.
          Everything stays in your browser.
        </p>

        <div className="mt-8">
          <label htmlFor="tool-text" className="block text-sm font-medium text-foreground">
            Your text
          </label>
          <textarea
            id="tool-text"
            value={text}
            onChange={(event) => setText(event.target.value)}
            rows={8}
            placeholder="Type or paste text here…"
            className="mt-2 w-full rounded-lg border border-input bg-background p-3 text-sm text-foreground shadow-sm outline-none focus:border-primary focus:ring-2 focus:ring-ring/40"
          />
        </div>

        <dl className="mt-6 grid grid-cols-2 gap-4 sm:grid-cols-4" aria-live="polite">
          <div className="rounded-xl border border-border bg-card p-4">
            <dt className="text-xs font-medium uppercase tracking-wide text-muted-foreground">Characters</dt>
            <dd className="mt-1 text-2xl font-semibold text-card-foreground">{stats.chars}</dd>
          </div>
          <div className="rounded-xl border border-border bg-card p-4">
            <dt className="text-xs font-medium uppercase tracking-wide text-muted-foreground">Words</dt>
            <dd className="mt-1 text-2xl font-semibold text-card-foreground">{stats.words}</dd>
          </div>
          <div className="rounded-xl border border-border bg-card p-4">
            <dt className="text-xs font-medium uppercase tracking-wide text-muted-foreground">Lines</dt>
            <dd className="mt-1 text-2xl font-semibold text-card-foreground">{stats.lines}</dd>
          </div>
          <div className="rounded-xl border border-border bg-card p-4">
            <dt className="text-xs font-medium uppercase tracking-wide text-muted-foreground">Read time</dt>
            <dd className="mt-1 text-2xl font-semibold text-card-foreground">{stats.minutes} min</dd>
          </div>
        </dl>
      </main>
      <SiteFooter />
    </div>
  );
}
