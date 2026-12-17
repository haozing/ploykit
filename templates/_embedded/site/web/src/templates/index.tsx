import type { ReactNode } from 'react';
import { Link } from '@ploykit/ui/router';
import {
  CONTENT_ARTICLE_CLASS,
  CONTENT_ARTICLE_STYLES,
  CONTENT_FOCUS_RING,
} from '@ploykit/ui/pages/content/contentArticleStyles';
import {
  ContentFaqSection,
  ContentKeyFactsSection,
  ContentLastVerified,
} from '@ploykit/ui/pages/content/content-extras';
import {
  entryExtrasFromData,
  formatContentDate,
} from '@ploykit/ui/pages/content/content-props';
import { indexPath, tagPath } from '@ploykit/ui/pages/content/content-url';
import {
  registerContentTemplate,
  type ContentEntryTemplateProps,
} from '@ploykit/ui/pages/content/templates';

/**
 * Site-owned content entry templates.
 *
 * `article` (the built-in default/fallback) lives in @ploykit/ui; this module
 * registers the examples declared in site.yaml (`collections[].templates`).
 * routes-table.tsx imports this file for its side effect so both the client
 * entry and the SSR entry (prerender sandbox) register the templates before
 * ContentEntry resolves `entry.template`.
 *
 * Shared answer-style `data` fields (all optional; every template below
 * renders them through the @ploykit/ui content components, and ContentEntry
 * emits the matching FAQPage JSON-LD automatically from `faqs`):
 *
 *   data:
 *     last_verified: "2026-12-01"        # date or ISO timestamp
 *     key_facts:
 *       - label: "Starting price"
 *         value: "$9/month"
 *       - "Works in the browser"         # plain-string shorthand accepted
 *     faqs:
 *       - question: "Is there a free plan?"
 *         answer: "Yes, the public tool is free."
 *
 * Template-specific `data` shapes (unknown/missing fields degrade to the
 * rendered body only):
 *
 *   template: comparison
 *   data:
 *     columns: ["Option A", "Option B"]
 *     rows:
 *       - label: "Starting price"
 *         values: ["$9/mo", "$19/mo"]
 *       # convenience shape also accepted: { label, a, b }
 *
 *   template: alternative
 *   data:
 *     alternative_to: "Option A"         # the product/option this page compares against
 *     summary: "One-paragraph positioning statement."
 *     columns: ["This site", "Option A"]
 *     rows:
 *       - label: "Starting price"
 *         values: ["$0", "$19/mo"]
 *     best_for: ["Browsers-only workflows", "Teams that need a quick check"]
 *     considerations: ["No account sync", "No phone support"]
 *
 *   template: item
 *   data:
 *     specs:
 *       - label: "Material"
 *         value: "Stainless steel"
 *       # or a plain map: { Material: "Stainless steel", Weight: "120 g" }
 */

function asText(value: unknown): string {
  if (typeof value === 'string') return value;
  if (typeof value === 'number' || typeof value === 'boolean') return String(value);
  return '';
}

function asStringArray(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value
    .map(asText)
    .map((item) => item.trim())
    .filter((item) => item !== '');
}

interface EntryLeadingProps {
  entry: ContentEntryTemplateProps['entry'];
  data: Record<string, unknown>;
  basePath: string;
  lang: string;
  defaultLang: string;
  backLabel: string;
  tagsEnabled?: boolean;
}

function EntryLeading({
  entry,
  data,
  basePath,
  lang,
  defaultLang,
  backLabel,
  tagsEnabled = true,
}: EntryLeadingProps) {
  const dateText = formatContentDate(entry.published_at);
  const { lastVerified } = entryExtrasFromData(data);
  const indexHref = indexPath(basePath, lang, defaultLang);
  const tagClass =
    'w-fit inline-flex items-center rounded-full border border-border/70 bg-muted/70 px-2.5 py-1 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground transition-colors';
  return (
    <header className="border-b border-border/70 pb-8">
      <p className="text-sm text-muted-foreground">
        <Link
          to={indexHref as never}
          className={`underline-offset-4 hover:text-primary hover:underline ${CONTENT_FOCUS_RING}`}
        >
          {backLabel}
        </Link>
      </p>
      {entry.tags.length > 0 ? (
        <div className="mt-5 flex flex-wrap gap-1.5">
          {entry.tags.map((tag) =>
            tagsEnabled ? (
              <Link
                key={tag}
                to={tagPath(basePath, lang, tag, defaultLang) as never}
                className={`${tagClass} hover:border-primary/30 hover:text-foreground ${CONTENT_FOCUS_RING}`}
              >
                {tag}
              </Link>
            ) : (
              <span key={tag} className={tagClass}>
                {tag}
              </span>
            ),
          )}
        </div>
      ) : null}
      <h1 className="mt-4 text-3xl font-bold leading-[1.15] tracking-tight text-foreground md:text-[2.75rem]">
        {entry.title}
      </h1>
      {entry.excerpt ? (
        <p className="mt-4 max-w-2xl text-lg leading-8 text-muted-foreground">{entry.excerpt}</p>
      ) : null}
      {dateText || lastVerified ? (
        <p className="mt-4 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
          {dateText ? <time dateTime={entry.published_at ?? undefined}>{dateText}</time> : null}
          {lastVerified ? <ContentLastVerified value={lastVerified} /> : null}
        </p>
      ) : null}
    </header>
  );
}

