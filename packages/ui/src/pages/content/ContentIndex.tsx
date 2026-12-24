import { Link } from '../../router'
import { useJsonLd } from '@ploykit/hooks'
import { BookOpen } from 'lucide-react'
import {
  CONTENT_CARD_SHADOW,
  CONTENT_CARD_SHADOW_HOVER,
  CONTENT_FOCUS_RING,
} from './contentArticleStyles'
import {
  absoluteURL,
  asBasePath,
  asImageDimension,
  asLanguages,
  asPage,
  asString,
  asTagsEnabled,
  asTotalPages,
  DEFAULT_CONTENT_LANG,
  collectionLabel,
  entriesFromPayload,
  formatContentDate,
  presentationString,
  type ContentCard as ContentCardData,
} from './content-props'
import { detailPath, indexPath, pagePath, tagPath } from './content-url'
import {
  alternatesForLanguages,
  ContentAlternateLinks,
  ContentPaginationLinks,
  useContentHead,
} from './content-seo'

export interface ContentIndexProps {
  // Loader props (normalized defensively).
  collection?: unknown
  entries?: unknown
  page?: unknown
  totalPages?: unknown
  lang?: unknown
  defaultLang?: unknown
  siteLang?: unknown
  siteURL?: unknown
  languages?: unknown
  basePath?: unknown
  // Presentation props (theme slots).
  siteName?: string
  heading?: string
  description?: string
  emptyText?: string
  className?: string
  tagsEnabled?: unknown
  ogImage?: unknown
  ogImageAlt?: unknown
  ogImageWidth?: unknown
  ogImageHeight?: unknown
}

