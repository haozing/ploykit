import { useLayoutEffect } from 'react'
import { useLocation } from '@tanstack/react-router'
import { emitDirective } from '@ploykit/runtime'
import { useSEO } from '@ploykit/hooks'
import type { BlogAlternate } from '../lib/blog'
import { absoluteURL, ogLocale } from '../lib/blog'

export const SITE_NAME = 'MyProduct'

// Captured before any blog page rewrites <html lang>: the server rendered the
// site language (SITE_LANG) there, so hydrating client code sees the value it
// must restore when navigating away from a translated blog page.
const initialDocumentLang =
  typeof document !== 'undefined' && document.documentElement.lang
    ? document.documentElement.lang
    : 'zh-CN'

export interface BlogHeadInput {
  title: string
  description?: string
  canonical: string
  /** Always explicit: useSEO's robots tag is sticky, so a thin tag page's
   * noindex would otherwise follow the reader to the next article. */
  robots: 'index, follow' | 'noindex, follow'
  lang: string
  siteURL?: string
  ogType?: string
  ogImage?: string
  keywords?: string
  publishedTime?: string | null
  modifiedTime?: string | null
  article?: boolean
  /** SITE_LANG: what <html lang> must return to when this page unmounts. */
  siteLang?: string
}

/**
 * One head declaration for every blog page. useSEO covers the standard meta;
 * keywords / article timestamps are emitted through the directive channel
 * because SeoMeta carries no face for them. Both paths run during render, so
 * the SSR HTML and the hydrate pass agree.
 *
 * Boundary: the example ships no default OG image, so og:image is emitted
 * only when the post has a cover — a 404 image is worse than no card.
 */
export function useBlogHead(input: BlogHeadInput): void {
  const { pathname } = useLocation()
  const siteURL = input.siteURL ?? ''
  const image = input.ogImage ? absoluteURL(input.ogImage, siteURL) : ''
  useSEO({
    title: input.title,
    description: input.description ?? '',
    // false, not '': useSEO treats an explicit false as "remove the sticky
    // canonical singleton" so a 404 SPA navigation cannot keep the previous
    // article's canonical. (An empty string is the same clear marker, but
    // false keeps the intent unambiguous.)
    canonical: input.canonical || false,
    robots: input.robots,
    ogType: input.ogType ?? (input.article ? 'article' : 'website'),
    ogSiteName: SITE_NAME,
    ogLocale: ogLocale(input.lang),
    ...(siteURL && input.canonical
      ? { ogUrl: absoluteURL(input.canonical, siteURL) }
      : {}),
    ...(image ? { ogImage: image } : {}),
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
    // article's image decorate a list page.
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
      ? [{
          tag: 'meta',
          attrs: { property: 'article:published_time', content: input.publishedTime ?? '' },
        }, {
          tag: 'meta',
          attrs: { property: 'article:modified_time', content: input.modifiedTime ?? '' },
        }]
      : []),
  ])

  useLayoutEffect(() => {
    document.documentElement.lang = input.lang
    return () => {
      // A direct load of /blog/lang/en/... renders lang="en" on the server, so
      // the captured initial value is the translation, not the site language.
      // Prefer the explicit SITE_LANG the loader handed us.
      document.documentElement.lang = input.siteLang || initialDocumentLang
    }
  }, [input.lang, input.siteLang, pathname])

  useLayoutEffect(() => {
    if (input.article) return
    // upsertOther only appends: a post's article:* tags would otherwise stick
    // to every list or tag page navigated to afterwards.
    document.querySelectorAll('meta[property^="article:"]').forEach((n) => n.remove())
  }, [input.article, pathname])
}

/** Script-in-head is fenced by renderx; JSON-LD lives in the body slot and
 * must escape `<` so a title cannot break out of the script element. */
function serialize(data: Record<string, unknown>): string {
  return JSON.stringify(data)
    .replace(/</g, '\\u003c')
    .replace(/\u2028/g, '\\u2028')
    .replace(/\u2029/g, '\\u2029')
}

export function JsonLd({ data }: { data: Record<string, unknown> }) {
  return (
    <script
      type="application/ld+json"
      dangerouslySetInnerHTML={{ __html: serialize(data) }}
    />
  )
}

export function BlogPostingJsonLd(props: {
  headline: string
  description: string
  url: string
  image: string
  datePublished: string | null
  dateModified: string | null
  lang: string
}) {
  return (
    <JsonLd
      data={{
        '@context': 'https://schema.org',
        '@type': 'BlogPosting',
        headline: props.headline,
        description: props.description,
        ...(props.url ? { mainEntityOfPage: { '@type': 'WebPage', '@id': props.url } } : {}),
        ...(props.image ? { image: [props.image] } : {}),
        ...(props.datePublished ? { datePublished: props.datePublished } : {}),
        ...(props.dateModified ? { dateModified: props.dateModified } : {}),
        inLanguage: props.lang,
        publisher: { '@type': 'Organization', name: SITE_NAME },
      }}
    />
  )
}

export function BreadcrumbJsonLd({ items }: { items: { name: string; url: string }[] }) {
  return (
    <JsonLd
      data={{
        '@context': 'https://schema.org',
        '@type': 'BreadcrumbList',
        itemListElement: items.map((item, i) => ({
          '@type': 'ListItem',
          position: i + 1,
          name: item.name,
          item: item.url,
        })),
      }}
    />
  )
}

/**
 * Emits <link rel="alternate" hreflang> for the translation group plus
 * x-default. Hreflang needs absolute URLs; without PUBLIC_BASE_URL the links
 * are omitted rather than emitted relative (an invalid hreflang is worse than
 * none).
 */
export function AlternateLinks(props: {
  alternates: BlogAlternate[]
  siteURL: string
  defaultLang: string
}) {
  const { pathname } = useLocation()
  useLayoutEffect(() => {
    // The server emitted one <link> per hreflang into the head. SPA navigation
    // emits the next page's set, so drop the ones belonging to earlier pages;
    // the next page's own links are removed when it unmounts.
    const own = (n: Element) => n.getAttribute('data-blog-page') === pathname
    document
      .querySelectorAll('link[data-blog-seo="alternate"]')
      .forEach((n) => {
        if (!own(n)) n.remove()
      })
    return () => {
      document.querySelectorAll('link[data-blog-seo="alternate"]').forEach((n) => {
        if (own(n)) n.remove()
      })
    }
  }, [pathname])

  if (!props.siteURL || props.alternates.length === 0) return null
  const entries = props.alternates.map((a) => ({
    tag: 'link',
    attrs: {
      rel: 'alternate',
      hreflang: a.lang,
      href: absoluteURL(a.url, props.siteURL),
      'data-blog-seo': 'alternate',
      'data-blog-page': pathname,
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
        'data-blog-seo': 'alternate',
        'data-blog-page': pathname,
      },
    })
  }
  emitDirective('head', entries)
  return null
}
