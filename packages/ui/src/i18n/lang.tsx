import { createContext, useContext, useEffect, useMemo, type ReactNode } from 'react'
import { en as enDict, zh as zhDict } from './messages'
import { currentLang, setUiLang, translate, type Lang } from './t'

/**
 * Framework-level UI copy i18n (EN default + optional ZH) -- continuing kit-labels' "no i18n
 * framework" philosophy: a flat key dictionary + one Provider + one hook, nothing else.
 *
 * Design conventions (2026-10-31 plan B):
 * - Default language is always 'en': products with no config get an English UI (primary US market).
 * - zh is optional: `<AppProviders uiLang="zh">` or `<UiLangProvider lang="zh">`.
 * - No browser language negotiation, no Cookie persistence -- language is an explicit host decision.
 * - Key naming `<group>.<ComponentOrModule>.<semantic>`, lowercase camelCase throughout.
 * - `{name}` interpolation placeholders + `t(key, { name })`; no plural/gender/date formatting at all.
 */

const LangCtx = createContext<Lang>('en')
// Nesting depth lets the module-level t() follow the INNERMOST provider even
// though React runs child effects before parent effects (a plain "set on
// mount" would let the outer provider win). Entries are tracked in a stack;
// the deepest live entry wins, and the pre-provider language is restored when
// the last provider unmounts. This also survives StrictMode's simulated
// remount because the effect re-registers after the cleanup.
const LangDepthCtx = createContext(0)

interface LangEntry {
  id: number
  depth: number
  lang: Lang
}

const langEntries: LangEntry[] = []
let nextLangEntryID = 0
let baseLang: Lang | null = null

function syncModuleLang(): void {
  let best: LangEntry | undefined
  for (const entry of langEntries) {
    if (!best || entry.depth >= best.depth) best = entry
  }
  setUiLang(best ? best.lang : (baseLang ?? 'en'))
}

function registerLang(depth: number, lang: Lang): number {
  if (langEntries.length === 0) baseLang = currentLang()
  const id = nextLangEntryID++
  langEntries.push({ id, depth, lang })
  syncModuleLang()
  return id
}

function unregisterLang(id: number): void {
  const idx = langEntries.findIndex((entry) => entry.id === id)
  if (idx >= 0) langEntries.splice(idx, 1)
  if (langEntries.length === 0) {
    if (baseLang !== null) setUiLang(baseLang)
    baseLang = null
    return
  }
  syncModuleLang()
}

export function UiLangProvider({ lang = 'en', children }: { lang?: Lang; children: ReactNode }) {
  const depth = useContext(LangDepthCtx)
  // Sync module-level t() (non-React call sites such as lib/api-error) in an
  // effect, not during render: StrictMode double-invokes render bodies.
  useEffect(() => {
    const id = registerLang(depth, lang)
    return () => unregisterLang(id)
  }, [lang, depth])
  // Keep the document language in sync for screen readers and :lang() CSS.
  useEffect(() => {
    if (typeof document !== 'undefined') {
      document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en'
    }
  }, [lang])
  return (
    <LangDepthCtx.Provider value={depth + 1}>
      <LangCtx.Provider value={lang}>{children}</LangCtx.Provider>
    </LangDepthCtx.Provider>
  )
}

export function useLang(): Lang {
  return useContext(LangCtx)
}

/** Get copy inside React components: const t = useT() -> t('auth.signIn.submit'). */
export function useT() {
  const lang = useContext(LangCtx)
  return useMemo(() => (key: string, vars?: Record<string, string | number>) => translate(lang, key, vars), [lang])
}

export type { Lang }
