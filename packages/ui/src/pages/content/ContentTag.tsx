import { Link } from '../../router'
import { useJsonLd } from '@ploykit/hooks'
import { CONTENT_FOCUS_RING } from './contentArticleStyles'
import {
  asBasePath,
  asCount,
  asLang,
  asLanguages,
  asString,
  asTag,
  collectionLabel,
  DEFAULT_CONTENT_LANG,
  entriesFromPayload,
} from './content-props'
import { indexPath, tagPath } from './content-url'
import {
  alternatesForLanguages,
  ContentAlternateLinks,
  useContentHead,
} from './content-seo'
import { ContentCardItem } from './ContentIndex'

export interface ContentTagProps {
  // Loader props (normalized defensively).
  collection?: unknown
  tag?: unknown
  entries?: unknown
  count?: unknown
  lang?: unknown
  defaultLang?: unknown
  siteLang?: unknown
  siteURL?: unknown
  languages?: unknown
  basePath?: unknown
  // Presentation props (theme slots).
  siteName?: string
  heading?: string
  emptyText?: string
  className?: string
}

function ContentTagView(props: ContentTagProps) {
  const collection = asString(props.collection)
  const tag = asTag(props.tag)
  const defaultLang = asString(props.defaultLang) || DEFAULT_CONTENT_LANG
  const lang = asLang(props.lang, defaultLang)
  const basePath = asBasePath(props.basePath, collection)
  const entries = entriesFromPayload(props.entries)
  const count = asCount(props.count, entries.length) || entries.length
  const languages = asLanguages(props.languages, defaultLang)
  const siteURL = asString(props.siteURL)
  const heading = props.heading ?? collectionLabel(collection)
  const tagAlternates = alternatesForLanguages(languages, (l) =>
    tag ? tagPath(basePath, l, tag, defaultLang) : indexPath(basePath, l, defaultLang),
  )

  useContentHead({
    title: `Tag: ${tag}${props.siteName ? ` | ${props.siteName}` : ''}`,
    description: `Posts tagged ${tag}.`,
    canonical: tagPath(basePath, lang, tag, defaultLang),
    // Thin tag pages are noindexed; always pass an explicit value because the
    // robots tag is sticky across SPA navigation.
    robots: count < 2 ? 'noindex, follow' : 'index, follow',
    lang,
    siteURL,
    siteLang: asString(props.siteLang) || undefined,
    siteName: props.siteName,
  })
  // Clear any previous entry's JSON-LD on SPA navigation to a tag page.
  useJsonLd(false)

  return (
    <main
      className={`mx-auto w-full max-w-7xl flex-1 px-4${props.className ? ` ${props.className}` : ''}`}
      data-collection={collection || undefined}
    >
      <header className="border-b border-border py-12">
        <p className="text-sm text-muted-foreground">
          <Link
            to={indexPath(basePath, lang, defaultLang) as never}
            className={`underline-offset-4 hover:text-foreground hover:underline ${CONTENT_FOCUS_RING}`}
          >
            ← {heading}
          </Link>
        </p>
        <h1 className="mt-3 text-3xl font-bold tracking-tight text-foreground md:text-4xl">
          Tag: {tag}
        </h1>
        <p className="mt-3 text-sm text-muted-foreground">
          {count} post{count === 1 ? '' : 's'}
        </p>
        {languages.length > 1 ? (
          <nav aria-label="Languages" className="mt-4 flex gap-3 text-sm">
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
      </header>

      {entries.length === 0 ? (
        <p className="py-20 text-center text-sm text-muted-foreground">
          {props.emptyText ?? 'No entries with this tag yet.'}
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
      <ContentAlternateLinks
        alternates={tagAlternates}
        siteURL={siteURL}
        defaultLang={defaultLang}
      />
    </main>
  )
}

export function ContentTag(props: ContentTagProps) {
  return <ContentTagView {...props} />
}

export function ContentTagLang(props: ContentTagProps) {
  return <ContentTagView {...props} />
}
