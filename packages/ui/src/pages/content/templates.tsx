import type { ComponentType } from 'react'
import { Link } from '../../router'
import {
  CONTENT_ARTICLE_CLASS,
  CONTENT_ARTICLE_STYLES,
  CONTENT_FOCUS_RING,
} from './contentArticleStyles'
import {
  DEFAULT_CONTENT_TEMPLATE,
  entryExtrasFromData,
  formatContentDate,
  type ContentAlternate,
  type ContentBreadcrumb,
  type ContentCard,
  type ContentDetail,
} from './content-props'
import {
  ContentFaqSection,
  ContentKeyFactsSection,
  ContentLastVerified,
} from './content-extras'
import { detailPath, indexPath, tagPath } from './content-url'
import { ContentAlternateLinks } from './content-seo'

/**
 * Props handed to every content entry template. The shell (ContentEntry) owns
 * head metadata, JSON-LD and the <main> wrapper; a template renders the page
 * body below <main> and may use any loader-provided field.
 */
export interface ContentEntryTemplateProps {
  entry: ContentDetail
  data: Record<string, unknown>
  collection: string
  basePath: string
  lang: string
  defaultLang: string
  siteURL: string
  alternates: ContentAlternate[]
  heading: string
  backLabel: string
  related: ContentCard[]
  prev: ContentCard | null
  next: ContentCard | null
  breadcrumbs: ContentBreadcrumb[]
  /** False when the collection disabled tag pages; tags stay as plain badges. */
  tagsEnabled?: boolean
}

export type ContentTemplateComponent = ComponentType<ContentEntryTemplateProps>

/**
 * Default article template: the original content detail body, unchanged
 * visually, plus the internal-links block (breadcrumbs, related entries,
 * prev/next) when the loader supplied them.
 */
export function ArticleTemplate(props: ContentEntryTemplateProps) {
  const {
    entry,
    data,
    alternates,
    siteURL,
    defaultLang,
    lang,
    basePath,
    heading,
    backLabel,
    related,
    prev,
    next,
    breadcrumbs,
    tagsEnabled = true,
  } = props
  const dateText = formatContentDate(entry.published_at)
  const { faqs, keyFacts, lastVerified } = entryExtrasFromData(data)
  const indexHref = indexPath(basePath, lang, defaultLang)
  const tagClass =
    'w-fit inline-flex items-center rounded-full border border-border/70 bg-muted/70 px-2.5 py-1 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground transition-colors'

  return (
    <>
      {breadcrumbs.length > 0 ? (
        <nav aria-label="Breadcrumb" className="mb-5">
          <ol className="flex flex-wrap items-baseline gap-1.5 text-sm text-muted-foreground">
            {breadcrumbs.map((crumb, index) => (
              <li key={`${crumb.url}-${index}`} className="flex items-baseline gap-1.5">
                {index > 0 ? <span aria-hidden="true" className="shrink-0 text-border">/</span> : null}
                {index === breadcrumbs.length - 1 ? (
                  <span aria-current="page" className="text-foreground">
                    {crumb.name}
                  </span>
                ) : (
                  <Link
                    to={crumb.url as never}
                    className={`underline-offset-4 hover:text-foreground hover:underline ${CONTENT_FOCUS_RING}`}
                  >
                    {crumb.name}
                  </Link>
                )}
              </li>
            ))}
          </ol>
        </nav>
      ) : null}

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
            {dateText ? (
              <time dateTime={entry.published_at ?? undefined}>{dateText}</time>
            ) : null}
            {lastVerified ? <ContentLastVerified value={lastVerified} /> : null}
          </p>
        ) : null}
        {alternates.length > 1 ? (
          <nav aria-label="Languages" className="mt-5 flex gap-2 text-sm">
            {alternates.map((a) => (
              <Link
                key={a.lang}
                to={a.url as never}
                className={
                  a.lang === lang
                    ? 'rounded-full bg-primary/10 px-3 py-1 font-semibold text-primary'
                    : `rounded-full px-3 py-1 text-muted-foreground hover:bg-muted hover:text-foreground ${CONTENT_FOCUS_RING}`
                }
              >
                {a.lang}
              </Link>
            ))}
          </nav>
        ) : null}
      </header>

      <ContentKeyFactsSection facts={keyFacts} className="mt-8" />

      {entry.cover_url ? (
        <img
          src={entry.cover_url}
          alt={entry.title}
          fetchPriority="high"
          className="mt-8 w-full rounded-2xl border border-border/70 object-cover shadow-sm"
        />
      ) : null}

      <div
        className={`${CONTENT_ARTICLE_CLASS} mt-8`}
        dangerouslySetInnerHTML={{ __html: entry.content_html }}
      />

      <ContentFaqSection faqs={faqs} className="mt-12 border-t border-border/70 pt-10" />

      {related.length > 0 ? (
        <section aria-labelledby="content-related-heading" className="mt-14 border-t border-border/70 pt-10">
          <h2
            id="content-related-heading"
            className="text-xl font-semibold tracking-tight text-foreground"
          >
            Related
          </h2>
          <ul className="mt-5 grid gap-4 sm:grid-cols-2">
            {related.map((item) => {
              const itemLang = item.lang || lang
              return (
                <li key={`${itemLang}/${item.slug}`}>
                  <Link
                    to={detailPath(basePath, itemLang, item.slug, defaultLang) as never}
                    className={`block h-full rounded-2xl border border-border/80 bg-card p-5 shadow-sm transition-all hover:-translate-y-0.5 hover:border-primary/35 hover:shadow-md ${CONTENT_FOCUS_RING}`}
                  >
                    <span className="block text-base font-semibold text-foreground">{item.title}</span>
                    {item.excerpt ? (
                      <span className="mt-1.5 block text-sm leading-6 text-muted-foreground">
                        {item.excerpt}
                      </span>
                    ) : null}
                  </Link>
                </li>
              )
            })}
          </ul>
        </section>
      ) : null}

      {prev || next ? (
        <nav
          aria-label="Adjacent entries"
          className="mt-12 flex items-center justify-between gap-4 border-t border-border/70 pt-6"
        >
          {prev ? (
            <Link
              to={detailPath(basePath, prev.lang || lang, prev.slug, defaultLang) as never}
              className={`inline-flex h-10 max-w-[48%] items-center rounded-xl border border-border bg-card px-4 text-sm font-semibold text-foreground shadow-sm transition-colors hover:border-primary/40 hover:text-primary ${CONTENT_FOCUS_RING}`}
            >
              ← {prev.title}
            </Link>
          ) : (
            <span aria-hidden="true" />
          )}
          {next ? (
            <Link
              to={detailPath(basePath, next.lang || lang, next.slug, defaultLang) as never}
              className={`inline-flex h-10 max-w-[48%] items-center rounded-xl border border-border bg-card px-4 text-sm font-semibold text-foreground shadow-sm transition-colors hover:border-primary/40 hover:text-primary ${CONTENT_FOCUS_RING}`}
            >
              {next.title} →
            </Link>
          ) : (
            <span aria-hidden="true" />
          )}
        </nav>
      ) : null}

      <style dangerouslySetInnerHTML={{ __html: CONTENT_ARTICLE_STYLES }} />
      <ContentAlternateLinks alternates={alternates} siteURL={siteURL} defaultLang={defaultLang} />
    </>
  )
}

