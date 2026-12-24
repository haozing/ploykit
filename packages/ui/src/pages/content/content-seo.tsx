import { useLayoutEffect } from 'react'
import { emitDirective, type HeadEntry } from '@ploykit/runtime'
import { useSEO, type JsonLdObject } from '@ploykit/hooks'
import { useLocation } from '../../router'
import {
  absoluteURL,
  ogLocale,
  type ContentAlternate,
  type ContentFaq,
} from './content-props'

export interface ContentHeadInput {
  title: string
  description?: string
  canonical: string
  robots: 'index, follow' | 'noindex, follow'
  lang: string
  siteURL?: string
  siteName?: string
  ogType?: string
  ogSiteName?: string
  ogLocale?: string
  ogImage?: string
  ogImageAlt?: string
  ogImageWidth?: number
  ogImageHeight?: number
  keywords?: string
  publishedTime?: string | null
  modifiedTime?: string | null
  article?: boolean
  /** SITE_LANG: what <html lang> must return to when this page unmounts. */
  siteLang?: string
}

/**
 * One head declaration for every content page. useSEO covers the standard
 * meta; keywords / article timestamps are emitted through the directive
 * channel because SeoMeta carries no face for them. Both paths run during
 * render, so the SSR HTML and the hydrate pass agree.
 *
 * Boundary: no default OG image is assumed — og:image is emitted only when
 * the page has one (a 404 image is worse than no card).
 */
export function useContentHead(input: ContentHeadInput): void {
  const { pathname } = useLocation()
  const siteURL = input.siteURL ?? ''
  const image = input.ogImage ? absoluteURL(input.ogImage, siteURL) : ''
  const siteName = input.ogSiteName ?? input.siteName ?? ''
  const locale = input.ogLocale ?? ogLocale(input.lang)

  useSEO({
    title: input.title,
    description: input.description ?? '',
    // false, not '': useSEO treats an explicit false as "remove the sticky
    // canonical singleton" so a 404 SPA navigation cannot keep the previous
    // entry's canonical.
    canonical: input.canonical || false,
    robots: input.robots,
    ogType: input.ogType ?? (input.article ? 'article' : 'website'),
    ...(siteName ? { ogSiteName: siteName } : {}),
    ...(locale ? { ogLocale: locale } : {}),
    ...(siteURL && input.canonical
      ? { ogUrl: absoluteURL(input.canonical, siteURL) }
      : {}),
    ...(image ? { ogImage: image } : {}),
    ...(image && input.ogImageAlt ? { ogImageAlt: input.ogImageAlt } : {}),
    ...(image && input.ogImageWidth ? { ogImageWidth: input.ogImageWidth } : {}),
    ...(image && input.ogImageHeight ? { ogImageHeight: input.ogImageHeight } : {}),
  })

  const description = input.description ?? ''
  emitDirective('head', [
    // Empty values overwrite the previous page's tags instead of leaving them
    // behind (meta upserts by name / property).
    { tag: 'meta', attrs: { name: 'keywords', content: input.keywords ?? '' } },
    ...(description
      ? []
      : [
          { tag: 'meta', attrs: { name: 'description', content: '' } },
          { tag: 'meta', attrs: { property: 'og:description', content: '' } },
          { tag: 'meta', attrs: { name: 'twitter:description', content: '' } },
        ]),
    ...(input.canonical ? [] : [{ tag: 'meta', attrs: { property: 'og:url', content: '' } }]),
    // og:image/twitter:image are sticky too. Without a cover there is no site
    // default to fall back to, so clear them rather than let the previous
    // entry's image decorate a list page.
    ...(image
      ? []
      : [
          { tag: 'meta', attrs: { property: 'og:image', content: '' } },
          { tag: 'meta', attrs: { property: 'og:image:alt', content: '' } },
          { tag: 'meta', attrs: { name: 'twitter:image', content: '' } },
          { tag: 'meta', attrs: { name: 'twitter:card', content: '' } },
        ]),
    // Always emitted for article pages, empty when unknown: upsertOther only
    // appends, so a missing value would inherit the previous article's time.
    ...(input.article
      ? [
          {
            tag: 'meta',
            attrs: { property: 'article:published_time', content: input.publishedTime ?? '' },
          },
          {
            tag: 'meta',
            attrs: { property: 'article:modified_time', content: input.modifiedTime ?? '' },
          },
        ]
      : []),
  ])

  useLayoutEffect(() => {
    const previous = document.documentElement.lang
    document.documentElement.lang = input.lang
    return () => {
      // A direct load of a translated page renders lang="en" on the server, so
      // the captured previous value is the translation, not the site language.
      // Prefer the explicit SITE_LANG the loader handed us.
      document.documentElement.lang = input.siteLang || previous || 'zh-CN'
    }
  }, [input.lang, input.siteLang, pathname])

  useLayoutEffect(() => {
    if (input.article) return
    // upsertOther only appends: an entry's article:* tags would otherwise stick
    // to every list or tag page navigated to afterwards.
    document.querySelectorAll('meta[property^="article:"]').forEach((n) => n.remove())
  }, [input.article, pathname])
}

