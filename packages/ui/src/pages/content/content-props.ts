/**
 * Content data contracts shared by the public pages and the admin page.
 * The loader (Go) and the admin HTTP surface are the only producers; payload
 * normalizers are defensive because props-on-navigation can deliver a slightly
 * stale shape during a rolling deploy.
 */
import { normalizeBasePath } from './content-url'

export const DEFAULT_CONTENT_LANG = 'zh-CN'
export const DEFAULT_CONTENT_TEMPLATE = 'article'

export interface ContentCard {
  slug: string
  title: string
  excerpt: string
  cover_url: string
  tags: string[]
  lang: string
  published_at: string | null
}

export interface ContentAlternate {
  lang: string
  url: string
}

export interface ContentBreadcrumb {
  name: string
  url: string
}

/**
 * Entry.Data conventions for answer-style content (all optional; the data
 * lives in the entry's JSON `data` object, no schema changes):
 *
 *   faqs: [{ question: "...", answer: "..." }]
 *   key_facts: [{ label: "Starting price", value: "$9/month" }, "plain string"]
 *   last_verified: "2026-12-01" (date or ISO timestamp)
 */
export interface ContentFaq {
  question: string
  answer: string
}

export interface ContentKeyFact {
  /** Optional short label; empty for the plain-string shorthand. */
  label: string
  value: string
}

export interface ContentExtras {
  faqs: ContentFaq[]
  keyFacts: ContentKeyFact[]
  lastVerified: string | null
}

export interface ContentDetail extends ContentCard {
  collection: string
  content_html: string
  seo_title: string
  keywords: string
  description: string
  template: string
  data: Record<string, unknown>
  updated_at: string | null
}

export function asString(v: unknown, fallback = ''): string {
  return typeof v === 'string' ? v : fallback
}

export function asDateOrNull(v: unknown): string | null {
  return typeof v === 'string' && v !== '' ? v : null
}

export function asTags(v: unknown): string[] {
  if (!Array.isArray(v)) return []
  return v.filter((x): x is string => typeof x === 'string' && x !== '')
}

export function asLang(v: unknown, fallback: string = DEFAULT_CONTENT_LANG): string {
  return typeof v === 'string' && v !== '' ? v : fallback
}

export function asPage(v: unknown, fallback = 1): number {
  return typeof v === 'number' && Number.isFinite(v) && v >= 1 ? Math.floor(v) : fallback
}

export function asTotalPages(v: unknown, fallback = 1): number {
  const n = asPage(v, fallback)
  return Math.max(n, 1)
}

export function asCount(v: unknown, fallback = 0): number {
  return typeof v === 'number' && Number.isFinite(v) && v >= 0 ? Math.floor(v) : fallback
}

export function asTag(v: unknown): string {
  return typeof v === 'string' ? v : ''
}

export function asLanguages(v: unknown, defaultLang: string = DEFAULT_CONTENT_LANG): string[] {
  if (!Array.isArray(v)) return [defaultLang]
  const out: string[] = []
  for (const item of v) {
    if (typeof item === 'string' && item !== '' && !out.includes(item)) out.push(item)
  }
  return out.length > 0 ? out : [defaultLang]
}

export function asBasePath(v: unknown, collection?: unknown): string {
  const raw = typeof v === 'string' ? v.trim() : ''
  if (raw !== '') return normalizeBasePath(raw)
  // Older payloads (rolling deploy) may predate basePath; derive the Go
  // default (<base> = /<key>) from the collection key.
  return typeof collection === 'string' && collection !== ''
    ? normalizeBasePath(`/${collection}`)
    : ''
}

export function asTemplate(v: unknown, fallback: string = DEFAULT_CONTENT_TEMPLATE): string {
  if (typeof v === 'string') {
    const trimmed = v.trim()
    if (trimmed !== '') return trimmed
  }
  return fallback
}

export function asData(v: unknown): Record<string, unknown> {
  if (!v || typeof v !== 'object' || Array.isArray(v)) return {}
  return v as Record<string, unknown>
}

export function asOgImage(v: unknown): string {
  return typeof v === 'string' ? v : ''
}

function asTextValue(v: unknown): string {
  if (typeof v === 'string') return v.trim()
  if (typeof v === 'number' || typeof v === 'boolean') return String(v)
  return ''
}

/** Normalizes `data.faqs`; drops entries missing question or answer. */
export function asFaqs(v: unknown): ContentFaq[] {
  if (!Array.isArray(v)) return []
  const out: ContentFaq[] = []
  for (const item of v) {
    if (!item || typeof item !== 'object' || Array.isArray(item)) continue
    const r = item as Record<string, unknown>
    const question = asTextValue(r.question)
    const answer = asTextValue(r.answer)
    if (question && answer) out.push({ question, answer })
  }
  return out
}