function EntryBody({ html }: { html: string }) {
  if (!html) return null;
  return (
    <>
      <div
        className={`${CONTENT_ARTICLE_CLASS} mt-8`}
        dangerouslySetInnerHTML={{ __html: html }}
      />
      <style dangerouslySetInnerHTML={{ __html: CONTENT_ARTICLE_STYLES }} />
    </>
  );
}

function EntryFrame({
  children,
  tagsEnabled,
  ...leading
}: EntryLeadingProps & { children: ReactNode }) {
  const { faqs, keyFacts } = entryExtrasFromData(leading.data);
  return (
    <>
      <EntryLeading {...leading} tagsEnabled={tagsEnabled} />
      <ContentKeyFactsSection facts={keyFacts} className="mt-8" />
      {children}
      <EntryBody html={leading.entry.content_html} />
      <ContentFaqSection faqs={faqs} className="mt-12 border-t border-border/70 pt-10" />
    </>
  );
}

interface ComparisonTable {
  columns: string[];
  rows: Array<{ label: string; values: string[] }>;
}

function readComparison(data: Record<string, unknown>): ComparisonTable {
  const columns = asStringArray(data.columns);
  const rawRows = Array.isArray(data.rows) ? data.rows : [];
  const rows: ComparisonTable['rows'] = [];
  for (const raw of rawRows) {
    if (!raw || typeof raw !== 'object') continue;
    const row = raw as Record<string, unknown>;
    const label = asText(row.label).trim();
    if (!label) continue;
    let values = asStringArray(row.values);
    if (values.length === 0) {
      const a = asText(row.a);
      const b = asText(row.b);
      if (a || b) values = [a, b];
    }
    rows.push({ label, values });
  }
  return { columns, rows };
}