// --- Template registry -----------------------------------------------------
//
// Sites register per-collection templates (comparison, item, ...) against a
// stable name; the content loader carries `template` in props and ContentEntry
// resolves it here. `article` is always registered as the default/fallback.

const contentTemplateRegistry = new Map<string, ContentTemplateComponent>([
  [DEFAULT_CONTENT_TEMPLATE, ArticleTemplate],
])

const warnedTemplates = new Set<string>()

function templateKey(name: string | undefined): string {
  const key = (name ?? '').trim()
  return key === '' ? DEFAULT_CONTENT_TEMPLATE : key
}

/** Registers (or replaces) a content entry template by loader `template` name. */
export function registerContentTemplate(name: string, component: ContentTemplateComponent): void {
  const key = (name ?? '').trim()
  if (key === '') {
    throw new Error('[ploykit/ui] content template name must not be empty')
  }
  contentTemplateRegistry.set(key, component)
  warnedTemplates.delete(key)
}

/**
 * Removes a custom template registration. The built-in `article` template
 * cannot be unregistered (it is the fallback target).
 */
export function unregisterContentTemplate(name: string): boolean {
  const key = (name ?? '').trim()
  if (key === '' || key === DEFAULT_CONTENT_TEMPLATE) return false
  return contentTemplateRegistry.delete(key)
}

/** Names currently registered (sorted; includes `article`). */
export function listContentTemplates(): string[] {
  return Array.from(contentTemplateRegistry.keys()).sort()
}

/**
 * Resolves a template by name. Unknown names (or empty) fall back to
 * `article`; an unknown non-default name logs a console.warn once per name so
 * a misconfigured site is discoverable without flooding the render loop.
 */
export function getContentTemplate(name: string | undefined): ContentTemplateComponent {
  const key = templateKey(name)
  const found = contentTemplateRegistry.get(key)
  if (found) return found
  if (!warnedTemplates.has(key)) {
    warnedTemplates.add(key)
    console.warn(
      `[ploykit/ui] content template "${key}" is not registered; falling back to "${DEFAULT_CONTENT_TEMPLATE}"`,
    )
  }
  return contentTemplateRegistry.get(DEFAULT_CONTENT_TEMPLATE) ?? ArticleTemplate
}

/**
 * Resolves a template with optional per-site overrides (checked before the
 * global registry). Unknown names fall back to the override/default `article`
 * template with the same once-per-name warning.
 */
export function resolveContentTemplate(
  name: string | undefined,
  overrides?: Record<string, ContentTemplateComponent>,
): ContentTemplateComponent {
  const key = templateKey(name)
  const override = overrides?.[key]
  if (override) return override
  const registered = contentTemplateRegistry.get(key)
  if (registered) return registered
  const fallback =
    overrides?.[DEFAULT_CONTENT_TEMPLATE] ??
    contentTemplateRegistry.get(DEFAULT_CONTENT_TEMPLATE) ??
    ArticleTemplate
  if (!warnedTemplates.has(key)) {
    warnedTemplates.add(key)
    console.warn(
      `[ploykit/ui] content template "${key}" is not registered; falling back to "${DEFAULT_CONTENT_TEMPLATE}"`,
    )
  }
  return fallback
}
