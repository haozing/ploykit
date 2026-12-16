import { useMemo } from 'react'
import { useJsonLd } from '@ploykit/hooks'
import { Link } from '../../router'
import {
  CONTENT_ARTICLE_CLASS,
  CONTENT_ARTICLE_STYLES,
  CONTENT_FOCUS_RING,
} from './contentArticleStyles'
import {
  absoluteURL,
  alternatesFromPayload,
  asBasePath,
  asData,
  asLang,
  asOgImage,
  asString,
  asTemplate,
  collectionLabel,
  DEFAULT_CONTENT_LANG,
  entryFromPayload,
  formatContentDate,
} from './content-props'
import { detailPath, indexPath, tagPath } from './content-url'
import {
  ContentAlternateLinks,
  contentBreadcrumbJsonLd,
  contentJsonLdNodes,
  contentPostingJsonLd,
  useContentHead,
} from './content-seo'

export interface ContentEntryProps {
  // Loader props (normalized defensively).
  collection?: unknown
  entry?: unknown
  template?: unknown
  data?: unknown
  ogImage?: unknown
  siteURL?: unknown
  lang?: unknown
  defaultLang?: unknown
  siteLang?: unknown
  alternates?: unknown
  basePath?: unknown
  // Presentation props (theme slots).
  siteName?: string
  heading?: string
  backLabel?: string
  className?: string
}

function ContentEntryView(props: ContentEntryProps) {
  const entry = useMemo(() => entryFromPayload(props.entry), [props.entry])
  const alternates = alternatesFromPayload(props.alternates)
  const defaultLang =
    asString(props.defaultLang) || (entry?.lang ?? DEFAULT_CONTENT_LANG)
  const lang = entry?.lang || asLang(props.lang, defaultLang)
  const siteURL = asString(props.siteURL)
  const collection = asString(props.collection) || entry?.collection || ''
  const basePath = asBasePath(props.basePath, collection)
  const heading = props.heading ?? collectionLabel(collection)
  const backLabel = props.backLabel ?? `← ${heading}`
  const template = asTemplate(props.template ?? entry?.template)
  const entryData = entry?.data ?? {}
  const data = Object.keys(entryData).length > 0 ? entryData : asData(props.data)
  const ogImage = entry?.cover_url || asOgImage(props.ogImage)

  const canonical = entry ? detailPath(basePath, lang, entry.slug, defaultLang) : ''
  const title = entry ? entry.seo_title || entry.title : heading
  const description = entry ? entry.description || entry.excerpt : ''

  useContentHead({
    title,
    description,
    canonical,
    robots: entry ? 'index, follow' : 'noindex, follow',
    lang,
    siteURL,
    siteLang: asString(props.siteLang) || undefined,
    siteName: props.siteName,
    article: Boolean(entry),
    keywords: entry?.keywords,
    ogImage: ogImage || undefined,
    publishedTime: entry?.published_at,
    modifiedTime: entry?.updated_at,
  })

  const jsonLd = useMemo(() => {
    if (!entry) return false
    const postURL = siteURL ? absoluteURL(canonical, siteURL) : canonical
    const imageURL = absoluteURL(ogImage, siteURL)
    const posting = contentPostingJsonLd({
      headline: title,
      description,
      url: postURL,
      image: imageURL,
      datePublished: entry.published_at,
      dateModified: entry.updated_at,
      lang,
      siteName: props.siteName,
    })
    const breadcrumb = contentBreadcrumbJsonLd([
      { name: 'Home', url: siteURL ? absoluteURL('/', siteURL) : '/' },
      {
        name: heading,
        url: siteURL
          ? absoluteURL(indexPath(basePath, lang, defaultLang), siteURL)
          : indexPath(basePath, lang, defaultLang),
      },
      { name: title, url: postURL },
    ])
    return contentJsonLdNodes([posting, breadcrumb], data)
  }, [
    entry,
    siteURL,
    canonical,
    ogImage,
    title,
    description,
    lang,
    props.siteName,
    heading,
    basePath,
    defaultLang,
    data,
  ])
  useJsonLd(jsonLd)

  if (!entry) {
    return (
      <main className="mx-auto w-full max-w-2xl flex-1 px-4 py-16 text-center">
        <h1 className="text-3xl font-bold tracking-tight text-foreground">Not found</h1>
        <p className="mx-auto mt-4 max-w-md text-sm leading-7 text-muted-foreground">
          This entry may have been removed, or the link is incorrect.
        </p>
        <Link
          to={indexPath(basePath, lang, defaultLang) as never}
          className={`mt-8 inline-flex h-11 items-center justify-center rounded-xl border border-primary bg-primary px-6 text-sm font-semibold !text-primary-foreground shadow-sm hover:opacity-90 ${CONTENT_FOCUS_RING}`}
        >
          Back to {heading}
        </Link>
      </main>
    )
  }

  const dateText = formatContentDate(entry.published_at)

  return (
    <main
      className={`mx-auto w-full max-w-3xl flex-1 px-4 py-10${props.className ? ` ${props.className}` : ''}`}
      data-collection={collection || undefined}
      data-template={template}
    >
      <header>
        <p className="text-sm text-muted-foreground">
          <Link
            to={indexPath(basePath, lang, defaultLang) as never}
            className={`underline-offset-4 hover:text-foreground hover:underline ${CONTENT_FOCUS_RING}`}
          >
            {backLabel}
          </Link>
        </p>
        {entry.tags.length > 0 ? (
          <div className="mt-4 flex flex-wrap gap-1.5">
            {entry.tags.map((tag) => (
              <Link
                key={tag}
                to={tagPath(basePath, lang, tag, defaultLang) as never}
                className={`w-fit inline-flex items-center rounded-full bg-muted px-2.5 py-1 text-xs font-semibold text-muted-foreground transition-colors hover:bg-muted hover:text-foreground ${CONTENT_FOCUS_RING}`}
              >
                {tag}
              </Link>
            ))}
          </div>
        ) : null}
        <h1 className="mt-4 text-3xl font-bold leading-tight tracking-tight text-foreground md:text-4xl">
          {entry.title}
        </h1>
        {dateText ? (
          <p className="mt-3 text-sm text-muted-foreground">
            <time dateTime={entry.published_at ?? undefined}>{dateText}</time>
          </p>
        ) : null}
        {alternates.length > 1 ? (
          <nav aria-label="Languages" className="mt-4 flex gap-3 text-sm">
            {alternates.map((a) => (
              <Link
                key={a.lang}
                to={a.url as never}
                className={
                  a.lang === lang
                    ? 'font-semibold text-foreground'
                    : `text-muted-foreground hover:text-foreground ${CONTENT_FOCUS_RING}`
                }
              >
                {a.lang}
              </Link>
            ))}
          </nav>
        ) : null}
      </header>

      {entry.cover_url ? (
        <img
          src={entry.cover_url}
          alt={entry.title}
          fetchPriority="high"
          className="mt-6 w-full rounded-xl object-cover"
        />
      ) : null}

      <div
        className={`${CONTENT_ARTICLE_CLASS} mt-8`}
        dangerouslySetInnerHTML={{ __html: entry.content_html }}
      />

      <style dangerouslySetInnerHTML={{ __html: CONTENT_ARTICLE_STYLES }} />
      <ContentAlternateLinks
        alternates={alternates}
        siteURL={siteURL}
        defaultLang={defaultLang}
      />
    </main>
  )
}

export function ContentEntry(props: ContentEntryProps) {
  return <ContentEntryView {...props} />
}

export function ContentEntryLang(props: ContentEntryProps) {
  return <ContentEntryView {...props} />
}