function ComparisonTableBlock({
  columns,
  rows,
  className = 'mt-8',
}: ComparisonTable & { className?: string }) {
  if (rows.length === 0) return null;
  const valueCount = Math.max(
    columns.length,
    ...rows.map((row) => row.values.length),
    0,
  );
  return (
    <section
      aria-label="Comparison"
      className={`${className} overflow-x-auto rounded-2xl border border-border/80 bg-card shadow-sm`}
    >
      <table className="w-full min-w-[32rem] border-collapse text-left text-sm">
        {columns.length > 0 ? (
          <thead>
            <tr className="border-b border-border/70 bg-muted/40">
              <th scope="col" className="px-4 py-3 font-semibold text-muted-foreground">
                Feature
              </th>
              {columns.map((column, index) => (
                <th
                  key={`${column}-${index}`}
                  scope="col"
                  className="px-4 py-3 font-semibold text-foreground"
                >
                  {column}
                </th>
              ))}
            </tr>
          </thead>
        ) : null}
        <tbody>
          {rows.map((row, rowIndex) => (
            <tr
              key={`${row.label}-${rowIndex}`}
              className="border-b border-border/60 last:border-0"
            >
              <th scope="row" className="px-4 py-3 font-medium text-foreground">
                {row.label}
              </th>
              {Array.from({ length: valueCount }, (_, columnIndex) => (
                <td key={columnIndex} className="px-4 py-3 align-top text-muted-foreground">
                  {row.values[columnIndex] ?? '—'}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
}

export function ComparisonTemplate(props: ContentEntryTemplateProps) {
  const { entry, data, basePath, lang, defaultLang, backLabel, tagsEnabled } = props;
  const { columns, rows } = readComparison(data);

  return (
    <EntryFrame
      entry={entry}
      data={data}
      basePath={basePath}
      lang={lang}
      defaultLang={defaultLang}
      backLabel={backLabel}
      tagsEnabled={tagsEnabled}
    >
      <ComparisonTableBlock columns={columns} rows={rows} />
    </EntryFrame>
  );
}

export function AlternativeTemplate(props: ContentEntryTemplateProps) {
  const { entry, data, basePath, lang, defaultLang, backLabel, tagsEnabled } = props;
  const alternativeTo = asText(data.alternative_to).trim();
  const summary = asText(data.summary).trim();
  const { columns, rows } = readComparison(data);
  const bestFor = asStringArray(data.best_for ?? data.bestFor);
  const considerations = asStringArray(data.considerations ?? data.tradeoffs);

  return (
    <EntryFrame
      entry={entry}
      data={data}
      basePath={basePath}
      lang={lang}
      defaultLang={defaultLang}
      backLabel={backLabel}
      tagsEnabled={tagsEnabled}
    >
      {alternativeTo || summary ? (
        <section
          aria-label="Overview"
          className="mt-8 rounded-2xl border border-primary/20 bg-primary/5 p-6"
        >
          {alternativeTo ? (
            <p className="text-xs font-semibold uppercase tracking-[0.16em] text-primary">
              Alternative to {alternativeTo}
            </p>
          ) : null}
          {summary ? (
            <p className="mt-2 text-base leading-7 text-foreground">{summary}</p>
          ) : null}
        </section>
      ) : null}
      <ComparisonTableBlock columns={columns} rows={rows} />
      {bestFor.length > 0 || considerations.length > 0 ? (
        <section aria-label="Fit" className="mt-8 grid gap-4 md:grid-cols-2">
          {bestFor.length > 0 ? (
            <div className="rounded-2xl border border-border/80 bg-card p-6 shadow-sm">
              <h2 className="text-base font-semibold text-card-foreground">Best for</h2>
              <ul className="mt-3 space-y-2 text-sm leading-6 text-muted-foreground">
                {bestFor.map((item) => (
                  <li key={item} className="flex gap-2">
                    <span aria-hidden="true" className="text-primary">
                      •
                    </span>
                    {item}
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
          {considerations.length > 0 ? (
            <div className="rounded-2xl border border-border/80 bg-card p-6 shadow-sm">
              <h2 className="text-base font-semibold text-card-foreground">Considerations</h2>
              <ul className="mt-3 space-y-2 text-sm leading-6 text-muted-foreground">
                {considerations.map((item) => (
                  <li key={item} className="flex gap-2">
                    <span aria-hidden="true" className="text-muted-foreground">
                      –
                    </span>
                    {item}
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
        </section>
      ) : null}
    </EntryFrame>
  );
}

function readSpecs(data: Record<string, unknown>): Array<{ label: string; value: string }> {
  const specs = data.specs;
  if (Array.isArray(specs)) {
    const out: Array<{ label: string; value: string }> = [];
    for (const raw of specs) {
      if (!raw || typeof raw !== 'object') continue;
      const item = raw as Record<string, unknown>;
      const label = asText(item.label).trim();
      const value = asText(item.value);
      if (label && value) out.push({ label, value });
    }
    return out;
  }
  if (specs && typeof specs === 'object') {
    return Object.entries(specs as Record<string, unknown>)
      .map(([label, value]) => ({ label, value: asText(value) }))
      .filter((item) => item.label !== '' && item.value !== '');
  }
  // No explicit specs block: fall back to top-level scalar data fields.
  return Object.entries(data)
    .filter(
      ([, value]) =>
        typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean',
    )
    .map(([label, value]) => ({ label, value: asText(value) }))
    .filter((item) => item.value !== '');
}

export function ItemTemplate(props: ContentEntryTemplateProps) {
  const { entry, data, basePath, lang, defaultLang, backLabel, tagsEnabled } = props;
  const specs = readSpecs(data);

  return (
    <EntryFrame
      entry={entry}
      data={data}
      basePath={basePath}
      lang={lang}
      defaultLang={defaultLang}
      backLabel={backLabel}
      tagsEnabled={tagsEnabled}
    >
      {specs.length > 0 ? (
        <section aria-label="Specifications" className="mt-8">
          <dl className="grid gap-3 sm:grid-cols-2">
            {specs.map((spec, index) => (
              <div
                key={`${spec.label}-${index}`}
                className="rounded-2xl border border-border/80 bg-card p-5 shadow-sm"
              >
                <dt className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">
                  {spec.label}
                </dt>
                <dd className="mt-1.5 text-sm font-medium text-card-foreground">{spec.value}</dd>
              </div>
            ))}
          </dl>
        </section>
      ) : null}
    </EntryFrame>
  );
}

registerContentTemplate('comparison', ComparisonTemplate);
registerContentTemplate('alternative', AlternativeTemplate);
registerContentTemplate('item', ItemTemplate);
