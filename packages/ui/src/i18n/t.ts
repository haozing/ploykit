import { en as enDict, zh as zhDict } from './messages'

/** UI language. Default 'en' (primary US market; zh is an explicit opt-in for host products). */
export type Lang = 'en' | 'zh'

// Module-level current language: used by lib/ (api-error etc.) and non-React call sites.
// Aligned by setUiLang when the Provider mounts; environments without a Provider (pure function tests) stay 'en'.
let currentUiLang: Lang = 'en'

export function setUiLang(lang: Lang): void {
  currentUiLang = lang
}

export function currentLang(): Lang {
  return currentUiLang
}

/** Dictionary resolution: current language -> en fallback -> the key itself (missing translations stay visible and searchable, not silently swallowed). */
export function translate(lang: Lang, key: string, vars?: Record<string, string | number>): string {
  const raw = (lang === 'zh' ? zhDict[key] : undefined) ?? enDict[key] ?? key
  if (!vars) return raw
  return raw.replace(/\{(\w+)\}/g, (m, name) => (name in vars ? String(vars[name]) : m))
}

/** Get copy in non-React contexts (module-level, follows setUiLang, default en). */
export function t(key: string, vars?: Record<string, string | number>): string {
  return translate(currentUiLang, key, vars)
}
