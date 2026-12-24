import type { JsonLdObject } from '@ploykit/hooks';
import { OG_LOCALE, SITE_DOMAIN, SITE_LANG, SITE_NAME } from './site-config';

/** Canonical origin of the deployed site, derived from site.yaml `domain`. */
export const SITE_URL = SITE_DOMAIN ? `https://${SITE_DOMAIN}` : '';

export const DEFAULT_OG_IMAGE = '/og-image.png';
export const DEFAULT_OG_IMAGE_ALT = `${SITE_NAME} — practical tools and clear guides`;
export const DEFAULT_OG_IMAGE_WIDTH = 1200;
export const DEFAULT_OG_IMAGE_HEIGHT = 630;

export const SITE_DESCRIPTION = `${SITE_NAME} pairs a focused browser-based tool with a growing library of practical guides, comparisons and clear answers.`;

/** Shared Open Graph / locale defaults spread into every public page's useSEO call. */
export const SITE_SEO_DEFAULTS = {
  ogSiteName: SITE_NAME,
  ogLocale: OG_LOCALE,
  ogImage: DEFAULT_OG_IMAGE,
  ogImageAlt: DEFAULT_OG_IMAGE_ALT,
  ogImageWidth: DEFAULT_OG_IMAGE_WIDTH,
  ogImageHeight: DEFAULT_OG_IMAGE_HEIGHT,
} as const;

export function absoluteUrl(path: string): string {
  if (!path) return SITE_URL;
  if (/^https?:\/\//i.test(path)) return path;
  if (!SITE_URL) return path;
  return `${SITE_URL.replace(/\/+$/, '')}/${path.replace(/^\/+/, '')}`;
}

export function organizationJsonLd(): JsonLdObject {
  return {
    '@context': 'https://schema.org',
    '@type': 'Organization',
    name: SITE_NAME,
    url: SITE_URL || undefined,
    logo: absoluteUrl('/apple-touch-icon.png'),
  };
}

export function websiteJsonLd(description = SITE_DESCRIPTION): JsonLdObject {
  return {
    '@context': 'https://schema.org',
    '@type': 'WebSite',
    name: SITE_NAME,
    description,
    url: SITE_URL || undefined,
    inLanguage: SITE_LANG,
  };
}

export function webPageJsonLd(input: {
  name: string;
  description: string;
  path: string;
  type?: 'WebPage' | 'AboutPage' | 'ContactPage' | 'CollectionPage';
}): JsonLdObject {
  return {
    '@context': 'https://schema.org',
    '@type': input.type ?? 'WebPage',
    name: input.name,
    description: input.description,
    url: absoluteUrl(input.path),
    inLanguage: SITE_LANG,
    isPartOf: { '@type': 'WebSite', name: SITE_NAME, url: SITE_URL || undefined },
  };
}

export function faqJsonLd(items: { question: string; answer: string }[]): JsonLdObject {
  return {
    '@context': 'https://schema.org',
    '@type': 'FAQPage',
    mainEntity: items.map((item) => ({
      '@type': 'Question',
      name: item.question,
      acceptedAnswer: { '@type': 'Answer', text: item.answer },
    })),
  };
}

export function softwareApplicationJsonLd(input: {
  name: string;
  description: string;
  path: string;
}): JsonLdObject {
  return {
    '@context': 'https://schema.org',
    '@type': 'WebApplication',
    name: input.name,
    description: input.description,
    url: absoluteUrl(input.path),
    applicationCategory: 'UtilitiesApplication',
    operatingSystem: 'Any',
    browserRequirements: 'Requires JavaScript',
    offers: { '@type': 'Offer', price: '0', priceCurrency: 'USD' },
    inLanguage: SITE_LANG,
  };
}