export function ContentCardItem({
  entry,
  lang,
  defaultLang,
  basePath,
  tagsEnabled = true,
}: {
  entry: ContentCardData
  lang: string
  defaultLang: string
  basePath: string
  tagsEnabled?: boolean
}) {
  const dateText = formatContentDate(entry.published_at)
  const cardLang = entry.lang || lang
  const href = detailPath(basePath, cardLang, entry.slug, defaultLang)
  const tagClass =
    'relative w-fit inline-flex items-center rounded-full border border-border/70 bg-muted/70 px-2.5 py-1 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground transition-colors'
  return (
    <article
      className={`group relative h-full overflow-hidden rounded-2xl border border-border/80 bg-card transition-all duration-200 hover:-translate-y-0.5 hover:border-primary/30 ${CONTENT_CARD_SHADOW} ${CONTENT_CARD_SHADOW_HOVER}`}
    >
      <Link to={href as never} aria-label={entry.title} className={`absolute inset-0 ${CONTENT_FOCUS_RING}`} />
      <div className="pointer-events-none relative flex h-full flex-col">
        <div className="aspect-[16/9] w-full overflow-hidden bg-muted/50">
          {entry.cover_url ? (
            <img
              src={entry.cover_url}
              alt={entry.title}
              loading="lazy"
              className="h-full w-full object-cover transition-transform duration-500 group-hover:scale-105"
            />
          ) : (
            <div
              aria-hidden="true"
              className="flex h-full w-full items-center justify-center"
              style={{
                background:
                  'radial-gradient(ellipse 70% 90% at 30% 15%, color-mix(in oklab, var(--primary) 18%, transparent) 0%, transparent 60%), linear-gradient(135deg, color-mix(in oklab, var(--primary) 7%, var(--muted)) 0%, var(--card) 100%)',
              }}
            >
              <span className="flex size-12 items-center justify-center rounded-2xl border border-white/40 bg-white/50 text-primary/60 shadow-sm backdrop-blur-sm">
                <BookOpen size={22} aria-hidden="true" />
              </span>
            </div>
          )}
        </div>
        <div className="flex flex-1 flex-col gap-2.5 p-5 md:p-6">
          {entry.tags.length > 0 ? (
            <div className="pointer-events-auto flex flex-wrap gap-1.5">
              {entry.tags.map((tag) =>
                tagsEnabled ? (
                  <Link
                    key={tag}
                    to={tagPath(basePath, cardLang, tag, defaultLang) as never}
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
          <h2 className="text-lg font-semibold leading-snug tracking-tight text-foreground group-hover:text-primary">
            {entry.title}
          </h2>
          {entry.excerpt ? (
            <p className="line-clamp-3 text-sm leading-6 text-muted-foreground">{entry.excerpt}</p>
          ) : null}
          {dateText ? (
            <p className="mt-auto flex items-center gap-1.5 pt-2 text-xs text-muted-foreground">
              <time dateTime={entry.published_at ?? undefined}>{dateText}</time>
            </p>
          ) : null}
        </div>
      </div>
    </article>
  )
}

function ContentIndexView(props: ContentIndexProps) {
  const collection = asString(props.collection)
  const entries = entriesFromPayload(props.entries)
  const defaultLang = asString(props.defaultLang) || DEFAULT_CONTENT_LANG
  const lang = asString(props.lang) || defaultLang
  const basePath = asBasePath(props.basePath, collection)
  const totalPages = asTotalPages(props.totalPages, 1)
  const page = Math.min(asPage(props.page, 1), totalPages)
  const languages = asLanguages(props.languages, defaultLang)
  const siteURL = asString(props.siteURL)
  const siteLang = asString(props.siteLang) || undefined
  const heading = props.heading ?? collectionLabel(collection)
  const description = props.description ?? ''
  const tagsEnabled = asTagsEnabled(props.tagsEnabled)
  const ogImage = presentationString(props.ogImage)
  const ogImageAlt = presentationString(props.ogImageAlt)
  const ogImageWidth = asImageDimension(props.ogImageWidth)
  const ogImageHeight = asImageDimension(props.ogImageHeight)

  const canonical =
    page > 1
      ? pagePath(basePath, lang, page, defaultLang)
      : indexPath(basePath, lang, defaultLang)
  const languageSuffix = lang && lang !== defaultLang ? ` (${lang})` : ''
  const pageSuffix = page > 1 ? ` — Page ${page}` : ''
  const title = `${heading}${pageSuffix}${languageSuffix}${props.siteName ? ` | ${props.siteName}` : ''}`
  const metaParts = [
    page > 1 ? `Page ${page}` : '',
    lang && lang !== defaultLang ? lang : '',
  ].filter(Boolean)
  const metaDescription = metaParts.length > 0
    ? `${description.replace(/[.!?]\s*$/, '')} — ${metaParts.join(' · ')}.`
    : description

  useContentHead({
    title,
    description: metaDescription,
    canonical,
    robots: 'index, follow',
    lang,
    siteURL,
    siteLang,
    siteName: props.siteName,
    ogImage: ogImage || undefined,
    ogImageAlt: ogImageAlt || undefined,
    ogImageWidth: ogImage ? ogImageWidth : undefined,
    ogImageHeight: ogImage ? ogImageHeight : undefined,
  })
  // CollectionPage + ItemList keeps the listing eligible for rich results.
  useJsonLd({
    '@context': 'https://schema.org',
    '@type': 'CollectionPage',
    name: `${heading}${pageSuffix}${languageSuffix}`,
    description: metaDescription || `${heading} from ${props.siteName ?? 'this site'}`,
    url: siteURL ? absoluteURL(canonical, siteURL) : canonical,
    inLanguage: lang,
    ...(props.siteName
      ? { isPartOf: { '@type': 'WebSite', name: props.siteName, url: siteURL || undefined } }
      : {}),
    mainEntity: {
      '@type': 'ItemList',
      itemListElement: entries.map((entry, index) => {
        const href = detailPath(basePath, entry.lang || lang, entry.slug, defaultLang)
        return {
          '@type': 'ListItem',
          position: index + 1,
          name: entry.title,
          url: siteURL ? absoluteURL(href, siteURL) : href,
        }
      }),
    },
  })

  const newerTo =
    page === 2
      ? indexPath(basePath, lang, defaultLang)
      : pagePath(basePath, lang, page - 1, defaultLang)
  const olderTo = pagePath(basePath, lang, page + 1, defaultLang)
  const showPager = totalPages > 1
  // hreflang alternates point at page 1 in every published language (language
  // lists do not expose per-language page counts, so paged pages skip
  // alternates rather than pointing at a page that may not exist).
  const listAlternates =
    page === 1
      ? alternatesForLanguages(languages, (l) => indexPath(basePath, l, defaultLang))
      : []

  return (
    <main className="w-full flex-1" data-collection={collection || undefined}>
      <header className="relative overflow-hidden border-b border-border/70">
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0"
          style={{
            background:
              'radial-gradient(ellipse 60% 80% at 82% 10%, color-mix(in oklab, var(--primary) 15%, transparent) 0%, transparent 65%), radial-gradient(ellipse 45% 60% at 8% 95%, color-mix(in oklab, var(--primary) 8%, transparent) 0%, transparent 65%)',
          }}
        />
        <div className="relative mx-auto max-w-4xl px-4 py-14 text-center md:py-20">
          <p className="text-xs font-semibold uppercase tracking-[0.2em] text-primary">Collection</p>
          <h1 className="mt-3 text-3xl font-bold tracking-tight text-foreground md:text-5xl">{heading}</h1>
          {description ? (
            <p className="mx-auto mt-4 max-w-2xl text-base leading-7 text-muted-foreground">
              {description}
            </p>
          ) : null}
          {languages.length > 1 ? (
            <nav aria-label="Languages" className="mt-6 flex justify-center gap-3 text-sm">
              {languages.map((l) => (
                <a
                  key={l}
                  href={indexPath(basePath, l, defaultLang)}
                  aria-current={l === lang ? 'page' : undefined}
                  className={
                    l === lang
                      ? 'rounded-full bg-primary/10 px-3 py-1 font-semibold text-primary'
                      : `rounded-full px-3 py-1 text-muted-foreground hover:bg-muted hover:text-foreground ${CONTENT_FOCUS_RING}`
                  }
                >
                  {l}
                </a>
              ))}
            </nav>
          ) : null}
        </div>
      </header>

      <div className={`mx-auto w-full max-w-7xl px-4${props.className ? ` ${props.className}` : ''}`}>
        {entries.length === 0 ? (
          <p className="py-24 text-center text-sm text-muted-foreground">
            {props.emptyText ?? 'No entries yet — check back soon.'}
          </p>
        ) : (
          <ul className="grid gap-6 py-12 md:grid-cols-2 lg:grid-cols-3">
            {entries.map((entry) => (
              <li key={`${entry.lang}/${entry.slug}`}>
                <ContentCardItem
                  entry={entry}
                  lang={lang}
                  defaultLang={defaultLang}
                  basePath={basePath}
                  tagsEnabled={tagsEnabled}
                />
              </li>
            ))}
          </ul>
        )}

        {showPager ? (
          <nav
            aria-label={`${heading} pagination`}
            className="flex items-center justify-between border-t border-border/70 py-8"
          >
            {page > 1 ? (
              <Link
                to={newerTo as never}
                className={`inline-flex h-10 items-center rounded-xl border border-border bg-card px-5 text-sm font-semibold text-foreground shadow-sm transition-colors hover:border-primary/40 hover:text-primary ${CONTENT_FOCUS_RING}`}
              >
                ← Newer
              </Link>
            ) : (
              <span aria-hidden="true" />
            )}
            <span className="text-xs tabular-nums text-muted-foreground">
              Page {page} of {totalPages}
            </span>
            {page < totalPages ? (
              <Link
                to={olderTo as never}
                className={`inline-flex h-10 items-center rounded-xl border border-border bg-card px-5 text-sm font-semibold text-foreground shadow-sm transition-colors hover:border-primary/40 hover:text-primary ${CONTENT_FOCUS_RING}`}
              >
                Older →
              </Link>
            ) : (
              <span aria-hidden="true" />
            )}
          </nav>
        ) : null}
        <ContentPaginationLinks
          siteURL={siteURL}
          prev={page > 1 ? newerTo : undefined}
          next={page < totalPages ? olderTo : undefined}
        />
        <ContentAlternateLinks
          alternates={listAlternates}
          siteURL={siteURL}
          defaultLang={defaultLang}
        />
      </div>
    </main>
  )
}

export function ContentIndex(props: ContentIndexProps) {
  return <ContentIndexView {...props} />
}

// Distinct component names give each route a stable pageId. The props-on-
// navigation bridge keys by pageId, so sharing one component across four
// routes would make their props collide.
export function ContentIndexPaged(props: ContentIndexProps) {
  return <ContentIndexView {...props} />
}

export function ContentIndexLang(props: ContentIndexProps) {
  return <ContentIndexView {...props} />
}

export function ContentIndexLangPaged(props: ContentIndexProps) {
  return <ContentIndexView {...props} />
}
