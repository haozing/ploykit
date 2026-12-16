import { Link } from '../../router'
import { useJsonLd } from '@ploykit/hooks'
import {
  CONTENT_CARD_SHADOW,
  CONTENT_CARD_SHADOW_HOVER,
  CONTENT_FOCUS_RING,
} from './contentArticleStyles'
import {
  asBasePath,
  asLanguages,
  asPage,
  asString,
  asTotalPages,
  DEFAULT_CONTENT_LANG,
  collectionLabel,
  entriesFromPayload,
  formatContentDate,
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
}

export function ContentCardItem({
  entry,
  lang,
  defaultLang,
  basePath,
}: {
  entry: ContentCardData
  lang: string
  defaultLang: string
  basePath: string
}) {
  const dateText = formatContentDate(entry.published_at)
  const cardLang = entry.lang || lang
  const href = detailPath(basePath, cardLang, entry.slug, defaultLang)
  return (
    <article
      className={`group relative h-full overflow-hidden rounded-2xl border border-border bg-card transition-all hover:-translate-y-0.5 ${CONTENT_CARD_SHADOW} ${CONTENT_CARD_SHADOW_HOVER}`}
    >
      <Link to={href as never} aria-label={entry.title} className={`absolute inset-0 ${CONTENT_FOCUS_RING}`} />
      <div className="pointer-events-none relative flex h-full flex-col">
        <div className="aspect-[16/10] w-full overflow-hidden bg-[#faf8f3]">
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
              className="flex h-full w-full items-center justify-center bg-[radial-gradient(ellipse_60%_80%_at_50%_35%,rgba(139,92,246,0.07)_0%,transparent_65%)]"
            >
              <span className="text-3xl text-muted-foreground/40">✦</span>
            </div>
          )}
        </div>
        <div className="flex flex-1 flex-col gap-2 p-5">
          {entry.tags.length > 0 ? (
            <div className="pointer-events-auto flex flex-wrap gap-1.5">
              {entry.tags.map((tag) => (
                <Link
                  key={tag}
                  to={tagPath(basePath, cardLang, tag, defaultLang) as never}
                  className={`relative w-fit inline-flex items-center rounded-full bg-muted px-2.5 py-1 text-xs font-semibold text-muted-foreground transition-colors hover:bg-muted hover:text-foreground ${CONTENT_FOCUS_RING}`}
                >
                  {tag}
                </Link>
              ))}
            </div>
          ) : null}
          <h2 className="text-base font-semibold leading-snug tracking-tight text-foreground group-hover:underline group-hover:underline-offset-4">
            {entry.title}
          </h2>
          {entry.excerpt ? (
            <p className="line-clamp-3 text-sm leading-6 text-muted-foreground">{entry.excerpt}</p>
          ) : null}
          {dateText ? (
            <p className="mt-auto pt-1 text-xs text-muted-foreground">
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

  const canonical =
    page > 1
      ? pagePath(basePath, lang, page, defaultLang)
      : indexPath(basePath, lang, defaultLang)
  const title = `${heading}${page > 1 ? ` — Page ${page}` : ''}${props.siteName ? ` | ${props.siteName}` : ''}`

  useContentHead({
    title,
    description,
    canonical,
    robots: 'index, follow',
    lang,
    siteURL,
    siteLang,
    siteName: props.siteName,
  })
  // Clear any previous entry's JSON-LD on SPA navigation to a list page.
  useJsonLd(false)

  const newerTo =
    page === 2
      ? indexPath(basePath, lang, defaultLang)
      : pagePath(basePath, lang, page - 1, defaultLang)
  const olderTo = pagePath(basePath, lang, page + 1, defaultLang)
  const showPager = totalPages > 1
  // hreflang alternates point at the same page number in every published
  // language (page 1 is the index path).
  const listAlternates = alternatesForLanguages(languages, (l) =>
    page > 1 ? pagePath(basePath, l, page, defaultLang) : indexPath(basePath, l, defaultLang),
  )

  return (
    <main
      className={`mx-auto w-full max-w-7xl flex-1 px-4${props.className ? ` ${props.className}` : ''}`}
      data-collection={collection || undefined}
    >
      <header className="relative overflow-hidden border-b border-border">
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0"
          style={{
            background:
              'radial-gradient(ellipse 55% 70% at 78% 25%, rgba(139,92,246,0.08) 0%, transparent 62%), radial-gradient(ellipse 45% 55% at 10% 90%, rgba(99,102,241,0.05) 0%, transparent 60%)',
          }}
        />
        <div className="relative py-14 text-center">
          <h1 className="text-3xl font-bold tracking-tight text-foreground md:text-4xl">{heading}</h1>
          {description ? (
            <p className="mx-auto mt-4 max-w-2xl text-sm leading-7 text-muted-foreground md:text-base">
              {description}
            </p>
          ) : null}
          {languages.length > 1 ? (
            <nav aria-label="Languages" className="mt-5 flex justify-center gap-3 text-sm">
              {languages.map((l) => (
                <Link
                  key={l}
                  to={indexPath(basePath, l, defaultLang) as never}
                  className={
                    l === lang
                      ? 'font-semibold text-foreground'
                      : `text-muted-foreground hover:text-foreground ${CONTENT_FOCUS_RING}`
                  }
                >
                  {l}
                </Link>
              ))}
            </nav>
          ) : null}
        </div>
      </header>

      {entries.length === 0 ? (
        <p className="py-20 text-center text-sm text-muted-foreground">
          {props.emptyText ?? 'No entries yet — check back soon.'}
        </p>
      ) : (
        <ul className="grid gap-6 py-12 sm:grid-cols-2 lg:grid-cols-3">
          {entries.map((entry) => (
            <li key={`${entry.lang}/${entry.slug}`}>
              <ContentCardItem
                entry={entry}
                lang={lang}
                defaultLang={defaultLang}
                basePath={basePath}
              />
            </li>
          ))}
        </ul>
      )}

      {showPager ? (
        <nav
          aria-label={`${heading} pagination`}
          className="flex items-center justify-between border-t border-border py-8"
        >
          {page > 1 ? (
            <Link
              to={newerTo as never}
              className={`inline-flex h-10 items-center rounded-xl border border-border bg-card px-5 text-sm font-semibold text-foreground transition-colors hover:border-primary/50 hover:text-foreground ${CONTENT_FOCUS_RING}`}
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
              className={`inline-flex h-10 items-center rounded-xl border border-border bg-card px-5 text-sm font-semibold text-foreground transition-colors hover:border-primary/50 hover:text-foreground ${CONTENT_FOCUS_RING}`}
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
