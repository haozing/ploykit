import { useMemo } from 'react'
import { useJsonLd, type JsonLdObject } from '@ploykit/hooks'
import { Link } from '../../router'
import { CONTENT_FOCUS_RING } from './contentArticleStyles'
import {
  absoluteURL,
  alternatesFromPayload,
  asBasePath,
  asData,
  asFaqs,
  asImageDimension,
  asLang,
  asOgImage,
  asString,
  asTagsEnabled,
  asTemplate,
  breadcrumbsFromPayload,
  collectionLabel,
  DEFAULT_CONTENT_LANG,
  entryFromPayload,
  neighborFromPayload,
  presentationString,
  relatedFromPayload,
} from './content-props'
import { detailPath, indexPath } from './content-url'
import {
  contentBreadcrumbJsonLd,
  contentFaqJsonLd,
  contentJsonLdNodes,
  contentPostingJsonLd,
  useContentHead,
} from './content-seo'
import {
  resolveContentTemplate,
  type ContentTemplateComponent,
} from './templates'

export interface ContentEntryProps {
  // Loader props (normalized defensively).
  collection?: unknown
  entry?: unknown
  template?: unknown
  data?: unknown
  related?: unknown
  prev?: unknown
  next?: unknown
  breadcrumbs?: unknown
  ogImage?: unknown
  ogImageAlt?: unknown
  ogImageWidth?: unknown
  ogImageHeight?: unknown
  siteURL?: unknown
  lang?: unknown
  defaultLang?: unknown
  siteLang?: unknown
  alternates?: unknown
  basePath?: unknown
  tagsEnabled?: unknown
  // Per-site template overrides merged over the global template registry.
  templates?: Record<string, ContentTemplateComponent>
  // Presentation props (theme slots).
  siteName?: string
  heading?: string
  backLabel?: string
  className?: string
}

function ContentEntryView(props: ContentEntryProps) {
  const entry = useMemo(() => entryFromPayload(props.entry), [props.entry])
  const alternates = alternatesFromPayload(props.alternates)
  const related = useMemo(() => relatedFromPayload(props.related), [props.related])
  const prev = useMemo(() => neighborFromPayload(props.prev), [props.prev])
  const next = useMemo(() => neighborFromPayload(props.next), [props.next])
  const breadcrumbs = useMemo(() => breadcrumbsFromPayload(props.breadcrumbs), [props.breadcrumbs])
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
  const canonical = entry ? detailPath(basePath, lang, entry.slug, defaultLang) : ''
  const title = entry ? entry.seo_title || entry.title : heading
  const description = entry ? entry.description || entry.excerpt : ''
  const ogImage = entry?.cover_url || asOgImage(props.ogImage)
  const ogImageAlt = presentationString(props.ogImageAlt) || title
  const ogImageWidth = asImageDimension(props.ogImageWidth)
  const ogImageHeight = asImageDimension(props.ogImageHeight)
  const usingDefaultOg = !entry?.cover_url && ogImage !== ''
  const tagsEnabled = asTagsEnabled(props.tagsEnabled)
  const Template = resolveContentTemplate(template, props.templates)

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
    ogImageAlt: ogImage ? ogImageAlt : undefined,
    ogImageWidth: usingDefaultOg ? ogImageWidth : undefined,
    ogImageHeight: usingDefaultOg ? ogImageHeight : undefined,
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
    const breadcrumbItems =
      breadcrumbs.length > 0
        ? breadcrumbs.map((crumb) => ({
            name: crumb.name,
            url: siteURL ? absoluteURL(crumb.url, siteURL) : crumb.url,
          }))
        : [
            { name: 'Home', url: siteURL ? absoluteURL('/', siteURL) : '/' },
            {
              name: heading,
              url: siteURL
                ? absoluteURL(indexPath(basePath, lang, defaultLang), siteURL)
                : indexPath(basePath, lang, defaultLang),
            },
            { name: title, url: postURL },
          ]
    const breadcrumb = contentBreadcrumbJsonLd(breadcrumbItems)
    const nodes: JsonLdObject[] = [posting, breadcrumb]
    const faqs = asFaqs(data.faqs)
    if (faqs.length > 0) nodes.push(contentFaqJsonLd(faqs))
    // data.schema may override the automatic FAQPage (same @type replaces in
    // place), so an entry never emits duplicate FAQPage nodes.
    return contentJsonLdNodes(nodes, data)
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
    breadcrumbs,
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

  return (
    <main
      className={`mx-auto w-full max-w-4xl flex-1 px-4 py-10 md:py-14${props.className ? ` ${props.className}` : ''}`}
      data-collection={collection || undefined}
      data-template={template}
    >
      <Template
        entry={entry}
        data={data}
        collection={collection}
        basePath={basePath}
        lang={lang}
        defaultLang={defaultLang}
        siteURL={siteURL}
        alternates={alternates}
        heading={heading}
        backLabel={backLabel}
        related={related}
        prev={prev}
        next={next}
        breadcrumbs={breadcrumbs}
        tagsEnabled={tagsEnabled}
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
