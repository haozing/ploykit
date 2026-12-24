import { useMemo, useState } from 'react';
import { useJsonLd, useSEO } from '@ploykit/hooks';
import { Eraser, Sparkles } from 'lucide-react';
import { SiteShell } from '../shell';
import { SITE_NAME } from '../lib/site-config';
import {
  SITE_SEO_DEFAULTS,
  softwareApplicationJsonLd,
  webPageJsonLd,
} from '../lib/seo';

const SAMPLE_TEXT = `Clear writing starts with a simple draft.

Edit, trim, and read it once more before you publish.`;

/**
 * Interactive island example: pre-rendered HTML (render: 'static') plus a
 * hydrated client component. Replace the body with the site's real tool; keep
 * the useSEO call so the pre-rendered document carries title/description/canonical.
 */
export function Tool() {
  const description =
    'Count characters, words, lines and estimated reading time in your browser. Nothing leaves your device.';
  const title = `Text Counter Tool · ${SITE_NAME}`;

  useSEO({
    title,
    description,
    canonical: '/tool',
    ...SITE_SEO_DEFAULTS,
  });
  useJsonLd([
    webPageJsonLd({ name: title, description, path: '/tool' }),
    softwareApplicationJsonLd({ name: 'Text Counter', description, path: '/tool' }),
  ]);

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
    <SiteShell>
      <main className="flex flex-1 flex-col">
      <section className="site-hero-mesh border-b border-border/70">
        <div className="site-container py-12 md:py-16">
          <p className="text-xs font-semibold uppercase tracking-[0.16em] text-primary">Free browser tool</p>
          <h1 className="mt-3 text-3xl font-bold tracking-tight text-foreground md:text-4xl">
            Text counter
          </h1>
          <p className="mt-3 max-w-2xl text-base leading-7 text-muted-foreground">
            Paste or type text below to count characters, words, lines and estimated reading time.
            Everything stays in your browser.
          </p>
        </div>
      </section>

      <section className="site-container py-10 md:py-14">
        <div className="grid gap-6 lg:grid-cols-[1.4fr_0.8fr]">
          <div className="rounded-3xl border border-border/80 bg-card p-5 shadow-sm md:p-7">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label htmlFor="tool-text" className="text-sm font-semibold text-foreground">
                Your text
              </label>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => setText(SAMPLE_TEXT)}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-border bg-background px-3 py-1.5 text-xs font-medium text-muted-foreground transition-colors hover:border-primary/30 hover:text-foreground"
                >
                  <Sparkles size={13} aria-hidden="true" />
                  Sample
                </button>
                <button
                  type="button"
                  onClick={() => setText('')}
                  disabled={text === ''}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-border bg-background px-3 py-1.5 text-xs font-medium text-muted-foreground transition-colors hover:border-primary/30 hover:text-foreground disabled:cursor-not-allowed disabled:opacity-45"
                >
                  <Eraser size={13} aria-hidden="true" />
                  Clear
                </button>
              </div>
            </div>
            <textarea
              id="tool-text"
              value={text}
              onChange={(event) => setText(event.target.value)}
              rows={10}
              placeholder="Type or paste text here…"
              className="mt-3 w-full resize-y rounded-2xl border border-input bg-background p-4 text-sm leading-7 text-foreground shadow-sm outline-none transition-shadow focus:border-primary focus:ring-4 focus:ring-ring/15"
            />
            <p className="mt-2 text-xs text-muted-foreground">
              Your text never leaves this page — counting happens locally in your browser.
            </p>
          </div>

          <div>
            <dl className="grid grid-cols-2 gap-3" aria-live="polite">
              <div className="rounded-2xl border border-border/80 bg-card p-4 shadow-sm">
                <dt className="text-xs font-medium uppercase tracking-wide text-muted-foreground">Characters</dt>
                <dd className="mt-1.5 text-2xl font-semibold tabular-nums text-card-foreground">{stats.chars}</dd>
              </div>
              <div className="rounded-2xl border border-border/80 bg-card p-4 shadow-sm">
                <dt className="text-xs font-medium uppercase tracking-wide text-muted-foreground">Words</dt>
                <dd className="mt-1.5 text-2xl font-semibold tabular-nums text-card-foreground">{stats.words}</dd>
              </div>
              <div className="rounded-2xl border border-border/80 bg-card p-4 shadow-sm">
                <dt className="text-xs font-medium uppercase tracking-wide text-muted-foreground">Lines</dt>
                <dd className="mt-1.5 text-2xl font-semibold tabular-nums text-card-foreground">{stats.lines}</dd>
              </div>
              <div className="rounded-2xl border border-border/80 bg-card p-4 shadow-sm">
                <dt className="text-xs font-medium uppercase tracking-wide text-muted-foreground">Read time</dt>
                <dd className="mt-1.5 text-2xl font-semibold tabular-nums text-card-foreground">{stats.minutes} min</dd>
              </div>
            </dl>
            <div className="mt-4 rounded-2xl border border-primary/15 bg-primary/5 p-4 text-xs leading-6 text-muted-foreground">
              Reading time assumes about 200 words per minute. Use the sample button to try it out.
            </div>
          </div>
        </div>
      </section>
      </main>
    </SiteShell>
  );
}