/** schema.org BlogPosting node for useJsonLd. */
export function contentPostingJsonLd(props: {
  headline: string
  description?: string
  url?: string
  image?: string
  datePublished?: string | null
  dateModified?: string | null
  lang: string
  siteName?: string
}): JsonLdObject {
  return {
    '@context': 'https://schema.org',
    '@type': 'BlogPosting',
    headline: props.headline,
    ...(props.description ? { description: props.description } : {}),
    ...(props.url ? { mainEntityOfPage: { '@type': 'WebPage', '@id': props.url } } : {}),
    ...(props.image ? { image: [props.image] } : {}),
    ...(props.datePublished ? { datePublished: props.datePublished } : {}),
    ...(props.dateModified ? { dateModified: props.dateModified } : {}),
    inLanguage: props.lang,
    ...(props.siteName
      ? { publisher: { '@type': 'Organization', name: props.siteName } }
      : {}),
  }
}

/** schema.org FAQPage node built from the entry's visible `data.faqs`. */
export function contentFaqJsonLd(faqs: readonly ContentFaq[]): JsonLdObject {
  return {
    '@context': 'https://schema.org',
    '@type': 'FAQPage',
    mainEntity: faqs
      .filter((faq) => faq.question.trim() !== '' && faq.answer.trim() !== '')
      .map((faq) => ({
        '@type': 'Question',
        name: faq.question.trim(),
        acceptedAnswer: { '@type': 'Answer', text: faq.answer.trim() },
      })),
  }
}

/** schema.org BreadcrumbList node for useJsonLd. */
export function contentBreadcrumbJsonLd(
  items: { name: string; url: string }[],
): JsonLdObject {
  return {
    '@context': 'https://schema.org',
    '@type': 'BreadcrumbList',
    itemListElement: items.map((item, i) => ({
      '@type': 'ListItem',
      position: i + 1,
      name: item.name,
      item: item.url,
    })),
  }
}

function isJsonLdObject(v: unknown): v is JsonLdObject {
  return !!v && typeof v === 'object' && !Array.isArray(v)
}

/**
 * Combine the default JSON-LD nodes (BlogPosting + BreadcrumbList) with the
 * optional `data.schema` payload. `data.schema` may be one object or an array
 * of objects; a node whose `@type` matches a default node overrides it, any
 * other node is appended as a supplement.
 */
