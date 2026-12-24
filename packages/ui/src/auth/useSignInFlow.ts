import { createElement, Fragment, useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import { useLocation } from '../router'
import { useLogin } from '@ploykit/hooks'
import { useApi } from '@ploykit/hooks'
import { useAuth } from '@ploykit/hooks'
import { useSiteConfig } from '@ploykit/hooks'
import { apiErrorMessage } from '../lib/api-error'
import { postTurnstileProtected, turnstileSiteKey } from '../lib/turnstile'
import { DEFAULT_KIT_LABELS, useKitLabels, type KitLabels } from '../labels/kit-labels'
import { useT } from '../i18n'
import type { TurnstileWidgetHandle } from './TurnstileWidget'

/**
 * All state and behavior of the sign-in form (no JSX).
 *
 * Extracted for code splitting: sign-in has three shapes (email-first / password-only / two-tab),
 * and two-tab needs Base UI's Tabs primitive (~6.6KB gzip). Keeping the logic in this one hook
 * lets each of the three renderers import only the UI it needs -- shapes that don't use tabs never
 * pull it into their chunk.
 *
 * Behavior matches the previous inline SignInForm implementation line for line: code send + 60s
 * cooldown, code submission (useLogin().submit), password submission (POST /auth/login + refresh()),
 * and loginRedirectTarget's open-redirect guard.
 */

export const SEND_COOLDOWN_S = 60

// Control characters (including TAB/LF/CR): the URL parser strips them before parsing, so `/\t/evil.com`
// becomes `//evil.com`.
const urlControlChars = /[\u0000-\u001f\u007f]/;

/**
 * Redirect target guard: only same-site absolute paths are accepted.
 *
 * Why not just check the `//` prefix: the browser URL parser treats **backslash as `/`** (the WHATWG
 * URL spec's "special" scheme rule), so `/\evil.com` and `//evil.com` resolve identically -- both to
 * `https://evil.com/`. Control characters are stripped likewise, so `/\t/evil.com` also becomes an
 * external site. Both forms bypass a naive prefix guard, forming an open redirect.
 *
 * The check is now **the parser itself**: parse against the in-site base and see whether the result
 * is still same-origin with the base. This is more robust than enumerating dangerous characters --
 * whatever URL parsing rules change later, we still compare against its own result.
 */
export function loginRedirectTarget(from: unknown, fallback = '/app'): string {
  if (typeof from !== 'string' || from === '') return fallback
  if (!from.startsWith('/')) return fallback
  // First block control characters and backslashes: not to patch the parser, but because such input
  // never has a legitimate use, and allowing it only lets "looks like a same-site path" silently become an external site.
  if (urlControlChars.test(from) || from.includes('\\')) return fallback
  if (from.startsWith('//')) return fallback
  try {
    // Parse against the configured site as base; the result must be same-origin with the base or it is treated as external.
    const base = typeof window !== 'undefined' && window.location?.origin
      ? window.location.origin
      : 'http://localhost'
    const resolved = new URL(from, base)
    if (resolved.origin !== new URL(base).origin) return fallback
    return resolved.pathname + resolved.search + resolved.hash || fallback
  } catch {
    return fallback
  }
}

export interface UseSignInFlowOptions {
  onSuccess?: () => void
  /** Fallback redirect target (used when location.state.from is missing or invalid). */
  loginRedirectTarget?: string
  /**
   * Whether password sign-in attaches human verification (default false). Should only be enabled when
   * the product guards POST /auth/login on the server (identityhttp.Deps.LoginGuard) -- both sides must
   * be on together: client-only adds a challenge the server never verifies; server-only means the
   * password form never sends the token the server expects (100% sign-in failure).
   */
  turnstileOnPassword?: boolean
}

/** The corresponding keys in the i18n dictionary (g7 shard) for kit-labels' signIn keys. */
const SIGNIN_I18N_KEYS = {
  signInEmailLabel: 'auth.signIn.emailLabel',
  signInCodeLabel: 'auth.signIn.codeLabel',
  signInPasswordLabel: 'auth.signIn.passwordLabel',
  sendCode: 'auth.signIn.sendCode',
  signInCodeTab: 'auth.signIn.codeTab',
  signInPasswordTab: 'auth.signIn.passwordTab',
  signInSubmitCode: 'auth.signIn.submit',
  signInSubmitPassword: 'auth.signIn.submit',
  signInForgotPassword: 'auth.signIn.forgot',
  signInCreateAccount: 'auth.signIn.createAccount',
} as const

/**
 * Dictionary resolution for the kit-labels signIn keys (i18n plan B, g7 shard):
 *
 * - Values **explicitly** overridden by the host via KitLabelsProvider / labels prop still apply -- the
 *   test is "differs from DEFAULT_KIT_LABELS" (string value comparison / function reference comparison;
 *   with no Provider, useKitLabels returns DEFAULT itself, so function keys share references).
 * - Non-overridden keys no longer use the built-in Chinese defaults; they go through the t() dictionary
 *   (EN by default, zh optional). kit-labels.tsx itself is untouched (same ruling as the g10 shard: other
 *   components' kit keys are unaffected).
 */
export function resolveSignInKitLabels(rawKit: Required<KitLabels>, t: (key: string, vars?: Record<string, string | number>) => string): Required<KitLabels> {
  const out: Required<KitLabels> = { ...rawKit }
  for (const key of Object.keys(SIGNIN_I18N_KEYS) as (keyof typeof SIGNIN_I18N_KEYS)[]) {
    if (out[key] !== DEFAULT_KIT_LABELS[key]) continue
    out[key] = t(SIGNIN_I18N_KEYS[key])
  }
  if (out.resendWithCooldown === DEFAULT_KIT_LABELS.resendWithCooldown) {
    out.resendWithCooldown = (seconds: number) => t('auth.signIn.resendIn', { seconds })
  }
  if (out.signInLegalNote === DEFAULT_KIT_LABELS.signInLegalNote) {
    out.signInLegalNote = (termsUrl: string, privacyUrl: string) =>
      createElement(
        Fragment,
        null,
        t('auth.signIn.legalIntro'), ' ',
        createElement('a', { href: termsUrl, target: '_blank', rel: 'noopener noreferrer', className: 'text-primary hover:underline' }, t('auth.signIn.legalTerms')),
        ' ', t('auth.signIn.legalAnd'), ' ',
        createElement('a', { href: privacyUrl, target: '_blank', rel: 'noopener noreferrer', className: 'text-primary hover:underline' }, t('auth.signIn.legalPrivacy')),
      )
  }
  return out
}

export function useSignInFlow({
  onSuccess,
  loginRedirectTarget: redirectFallback,
  turnstileOnPassword = false,
}: UseSignInFlowOptions) {
  const rawKit = useKitLabels()
  const t = useT()
  // kit override first, the rest go through the dictionary (see resolveSignInKitLabels comment).
  const kit = useMemo(() => resolveSignInKitLabels(rawKit, t), [rawKit, t])
  const { submit, loading, error: codeError } = useLogin()
  const api = useApi()
  const { refresh } = useAuth()

  // Turnstile: /auth/send-code is the email-cost endpoint; when /config returns a non-empty site key,
  // a token is required (products without it see zero difference). Code submission (/auth/verify-code) is not guarded.
  // Password sign-in (/auth/login) is not guarded by default -- server BotGuard does not verify it; only
  // when the product explicitly enables turnstileOnPassword (matching server Deps.LoginGuard) does the password
  // form carry its own widget instance. Widget instances and token state live in the flow: all three shape
  // renderers (email-first / tabs / modal reuse) obtain refs and callbacks through the flow object
  // instead of wiring their own.
  const { data: siteCfg, isPending: configPending, isError: configError, refetch: refetchConfig } = useSiteConfig()
  // /config drives whether the product has Turnstile enabled. While it is
  // loading (or after it failed) "no site key yet" is NOT the same as "no
  // Turnstile": never let a submit through without the token the server will
  // demand. `undefined` flags keep mocks/legacy shapes working.
  const configReady = configPending !== true && configError !== true
  const configFailed = configError === true
  const turnstileRequired = turnstileSiteKey(siteCfg) !== null
  const [turnstileToken, setTurnstileToken] = useState<string | null>(null)
  const turnstileRef = useRef<TurnstileWidgetHandle>(null)

  // The password form's widget is independent of the code-send one: tokens are one-time; after a failed
  // password submit only its own instance resets, without touching the code-send challenge state (switching tabs back and forth does not interfere).
  const pwTurnstileRequired = turnstileOnPassword && turnstileRequired
  const [pwTurnstileToken, setPwTurnstileToken] = useState<string | null>(null)
  const pwTurnstileRef = useRef<TurnstileWidgetHandle>(null)

  const from = loginRedirectTarget(
    (useLocation().state as { from?: unknown } | null)?.from,
    redirectFallback,
  )

  const [email, setEmail] = useState('')
  const [code, setCode] = useState('')
  const [codeSent, setCodeSent] = useState(false)
  const [sentToEmail, setSentToEmail] = useState<string | null>(null)
  const [codeSubmitError, setCodeSubmitError] = useState<string | null>(null)

  const [sending, setSending] = useState(false)
  const [sendError, setSendError] = useState<string | null>(null)
  const [cooldown, setCooldown] = useState(0)

  useEffect(() => {
    if (cooldown <= 0) return
    const t = setInterval(() => setCooldown((c) => c - 1), 1_000)
    return () => clearInterval(t)
  }, [cooldown])

  const [password, setPassword] = useState('')
  const [pwLoading, setPwLoading] = useState(false)
  const [pwError, setPwError] = useState<string | null>(null)

  // Editing the email after a code was sent must reset the code step: leaving
  // codeSent=true lets the user submit a code against a different address.
  const changeEmail = (next: string) => {
    setEmail(next)
    if (sentToEmail !== null && next.trim() !== sentToEmail) {
      setCodeSent(false)
      setSentToEmail(null)
      setCode('')
      setSendError(null)
    }
    if (next.trim() !== email) {
      setPwError(null)
      setCodeSubmitError(null)
    }
  }

  const succeed = onSuccess ?? (() => { window.location.href = from })

  const handleSendCode = async () => {
    if (!configReady || !email || sending || cooldown > 0) return
    // When Turnstile is enabled and no token is available, do not send (the button is disabled too; this is a behavior fallback).
    if (turnstileRequired && !turnstileToken) return
    setSending(true)
    setSendError(null)
    try {
      await postTurnstileProtected('/auth/send-code', { email }, turnstileToken)
      setCodeSent(true)
      setSentToEmail(email)
      setCodeSubmitError(null)
      setCooldown(SEND_COOLDOWN_S)
      // One-time token: consumed by the server as soon as code send succeeds. Resending after cooldown needs a new
      // challenge, so clear the old value and reset the widget now (rather than waiting for a failed resend).
      if (turnstileRequired) {
        setTurnstileToken(null)
        turnstileRef.current?.reset()
      }
    } catch (e) {
      setSendError(apiErrorMessage(e, t('auth.signIn.sendCodeFailed')))
      if (turnstileRequired) {
        setTurnstileToken(null)
        turnstileRef.current?.reset()
      }
    } finally {
      setSending(false)
    }
  }

  const handleCodeSubmit = async (e: FormEvent) => {
    e.preventDefault()
    // State-machine guard: a code can only be submitted for the address it was
    // sent to, and only after a send actually succeeded.
    if (!codeSent || !sentToEmail || email.trim() !== sentToEmail || !code) return
    setCodeSubmitError(null)
    const result = await submit(email, code)
    if (result.ok) {
      succeed()
      return
    }
    setCodeSubmitError(
      apiErrorMessage(result.cause ?? result.error, t('auth.signIn.signInFailed')),
    )
  }

  const handlePasswordSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (!configReady) return
    // Same fallback as code send: when password sign-in has Turnstile and the new token is not ready, do not send
    // (the button is disabled too).
    if (pwTurnstileRequired && !pwTurnstileToken) return
    setPwError(null)
    setPwLoading(true)
    try {
      if (pwTurnstileRequired) {
        await postTurnstileProtected('/auth/login', { email, password }, pwTurnstileToken)
      } else {
        await api.post('/auth/login', { email, password })
      }
      await refresh()
      succeed()
    } catch (err) {
      setPwError(apiErrorMessage(err, t('auth.signIn.signInFailed')))
      // One-time token: consumed/invalidated now whether the failure was the password or the human verification,
      // so reset the widget for the user to get a new challenge and retry.
      if (pwTurnstileRequired) {
        setPwTurnstileToken(null)
        pwTurnstileRef.current?.reset()
      }
    } finally {
      setPwLoading(false)
    }
  }

  // Four-state send button copy: cooldown > sent > sending > initial. Shared by three sites (tabs code
  // inline, email-first first-screen primary button, email-first inline resend); cooldown/initial states come
  // from the resolved kit (host override first, otherwise the g7 dictionary).
  const sendButtonLabel =
    sending
      ? t('auth.signIn.sending')
      : cooldown > 0
        ? kit.resendWithCooldown(cooldown)
        : codeSent
          ? t('auth.signIn.resend')
          : kit.sendCode

  return {
    kit,
    from,
    email, setEmail, changeEmail,
    code, setCode,
    codeSent, setCodeSent,
    sending, sendError, setSendError, cooldown,
    loading, codeError: codeSubmitError ?? codeError,
    configReady,
    configFailed,
    refetchConfig,
    password, setPassword,
    pwLoading, pwError, setPwError,
    handleSendCode,
    handleCodeSubmit,
    handlePasswordSubmit,
    sendButtonLabel,
    turnstileRequired,
    turnstileToken,
    turnstileRef,
    setTurnstileToken,
    clearTurnstileToken: () => setTurnstileToken(null),
    pwTurnstileRequired,
    pwTurnstileToken,
    pwTurnstileRef,
    setPwTurnstileToken,
    clearPwTurnstileToken: () => setPwTurnstileToken(null),
  }
}

export type SignInFlow = ReturnType<typeof useSignInFlow>
