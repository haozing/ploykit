import { Link } from '../../router'
import { useJsonLd } from '@ploykit/hooks'
import { CONTENT_FOCUS_RING } from './contentArticleStyles'
import {
  absoluteURL,
  asBasePath,
  asCount,
  asImageDimension,
  asLang,
  asLanguages,
  asString,
  asTag,
  asTagsEnabled,
  collectionLabel,
  DEFAULT_CONTENT_LANG,
  entriesFromPayload,
  presentationString,
} from './content-props'
import { detailPath, indexPath, tagPath } from './content-url'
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
  tagsEnabled?: unknown
  ogImage?: unknown
  ogImageAlt?: unknown
  ogImageWidth?: unknown
  ogImageHeight?: unknown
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
  const tagsEnabled = asTagsEnabled(props.tagsEnabled)
  const ogImage = presentationString(props.ogImage)
  const ogImageAlt = presentationString(props.ogImageAlt)
  const ogImageWidth = asImageDimension(props.ogImageWidth)
  const ogImageHeight = asImageDimension(props.ogImageHeight)
  const languageSuffix = lang && lang !== defaultLang ? ` (${lang})` : ''
  const title = `Tag: ${tag} · ${heading}${languageSuffix}${props.siteName ? ` | ${props.siteName}` : ''}`
  const description = `Browse ${heading} posts tagged ${tag}${props.siteName ? ` on ${props.siteName}` : ''}${languageSuffix}.`
  const tagAlternates = alternatesForLanguages(languages, (l) =>
    tag ? tagPath(basePath, l, tag, defaultLang) : indexPath(basePath, l, defaultLang),
  )

  useContentHead({
    title,
    description,
    canonical: tagPath(basePath, lang, tag, defaultLang),
    // Thin tag pages are noindexed; always pass an explicit value because the
    // robots tag is sticky across SPA navigation.
    robots: count < 2 ? 'noindex, follow' : 'index, follow',
    lang,
    siteURL,
    siteLang: asString(props.siteLang) || undefined,
    siteName: props.siteName,
    ogImage: ogImage || undefined,
    ogImageAlt: ogImageAlt || undefined,
    ogImageWidth: ogImage ? ogImageWidth : undefined,
    ogImageHeight: ogImage ? ogImageHeight : undefined,
  })
  // Tag pages mirror the collection page's CollectionPage + ItemList schema.
  const canonicalTag = tagPath(basePath, lang, tag, defaultLang)
  useJsonLd({
    '@context': 'https://schema.org',
    '@type': 'CollectionPage',
    name: `Tag: ${tag} · ${heading}${languageSuffix}`,
    description,
    url: siteURL ? absoluteURL(canonicalTag, siteURL) : canonicalTag,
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

  return (
    <main className="w-full flex-1" data-collection={collection || undefined}>
      <header className="relative overflow-hidden border-b border-border/70">
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0"
          style={{
            background:
              'radial-gradient(ellipse 55% 80% at 82% 10%, color-mix(in oklab, var(--primary) 13%, transparent) 0%, transparent 65%)',
          }}
        />
        <div className="relative mx-auto max-w-4xl px-4 py-12 md:py-16">
          <p className="text-sm text-muted-foreground">
            <Link
              to={indexPath(basePath, lang, defaultLang) as never}
              className={`underline-offset-4 hover:text-foreground hover:underline ${CONTENT_FOCUS_RING}`}
            >
              ← {heading}
            </Link>
          </p>
          <p className="mt-6 text-xs font-semibold uppercase tracking-[0.2em] text-primary">Topic</p>
          <h1 className="mt-2 text-3xl font-bold tracking-tight text-foreground md:text-5xl">
            Tag: {tag}
          </h1>
          <p className="mt-3 text-sm text-muted-foreground">
            {count} post{count === 1 ? '' : 's'}
          </p>
          {languages.length > 1 ? (
            <nav aria-label="Languages" className="mt-5 flex gap-3 text-sm">
              {languages.map((l) => (
                <a
                  key={l}
                  href={tagPath(basePath, l, tag, defaultLang)}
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
            {props.emptyText ?? 'No entries with this tag yet.'}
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
        <ContentAlternateLinks
          alternates={tagAlternates}
          siteURL={siteURL}
          defaultLang={defaultLang}
        />
      </div>
    </main>
  )
}

export function ContentTag(props: ContentTagProps) {
  return <ContentTagView {...props} />
}

export function ContentTagLang(props: ContentTagProps) {
  return <ContentTagView {...props} />
}