export function contentJsonLdNodes(
  base: readonly JsonLdObject[],
  data?: Record<string, unknown> | null,
): JsonLdObject[] {
  const out = [...base]
  if (!data || typeof data !== 'object') return out
  const raw = (data as Record<string, unknown>).schema
  if (raw === undefined || raw === null || raw === false) return out
  const extras: JsonLdObject[] = []
  const collect = (v: unknown): void => {
    if (Array.isArray(v)) {
      for (const item of v) collect(item)
      return
    }
    if (isJsonLdObject(v)) extras.push(v)
  }
  collect(raw)
  for (const extra of extras) {
    const withContext: JsonLdObject =
      '@context' in extra ? extra : { '@context': 'https://schema.org', ...extra }
    const type = typeof extra['@type'] === 'string' ? extra['@type'] : ''
    const idx = type ? out.findIndex((node) => node['@type'] === type) : -1
    if (idx >= 0) out[idx] = withContext
    else out.push(withContext)
  }
  return out
}

/**
 * Emits <link rel="alternate" hreflang> for the translation group plus
 * x-default. Hreflang needs absolute URLs; without siteURL the links are
 * omitted rather than emitted relative (an invalid hreflang is worse than
 * none).
 */
export function ContentAlternateLinks(props: {
  alternates: ContentAlternate[]
  siteURL: string
  defaultLang: string
}) {
  const { pathname } = useLocation()
  useLayoutEffect(() => {
    const own = (n: Element) => n.getAttribute('data-content-page') === pathname
    document.querySelectorAll('link[data-content-seo="alternate"]').forEach((n) => {
      if (!own(n)) n.remove()
    })
    return () => {
      document.querySelectorAll('link[data-content-seo="alternate"]').forEach((n) => {
        if (own(n)) n.remove()
      })
    }
  }, [pathname])

  if (!props.siteURL || props.alternates.length === 0) return null
  const entries: HeadEntry[] = props.alternates.map((a) => ({
    tag: 'link',
    attrs: {
      rel: 'alternate',
      hreflang: a.lang,
      href: absoluteURL(a.url, props.siteURL),
      'data-content-seo': 'alternate',
      'data-content-page': pathname,
    },
  }))
  const xDefault = props.alternates.find((a) => a.lang === props.defaultLang)
  if (xDefault) {
    entries.push({
      tag: 'link',
      attrs: {
        rel: 'alternate',
        hreflang: 'x-default',
        href: absoluteURL(xDefault.url, props.siteURL),
        'data-content-seo': 'alternate',
        'data-content-page': pathname,
      },
    })
  }
  emitDirective('head', entries)
  return null
}

/**
 * Builds the alternate set for a list/tag page from the language list the
 * loader provides: one path per language via pathFor.
 */
export function alternatesForLanguages(
  languages: string[],
  pathFor: (lang: string) => string,
): ContentAlternate[] {
  return languages.map((lang) => ({ lang, url: pathFor(lang) }))
}

/**
 * Emits <link rel="prev"> / <link rel="next"> for paginated list pages.
 * Pass site-relative paths; they are made absolute when siteURL is set.
 * Links carry data-content-page and are removed on unmount or when SPA
 * navigation lands on a page whose pathname differs (the runtime's generic
 * head channel dedupes but never removes, so cleanup mirrors
 * ContentAlternateLinks).
 */
export function ContentPaginationLinks(props: {
  siteURL: string
  prev?: string
  next?: string
}) {
  const { pathname } = useLocation()
  useLayoutEffect(() => {
    const own = (n: Element) => n.getAttribute('data-content-page') === pathname
    document.querySelectorAll('link[data-content-seo="pagination"]').forEach((n) => {
      if (!own(n)) n.remove()
    })
    return () => {
      document.querySelectorAll('link[data-content-seo="pagination"]').forEach((n) => {
        if (own(n)) n.remove()
      })
    }
  }, [pathname])

  const entries: HeadEntry[] = []
  const attrsFor = (rel: 'prev' | 'next', path: string) => ({
    tag: 'link' as const,
    attrs: {
      rel,
      href: absoluteURL(path, props.siteURL),
      'data-content-seo': 'pagination',
      'data-content-page': pathname,
    },
  })
  if (props.prev) entries.push(attrsFor('prev', props.prev))
  if (props.next) entries.push(attrsFor('next', props.next))
  if (entries.length > 0) emitDirective('head', entries)
  return null
}
