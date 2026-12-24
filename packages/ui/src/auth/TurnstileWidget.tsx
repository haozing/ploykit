/**
 * Cloudflare Turnstile front-end widget (human verification).
 *
 * Mount condition: the public /config delivers a non-empty `turnstile_site_key` (admin
 * console config or TURNSTILE_SITE_KEY env). Products without it render null and inject
 * no script -- this is the framework compatibility baseline: ploykit products that do not
 * enable Turnstile see zero difference.
 *
 * Usage (three auth form sites: register / forgot password / sign-in code send):
 *
 *   const turnstileRef = useRef<TurnstileWidgetHandle>(null)
 *   const [token, setToken] = useState<string | null>(null)
 *   <TurnstileWidget ref={turnstileRef} onToken={setToken}
 *                    onExpire={() => setToken(null)} />
 *   // The submit button is disabled while "site key non-empty && token empty";
 *   // requests go through lib/turnstile's postTurnstileProtected (X-Turnstile-Token header).
 *
 * Token lifecycle: valid for 300s and **one-time** (consumed by server siteverify). After a
 * failed form submission you must call `turnstileRef.current?.reset()` for a fresh challenge;
 * never reuse the old token to retry.
 *
 * Script loading: api.js is injected via DOM + `document.getElementById` placeholder dedupe
 * (same pattern as example/web GA4 bootGA4); a module-level promise gate ensures React 19
 * StrictMode double-mount and SPA route round-trips inject only one `<script>`. On load failure
 * (network error / CSP block) the gate is invalidated, the leftover node removed, and the error
 * surfaced via onError; the next mount (re-entering the route, refreshing the page) retries
 * naturally.
 *
 * window.turnstile types use a `declare global` declaration merge in this file: the repo has no
 * convention for global window extension .d.ts files (GA4's gtag is also handled locally on the
 * product side), and third-party globals injected by the official api.js should not spread;
 * keep the declaration next to its only consumer.
 */
import { useEffect, useImperativeHandle, useRef, type Ref } from 'react'
import { useSiteConfig } from '@ploykit/hooks'
import { turnstileSiteKey } from '../lib/turnstile'
// Non-component call site (the module-level loadTurnstileApi Error message goes straight to the form
// error slot via onError): use module-level t (g7 shard auth.turnstile.*), which follows setUiLang.
import { t } from '../i18n'

const SCRIPT_ID = 'ploykit-turnstile-api'
const SCRIPT_SRC = 'https://challenges.cloudflare.com/turnstile/v0/api.js'
const SCRIPT_SELECTOR = 'script[src*="challenges.cloudflare.com/turnstile/v0/api.js"]'
const SCRIPT_TIMEOUT_MS = 15_000

/** Parameter surface of the official api.js explicit render (only the subset this component uses). */
export interface TurnstileRenderOptions {
  sitekey: string
  theme?: 'light' | 'dark' | 'auto'
  size?: 'normal' | 'compact' | 'flexible'
  callback?: (token: string) => void
  'expired-callback'?: () => void
  'error-callback'?: (errorCode: string) => void
  'timeout-callback'?: () => void
}

/** Global object injected by challenges.cloudflare.com/turnstile/v0/api.js. */
export interface TurnstileApi {
  render(container: HTMLElement | string, options: TurnstileRenderOptions): string
  reset(widgetId?: string): void
  remove(widgetId?: string): void
}

declare global {
  interface Window {
    turnstile?: TurnstileApi
  }
}

// Module-level one-shot load gate: null = not injected yet or the last failure invalidated it.
let scriptPromise: Promise<void> | null = null

function loadTurnstileApi(): Promise<void> {
  if (scriptPromise) return scriptPromise
  if (typeof window === 'undefined') {
    return Promise.reject(new Error(t('auth.turnstile.browserOnly')))
  }
  scriptPromise = new Promise<void>((resolve, reject) => {
    // Already ready (second mount in the same page session): pass the gate directly.
    if (window.turnstile) return resolve()
    // Reuse an official api.js the host may already have injected (any id/src),
    // otherwise inject our own.
    let script = document.querySelector(SCRIPT_SELECTOR) as HTMLScriptElement | null
    const created = !script
    if (!script) {
      script = document.createElement('script')
      script.id = SCRIPT_ID
      script.src = SCRIPT_SRC
      script.async = true
      document.head.appendChild(script)
    }
    let settled = false
    let timer: ReturnType<typeof setTimeout> | undefined
    const cleanup = () => {
      if (timer !== undefined) clearTimeout(timer)
      script!.removeEventListener('load', onLoad)
      script!.removeEventListener('error', onError)
    }
    const fail = (message: string) => {
      if (settled) return
      settled = true
      cleanup()
      scriptPromise = null
      // On failure invalidate the gate and remove the self-created leftover node; the next mount re-injects (natural retry).
      if (created) script!.remove()
      reject(new Error(message))
    }
    const onLoad = () => {
      if (settled) return
      if (window.turnstile) {
        settled = true
        cleanup()
        resolve()
      } else {
        fail(t('auth.turnstile.missingGlobal'))
      }
    }
    const onError = () => fail(t('auth.turnstile.loadFailedDetail'))
    // An already-loaded script never fires `load` again: bound the wait so the
    // promise can never hang forever.
    timer = setTimeout(() => fail(t('auth.turnstile.loadFailedDetail')), SCRIPT_TIMEOUT_MS)
    script.addEventListener('load', onLoad, { once: true })
    script.addEventListener('error', onError, { once: true })
  })
  return scriptPromise
}