/** Normalizes `data.key_facts`; accepts strings or `{ label, value }` objects. */
export function asKeyFacts(v: unknown): ContentKeyFact[] {
  if (!Array.isArray(v)) return []
  const out: ContentKeyFact[] = []
  for (const item of v) {
    if (typeof item === 'string') {
      const value = item.trim()
      if (value) out.push({ label: '', value })
      continue
    }
    if (!item || typeof item !== 'object' || Array.isArray(item)) continue
    const r = item as Record<string, unknown>
    const value = asTextValue(r.value ?? r.text)
    if (!value) continue
    const label = asTextValue(r.label ?? r.name)
    out.push({ label, value })
  }
  return out
}

/** Normalizes `data.last_verified`; accepts a parseable date/ISO string. */
export function asLastVerified(v: unknown): string | null {
  if (typeof v !== 'string') return null
  const raw = v.trim()
  if (raw === '' || !Number.isFinite(Date.parse(raw))) return null
  return raw
}

/** Reads the optional answer-style fields out of an entry's `data` object. */
export function entryExtrasFromData(data: Record<string, unknown> | null | undefined): ContentExtras {
  const d = data && typeof data === 'object' && !Array.isArray(data) ? data : {}
  return {
    faqs: asFaqs(d.faqs),
    keyFacts: asKeyFacts(d.key_facts),
    lastVerified: asLastVerified(d.last_verified),
  }
}

/** Collection tag pages: true unless the loader explicitly says false. */
export function asTagsEnabled(v: unknown): boolean {
  return v !== false
}

/** Positive integer pixel dimension for og:image:width / og:image:height. */
export function asImageDimension(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) && v > 0 ? Math.round(v) : undefined
}

/** Presentation prop string with a default (theme slots). */
export function presentationString(v: unknown, fallback = ''): string {
  return typeof v === 'string' && v !== '' ? v : fallback
}

/** Human-friendly default label for a collection key ("product-guides" -> "Product Guides"). */
export function collectionLabel(collection: unknown): string {
  const key = typeof collection === 'string' ? collection.trim() : ''
  if (key === '') return 'Content'
  return key
    .split(/[-_]+/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(' ')
}

export function cardFromPayload(raw: unknown): ContentCard | null {
  if (!raw || typeof raw !== 'object') return null
  const r = raw as Record<string, unknown>
  if (typeof r.slug !== 'string' || r.slug === '') return null
  if (typeof r.title !== 'string' || r.title === '') return null
  return {
    slug: r.slug,
    title: r.title,
    excerpt: asString(r.excerpt),
    cover_url: asString(r.cover_url),
    tags: asTags(r.tags),
    lang: asString(r.lang),
    published_at: asDateOrNull(r.published_at),
  }
}

export function entriesFromPayload(raw: unknown): ContentCard[] {
  if (!Array.isArray(raw)) return []
  const out: ContentCard[] = []
  for (const item of raw) {
    const card = cardFromPayload(item)
    if (card) out.push(card)
  }
  return out
}

export const cardsFromPayload = entriesFromPayload

export function entryFromPayload(raw: unknown): ContentDetail | null {
  const base = cardFromPayload(raw)
  if (!base) return null
  const r = raw as Record<string, unknown>
  return {
    ...base,
    collection: asString(r.collection),
    content_html: asString(r.content_html),
    seo_title: asString(r.seo_title),
    keywords: asString(r.keywords),
    description: asString(r.description),
    template: asString(r.template),
    data: asData(r.data),
    updated_at: asDateOrNull(r.updated_at),
  }
}

export const detailFromPayload = entryFromPayload

/** Related entries are plain cards; keeps a named normalizer for readability. */
export const relatedFromPayload = entriesFromPayload

/** Prev/next neighbor cards (null when the loader found no neighbor). */
export function neighborFromPayload(raw: unknown): ContentCard | null {
  return cardFromPayload(raw)
}

export function breadcrumbsFromPayload(raw: unknown): ContentBreadcrumb[] {
  if (!Array.isArray(raw)) return []
  const out: ContentBreadcrumb[] = []
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue
    const r = item as Record<string, unknown>
    if (typeof r.name !== 'string' || r.name === '') continue
    if (typeof r.url !== 'string' || r.url === '') continue
    out.push({ name: r.name, url: r.url })
  }
  return out
}

export function alternatesFromPayload(raw: unknown): ContentAlternate[] {
  if (!Array.isArray(raw)) return []
  const out: ContentAlternate[] = []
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
export function formatContentDate(iso: string | null): string {
  if (!iso) return ''
  const t = Date.parse(iso)
  if (!Number.isFinite(t)) return ''
  const d = new Date(t)
  const y = d.getUTCFullYear()
  const m = String(d.getUTCMonth() + 1).padStart(2, '0')
  const day = String(d.getUTCDate()).padStart(2, '0')
  return `${y}-${m}-${day}`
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
  if (!siteURL) return url
  const base = siteURL.replace(/\/+$/, '')
  return url.startsWith('/') ? base + url : `${base}/${url}`
}
