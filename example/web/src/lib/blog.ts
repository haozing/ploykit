/**
 * Blog data contracts shared by the public pages. The loader (Go) and the
 * admin preview are the only producers; payload normalizers are defensive
 * because props-on-navigation can deliver a slightly stale shape during a
 * rolling deploy.
 */

export interface BlogSummary {
  slug: string
  title: string
  excerpt: string
  cover_url: string
  tags: string[]
  lang: string
  published_at: string | null
}

export interface BlogAlternate {
  lang: string
  url: string
}

export interface BlogPostData extends BlogSummary {
  content_html: string
  seo_title: string
  keywords: string
  description: string
  updated_at: string | null
}

const asStr = (v: unknown): string => (typeof v === 'string' ? v : '')
const asDateOrNull = (v: unknown): string | null =>
  typeof v === 'string' && v !== '' ? v : null
const asTags = (v: unknown): string[] =>
  Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string' && x !== '') : []

export function summaryFromPayload(raw: unknown): BlogSummary | null {
  if (!raw || typeof raw !== 'object') return null
  const r = raw as Record<string, unknown>
  if (typeof r.slug !== 'string' || r.slug === '') return null
  if (typeof r.title !== 'string' || r.title === '') return null
  return {
    slug: r.slug,
    title: r.title,
    excerpt: asStr(r.excerpt),
    cover_url: asStr(r.cover_url),
    tags: asTags(r.tags),
    lang: asStr(r.lang),
    published_at: asDateOrNull(r.published_at),
  }
}

export function summariesFromPayload(raw: unknown): BlogSummary[] {
  if (!Array.isArray(raw)) return []
  const out: BlogSummary[] = []
  for (const item of raw) {
    const s = summaryFromPayload(item)
    if (s) out.push(s)
  }
  return out
}

export function postFromPayload(raw: unknown): BlogPostData | null {
  const base = summaryFromPayload(raw)
  if (!base) return null
  const r = raw as Record<string, unknown>
  return {
    ...base,
    content_html: asStr(r.content_html),
    seo_title: asStr(r.seo_title),
    keywords: asStr(r.keywords),
    description: asStr(r.description),
    updated_at: asDateOrNull(r.updated_at),
  }
}

export function alternatesFromPayload(raw: unknown): BlogAlternate[] {
  if (!Array.isArray(raw)) return []
  const out: BlogAlternate[] = []
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue
    const r = item as Record<string, unknown>
    if (typeof r.lang !== 'string' || r.lang === '') continue
    if (typeof r.url !== 'string' || r.url === '') continue
    out.push({ lang: r.lang, url: r.url })
  }
  return out
}

/** Deterministic UTC date (SSR QuickJS and the browser must agree byte-for-byte). */
export function formatBlogDate(iso: string | null): string {
  if (!iso) return ''
  const t = Date.parse(iso)
  if (!Number.isFinite(t)) return ''
  const d = new Date(t)
  const y = d.getUTCFullYear()
  const m = String(d.getUTCMonth() + 1).padStart(2, '0')
  const day = String(d.getUTCDate()).padStart(2, '0')
  return `${y}-${m}-${day}`
}

export function detailPath(lang: string, slug: string, defaultLang: string): string {
  if (lang === defaultLang) return `/blog/${slug}`
  return `/blog/lang/${lang}/${slug}`
}

export function indexPath(lang: string, defaultLang: string): string {
  if (lang === defaultLang) return '/blog'
  return `/blog/lang/${lang}`
}

export function pagePath(lang: string, n: number, defaultLang: string): string {
  if (lang === defaultLang) return `/blog/page/${n}`
  return `/blog/lang/${lang}/page/${n}`
}

export function tagPath(lang: string, tag: string, defaultLang: string): string {
  if (lang === defaultLang) return `/blog/tag/${tag}`
  return `/blog/lang/${lang}/tag/${tag}`
}

/** og:locale expects ll_CC; the stored lang is BCP47-ish. */
export function ogLocale(lang: string): string {
  const map: Record<string, string> = { en: 'en_US', 'zh-CN': 'zh_CN', 'zh-TW': 'zh_TW' }
  return map[lang] ?? lang.replace(/-/g, '_')
}

/** Absolute URL for JSON-LD/og:image; root-relative values inherit siteURL. */
export function absoluteURL(url: string, siteURL: string): string {
  if (!url) return ''
  if (/^https?:\/\//i.test(url)) return url
  return siteURL ? siteURL + url : url
}