/** Test isolation helper: clears the module-level gate and placeholder node (same convention as the client package's __resetApiForTests). */
export function __resetTurnstileForTests(): void {
  scriptPromise = null
  document.getElementById(SCRIPT_ID)?.remove()
}

export interface TurnstileWidgetHandle {
  /**
   * Reset the challenge: discard the current (possibly consumed/expired) token and issue a new one.
   * Must be called after a failed form submission -- tokens are one-time, the old value cannot be reused.
   */
  reset: () => void
}

export interface TurnstileWidgetProps {
  /** Called with a new token (challenge passed). */
  onToken: (token: string) => void
  /** Called when the token expires (300s); consumers should clear their local token. */
  onExpire?: () => void
  /** Called on script load / challenge error (copy comes from the i18n dictionary and can go straight into a form error slot). */
  onError?: (message: string) => void
  /** Passthrough of the official theme parameter, default 'auto'. */
  theme?: 'light' | 'dark' | 'auto'
  /** Passthrough of the official size parameter, default 'normal'. */
  size?: 'normal' | 'compact' | 'flexible'
  /** React 19: ref passed as a normal prop (no forwardRef convention in this repo). */
  ref?: Ref<TurnstileWidgetHandle>
}

export function TurnstileWidget({
  onToken,
  onExpire,
  onError,
  theme = 'auto',
  size = 'normal',
  ref,
}: TurnstileWidgetProps) {
  const { data: siteCfg } = useSiteConfig()
  const siteKey = turnstileSiteKey(siteCfg)

  const containerRef = useRef<HTMLDivElement>(null)
  const widgetIdRef = useRef<string | null>(null)

  // Callbacks are forwarded through a ref: a parent passing new closures on every render (common: a
  // setToken wrapper) must not trigger widget teardown/recreation (remove + render interrupts an in-flight challenge).
  const onTokenRef = useRef(onToken)
  onTokenRef.current = onToken
  const onExpireRef = useRef(onExpire)
  onExpireRef.current = onExpire
  const onErrorRef = useRef(onError)
  onErrorRef.current = onError

  useEffect(() => {
    if (!siteKey) return
    let cancelled = false
    loadTurnstileApi().then(
      () => {
        if (cancelled) return
        const el = containerRef.current
        const turnstile = window.turnstile
        if (!el || !turnstile) return
        widgetIdRef.current = turnstile.render(el, {
          sitekey: siteKey,
          theme,
          size,
          callback: (token) => onTokenRef.current(token),
          'expired-callback': () => onExpireRef.current?.(),
          'error-callback': (code) => {
            // An errored challenge invalidates any token it issued earlier —
            // clear it so the form cannot submit a known-dead token.
            onExpireRef.current?.()
            onErrorRef.current?.(t('auth.turnstile.error', { code }))
          },
          'timeout-callback': () => onExpireRef.current?.(),
        })
      },
      (err: unknown) => {
        if (cancelled) return
        onErrorRef.current?.(err instanceof Error ? err.message : t('auth.turnstile.loadFailed'))
      },
    )
    return () => {
      cancelled = true
      const id = widgetIdRef.current
      widgetIdRef.current = null
      if (id !== null && window.turnstile) {
        try {
          window.turnstile.remove(id)
        } catch {
          // Under an unmount race the widget may already have been removed by the official script; ignore.
        }
      }
    }
  }, [siteKey, theme, size])

  useImperativeHandle(
    ref,
    () => ({
      reset: () => {
        const id = widgetIdRef.current
        if (id !== null && window.turnstile) {
          try {
            window.turnstile.reset(id)
          } catch {
            // reset arrived before the challenge finished rendering; ignore.
          }
        }
      },
    }),
    [],
  )

  // No site key configured: render null, zero DOM, zero script injection.
  if (!siteKey) return null
  return <div ref={containerRef} data-testid="turnstile-widget" />
}
