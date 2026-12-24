import type { paths } from './types'

// Error taxonomy: 'business' = the application answered (fix your input /
// permissions per its message); 'gateway' = an answer arrived but not from the
// application — proxy error pages, gateway timeouts, non-JSON bodies (retry
// later, do NOT show "change your parameters" copy); 'network' = no answer at
// all — transport failure or caller abort (check connection / retry later).
// Derived from (status, code) at construction so every throw site — including
// future ones — carries it. shuijing field report: a 504 E_TIMEOUT was shown
// as "these parameters produce no plan" for many rounds because callers had
// to reverse-engineer this classification from scattered status/code checks.
export type ApiErrorKind = 'business' | 'network' | 'gateway'

function classifyKind(status: number, code: string): ApiErrorKind {
  if (code === 'E_ABORTED' || code === 'E_NETWORK') return 'network'
  if (code === 'E_TIMEOUT' || code === 'E_MALFORMED_RESPONSE' || code === 'E_CSRF_BOOTSTRAP') return 'gateway'
  if (status === 502 || status === 503 || status === 504) return 'gateway'
  return 'business'
}

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly details?: unknown
  readonly kind: ApiErrorKind

  readonly retryAfter?: number
  constructor(status: number, code: string, message: string, details?: unknown, retryAfter?: number) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.kind = classifyKind(status, code)
    this.details = details
    this.retryAfter = retryAfter
  }
}

// Wrap a raw fetch rejection (transport failure / abort) into the ApiError
// taxonomy. Before this, a dead server threw a bare TypeError("Failed to
// fetch") with no status/code/kind — unclassifiable by UI error mapping.
function toTransportError(err: unknown): ApiError {
  if (err instanceof ApiError) return err
  if (err instanceof Error && err.name === 'AbortError') {
    return new ApiError(0, 'E_ABORTED', 'request aborted')
  }
  const msg = err instanceof Error ? err.message : String(err)
  return new ApiError(0, 'E_NETWORK', `network request failed: ${msg}`)
}

export function isApiError(err: unknown, code?: string): err is ApiError {
  return err instanceof ApiError && (code === undefined || err.code === code)
}

let csrfToken: string | null = null
let csrfBootstrap: Promise<string> | null = null
// Single-flight guard for the CSRF self-heal (see healCsrf below): concurrent
// 403s must share one clear+bootstrap cycle instead of each running its own.
let csrfHeal: Promise<void> | null = null

type WorkspaceIdProvider = () => string | null
let workspaceIdProvider: WorkspaceIdProvider = () => null
// Set by PloykitProvider's kit mode (workspaceHeaderSource==='kit'): while
// registered, a null workspace id means "provider not hydrated yet" (auth +
// workspaces queries still in flight), NOT "no workspace" — the backend
// rejects header-less /api calls with 400 E_VALIDATION and react-query
// caches that failure as the page's first impression (studio first-open
// walkthrough). Await one microtask-drained gate instead of sending bare.
let providerGate: Promise<void> | null = null

export function setWorkspaceIdProvider(provider: WorkspaceIdProvider): void {
  workspaceIdProvider = provider
}

/** Test/consumer seam: arm the hydration gate before first render. */
export function armWorkspaceGate(): void {
  providerGate = new Promise((resolve) => { providerGateResolve = resolve })
}
let providerGateResolve: (() => void) | null = null

/** Called by the kit provider once the workspace header value is real. */
export function signalWorkspaceReady(): void {
  providerGateResolve?.()
  providerGateResolve = null
  providerGate = null
}

async function waitForWorkspaceGate(): Promise<void> {
  if (providerGate) await providerGate
}

// Neutral, non-localized fallback: the UI layer maps `code` to product
// language (packages/ui api-error), so the SDK must not bake in one language.
const FALLBACK_ERROR_MESSAGE = 'request failed'

function isCrossOriginUrl(path: string): boolean {
  if (typeof location === 'undefined') return false
  try {
    return new URL(path, location.href).origin !== location.origin
  } catch {
    return false
  }
}

function defaultCsrfConfigUrl(path: string): string {
  if (/^https?:\/\//i.test(path)) {
    try {
      return `${new URL(path).origin}/config`
    } catch {
      // Fall through to the same-origin default.
    }
  }
  return '/config'
}

function joinBaseUrl(baseUrl: string, path: string): string {
  if (!baseUrl || /^https?:\/\//i.test(path)) return path
  const base = baseUrl.replace(/\/+$/, '')
  return path.startsWith('/') ? `${base}${path}` : `${base}/${path}`
}

function pathStartsWithApi(path: string): boolean {
  if (path.startsWith('/api')) return true
  if (/^https?:\/\//i.test(path)) {
    try {
      return new URL(path).pathname.startsWith('/api')
    } catch {
      return false
    }
  }
  return false
}

interface CsrfContext {
  credentials: RequestCredentials
  configUrl: string
}

const DEFAULT_CSRF_CONTEXT: CsrfContext = { credentials: 'same-origin', configUrl: '/config' }

function ensureCsrfToken(timeoutMs: number, ctx: CsrfContext = DEFAULT_CSRF_CONTEXT): Promise<string> {
  if (csrfToken) return Promise.resolve(csrfToken)
  csrfBootstrap ??= fetchWithTimeout(ctx.configUrl, { method: 'GET', credentials: ctx.credentials }, timeoutMs)
    .then(async ({ response, readBody, dispose }) => {
      try {
        if (!response.ok) throw new ApiError(response.status, 'E_CSRF_BOOTSTRAP', `CSRF bootstrap failed (${response.status})`)
        let data: { csrf_token?: string }
        try {
          data = await readBody(() => response.json()) as { csrf_token?: string }
        } catch (err) {
          if (isApiError(err)) throw err
          throw new ApiError(0, 'E_CSRF_BOOTSTRAP', 'CSRF bootstrap: non-JSON response')
        }
        if (!data.csrf_token) throw new ApiError(0, 'E_CSRF_BOOTSTRAP', 'CSRF bootstrap: response missing csrf_token')
        csrfToken = data.csrf_token
        return csrfToken
      } finally {
        dispose()
      }
    })
    .catch((err: unknown) => {
      csrfBootstrap = null
      throw err
    })
  return csrfBootstrap
}

function maybeRefreshCsrf(data: unknown): void {
  if (
    typeof data === 'object' &&
    data !== null &&
    'csrf_token' in data &&
    typeof (data as { csrf_token: unknown }).csrf_token === 'string'
  ) {
    csrfToken = (data as { csrf_token: string }).csrf_token
  }
}

// Self-heal for a CSRF rejection: drop the stale cached token and re-bootstrap
// from /config. Single-flight on purpose — clearing csrfBootstrap inside the
// heal (the v0.7.4 behavior) removed the only guard protecting /config, so N
// concurrent 403s each triggered their own serial refetch (a thundering herd;
// behind a proxy that intermittently drops cookies the storm could keep
// failing). All concurrent rejections now await the SAME clear+bootstrap
// cycle. A late rejection of an old token (arriving after another request
// already healed and installed a newer one) sees a different current token and
// reuses it instead of clearing the fresh value.
function healCsrf(timeoutMs: number, ctx: CsrfContext, failedToken: string | null): Promise<void> {
  if (csrfToken !== null && csrfToken !== failedToken) return Promise.resolve()
  csrfHeal ??= (async () => {
    if (csrfToken === failedToken) {
      csrfToken = null
      csrfBootstrap = null
    }
    await ensureCsrfToken(timeoutMs, ctx)
  })().finally(() => { csrfHeal = null })
  return csrfHeal
}

export interface ApiFetchOptions extends Omit<RequestInit, 'body'> {
  body?: unknown

  responseType?: 'json' | 'blob'

  timeoutMs?: number

  /**
   * Skip CSRF bootstrap and X-CSRF-Token injection for machine/PAT requests.
   * An explicit `Authorization: Bearer ...` header skips CSRF automatically.
   */
  skipCsrf?: boolean

  /**
   * Optional base URL prepended to relative `path` values (for example
   * `https://api.example.com`). Absolute paths are left untouched.
   */
  baseUrl?: string

  /**
   * URL of the CSRF bootstrap endpoint. Defaults to `/config` (or
   * `<origin>/config` when the resolved request URL is absolute).
   */
  csrfConfigUrl?: string
}

export const DEFAULT_TIMEOUT_MS = 15000

interface TimedFetch {
  response: Response

  readBody<T>(read: () => Promise<T>): Promise<T>

  /** Release the timeout and caller-abort listeners. Idempotent. */
  dispose(): void
}

async function fetchWithTimeout(
  path: string,
  init: RequestInit,
  timeoutMs: number,
): Promise<TimedFetch> {
  const outer = init.signal
  if (!timeoutMs || timeoutMs <= 0) {
    let response: Response
    try {
      response = await fetch(path, init)
    } catch (err) {
      if (outer?.aborted) {
        throw new ApiError(0, 'E_ABORTED', 'request aborted by caller')
      }
      throw toTransportError(err)
    }
    return {
      response,
      readBody: async <T,>(read: () => Promise<T>): Promise<T> => {
        try {
          return await read()
        } catch (err) {
          if (outer?.aborted || (err instanceof Error && err.name === 'AbortError')) {
            throw new ApiError(0, 'E_ABORTED', 'request aborted by caller')
          }
          throw err
        }
      },
      dispose: () => {},
    }
  }
  if (outer?.aborted) {
    throw new ApiError(0, 'E_ABORTED', 'request aborted by caller')
  }
  const controller = new AbortController()
  const startedAt = Date.now()
  let timedOut = false
  let cleanedUp = false
  let bodyTimer: ReturnType<typeof setTimeout> | null = null
  const timer = setTimeout(() => {
    timedOut = true
    controller.abort()
  }, timeoutMs)
  const cascade = () => controller.abort()
  const dispose = () => {
    if (cleanedUp) return
    cleanedUp = true
    clearTimeout(timer)
    if (bodyTimer !== null) clearTimeout(bodyTimer)
    if (outer) outer.removeEventListener('abort', cascade)
  }
  if (outer) {
    if (outer.aborted) controller.abort()
    else outer.addEventListener('abort', cascade)
  }
  try {
    const response = await fetch(path, { ...init, signal: controller.signal })
    // Headers arrived: the deadline moves into readBody (computed from
    // startedAt), but the caller's abort listener stays attached until the
    // body read settles — a cancel during a slow body download must still
    // abort the underlying request instead of waiting for the body timer.
    clearTimeout(timer)
    return {
      response,
      readBody: async <T,>(read: () => Promise<T>): Promise<T> => {
        try {
          const remaining = timeoutMs - (Date.now() - startedAt)
          if (remaining <= 0) {
            timedOut = true
            controller.abort()
            throw new ApiError(0, 'E_TIMEOUT', `request timed out after ${timeoutMs}ms`)
          }
          let bodyTimedOut = false
          bodyTimer = setTimeout(() => {
            bodyTimedOut = true
            controller.abort()
          }, remaining)
          try {
            return await read()
          } catch (err) {
            if (outer?.aborted) {
              throw new ApiError(0, 'E_ABORTED', 'request aborted by caller')
            }
            if (bodyTimedOut || timedOut) {
              throw new ApiError(0, 'E_TIMEOUT', `request timed out after ${timeoutMs}ms`)
            }
            if (err instanceof Error && err.name === 'AbortError') {
              throw new ApiError(0, 'E_ABORTED', 'request aborted during body read')
            }
            throw err
          }
        } finally {
          dispose()
        }
      },
      dispose,
    }
  } catch (err) {
    dispose()
    if (outer?.aborted) {
      throw new ApiError(0, 'E_ABORTED', 'request aborted by caller')
    }
    if (timedOut) {
      throw new ApiError(0, 'E_TIMEOUT', `request timed out after ${timeoutMs}ms`)
    }
    throw toTransportError(err)
  }
}

function parseRetryAfter(res: Response): number | undefined {
  const v = res.headers.get('retry-after')
  if (!v) return undefined
  const n = Number(v)
  if (Number.isFinite(n) && v.trim() !== '' && n >= 0) return Math.floor(n)
  const at = Date.parse(v)
  if (!Number.isNaN(at)) return Math.max(0, Math.ceil((at - Date.now()) / 1000))
  return undefined
}

interface ErrorEnvelope {
  error?: unknown
  message?: unknown
  details?: unknown
}

// A CSRF rejection is either the framework's machine-readable marker
// (details.csrf_rejected, set by webx writeCSRFError) or — backward compat
// with servers older than the marker — a 403 carrying the exact gorilla
// envelope and message. Origin-check failures also carry csrf_rejected, but a
// fresh token cannot fix a TrustedOrigins mismatch, so they are excluded from
// self-heal and fall through as a normal error.
function isCsrfRejection(status: number, body: ErrorEnvelope): boolean {
  const details = body.details
  if (details !== null && typeof details === 'object') {
    const d = details as { csrf_rejected?: unknown; origin_check?: unknown }
    if (d.origin_check === 'failed') return false
    if (d.csrf_rejected === true) return true
  }
  return (
    status === 403 &&
    body.error === 'E_FORBIDDEN' &&
    body.message === 'CSRF token missing or invalid'
  )
}

interface EncodedBody {
  body: BodyInit | undefined
  isJson: boolean
}

function encodeRequestBody(body: unknown): EncodedBody {
  if (body === undefined) return { body: undefined, isJson: false }
  if (typeof FormData !== 'undefined' && body instanceof FormData) {
    return { body, isJson: false }
  }
  if (typeof URLSearchParams !== 'undefined' && body instanceof URLSearchParams) {
    return { body, isJson: false }
  }
  if (typeof Blob !== 'undefined' && body instanceof Blob) {
    return { body, isJson: false }
  }
  if (typeof ArrayBuffer !== 'undefined') {
    if (body instanceof ArrayBuffer) return { body, isJson: false }
    if (ArrayBuffer.isView(body)) return { body: body as unknown as BodyInit, isJson: false }
  }
  if (typeof ReadableStream !== 'undefined' && body instanceof ReadableStream) {
    return { body: body as unknown as BodyInit, isJson: false }
  }
  if (typeof body === 'string') {
    // Already serialized: pass through untouched; the caller owns Content-Type.
    return { body, isJson: false }
  }
  return { body: JSON.stringify(body), isJson: true }
}

export async function apiFetch<T>(path: string, options: ApiFetchOptions = {}): Promise<T> {
  const method = options.method?.toUpperCase() ?? 'GET'
  const isWrite = method !== 'GET' && method !== 'HEAD'
  const timeoutMs = options.timeoutMs ?? DEFAULT_TIMEOUT_MS
  const url = options.baseUrl ? joinBaseUrl(options.baseUrl, path) : path
  const credentials: RequestCredentials =
    options.credentials ?? (isCrossOriginUrl(url) ? 'include' : 'same-origin')
  const csrfCtx: CsrfContext = {
    credentials,
    configUrl: options.csrfConfigUrl ?? defaultCsrfConfigUrl(url),
  }
  const authorization = new Headers(options.headers).get('Authorization')
  const hasBearerAuth = authorization !== null && /^bearer\s+/i.test(authorization.trim())
  // Pure Bearer requests are CSRF-exempt on the server (clean bearer
  // transport); never force a /config bootstrap on them. The exemption is the
  // SERVER's to grant, though: webx skips CSRF only for a clean PAT bearer with
  // no session cookie (platform/webx csrf.go/transport.go) — a request that
  // also carries cookies, or a bearer the server does not recognize as its
  // own credential, is still gated. If such a request comes back as a CSRF
  // rejection, the loop below overrides the implicit skip and retries once
  // WITH a token (an explicit skipCsrf stays authoritative).
  const skipBearer = !options.skipCsrf && hasBearerAuth
  const skipCsrf = options.skipCsrf === true || hasBearerAuth
  // Serialize the body once, before the send loop below: a retry must re-send
  // the exact same payload, and JSON.stringify output is a plain string that
  // is safely reusable.
  const requestBody = encodeRequestBody(options.body)

  // Workspace hydration gate: if the kit provider armed the gate, wait until
  // the header value is real before sending (prevents the header-less 400
  // first-open race described at the gate's declaration).
  await waitForWorkspaceGate()

  // At most two sends: a CSRF rejection on the first attempt self-heals by
  // re-bootstrapping a fresh masked token (the cached one goes stale when the
  // ploykit_csrf cookie expires, its HMAC is rejected, or the signing key
  // rotates and the server re-issues the cookie; two concurrent /config
  // responses for the same real token are both valid masked variants, so only
  // a cookie change invalidates an earlier token); anything else fails as
  // before.
  for (let attempt = 0; attempt < 2; attempt++) {
    // Resolve the token per attempt, inside the loop: a heal or workspace
    // gate wait between attempts can clear/replace the cached token, and a
    // write must never go out without its X-CSRF-Token header.
    let attemptCsrfToken: string | null = null
    // A Bearer-carrying write the server answered with a CSRF rejection is
    // not exempt after all (cookie-carrying or foreign bearer, see skipBearer):
    // the retry goes out with a bootstrapped token like any other write.
    const attemptSkipCsrf = skipCsrf && !(skipBearer && attempt > 0)
    if (isWrite && !attemptSkipCsrf) {
      attemptCsrfToken = await ensureCsrfToken(timeoutMs, csrfCtx)
    }
    const headers = new Headers(options.headers)
    if (requestBody.isJson && !headers.has('Content-Type')) {
      headers.set('Content-Type', 'application/json')
    }
    if (attemptCsrfToken) headers.set('X-CSRF-Token', attemptCsrfToken)
    const workspaceId = workspaceIdProvider()
    if (workspaceId && pathStartsWithApi(url)) headers.set('X-Workspace-Id', workspaceId)

    const timed = await fetchWithTimeout(
      url,
      {
        ...options,
        method,
        credentials,
        headers,
        body: requestBody.body,
      },
      timeoutMs,
    )
    const { response: res, readBody } = timed
    try {
      if (options.responseType === 'blob') {
        if (res.status === 204) return new Blob([]) as T
        if (!res.ok) {
          let body: ErrorEnvelope = {}
          try {
            body = (await readBody(() => res.json())) as ErrorEnvelope
          } catch (err) {
            if (isApiError(err)) throw err
          }
          if (typeof body?.error === 'string') {
            throw new ApiError(
              res.status,
              body.error,
              typeof body.message === 'string' ? body.message : FALLBACK_ERROR_MESSAGE,
              body.details,
              parseRetryAfter(res),
            )
          }
          throw new ApiError(res.status, 'E_MALFORMED_RESPONSE', `HTTP ${res.status} without error envelope`, undefined, parseRetryAfter(res))
        }
        try {
          return (await readBody(() => res.blob())) as T
        } catch (err) {
          if (isApiError(err)) throw err
          throw toTransportError(err)
        }
      }
      if (res.status === 204) return undefined as T
      let data: unknown
      try {
        data = await readBody(() => res.json())
      } catch (err) {
        if (isApiError(err)) throw err
        // 2xx without a JSON body is not an empty success: a login proxy or
        // an SPA fallback answering 200 HTML must not masquerade as data.
        throw new ApiError(res.status, 'E_MALFORMED_RESPONSE', `non-JSON response (${res.status})`, undefined, parseRetryAfter(res))
      }
      if (!res.ok) {
        const body = data as ErrorEnvelope
        if (isCsrfRejection(res.status, body)) {
          if (attempt === 0) {
            // Self-heal: drop the token this attempt used, re-bootstrap from
            // /config, and retry exactly once. Concurrent rejections share a
            // single clear+bootstrap cycle via healCsrf (single-flight).
            // Timeout/abort failures never reach this branch.
            await healCsrf(timeoutMs, csrfCtx, attemptCsrfToken)
            continue
          }
          // Still rejected with a freshly bootstrapped token: client-side
          // state alone cannot recover (e.g. a proxy keeps dropping the
          // ploykit_csrf cookie). Surface the error instead of reloading the
          // page — an automatic reload discards unsaved form state and loops
          // indefinitely on configuration faults such as origin mismatches.
        }
        if (typeof body?.error === 'string') {
          throw new ApiError(
            res.status,
            body.error,
            typeof body.message === 'string' ? body.message : FALLBACK_ERROR_MESSAGE,
            body.details,
            parseRetryAfter(res),
          )
        }
        throw new ApiError(res.status, 'E_MALFORMED_RESPONSE', `HTTP ${res.status} without error envelope`, undefined, parseRetryAfter(res))
      }
      maybeRefreshCsrf(data)
      return data as T
    } finally {
      timed.dispose()
    }
  }
  // Unreachable: attempt 0 either returns, throws, or continues, and the
  // attempt-1 iteration never continues (the retry branch requires
  // attempt === 0). Present only so the compiler sees a definite exit.
  throw new Error('unreachable')
}

// Type-level linkage from the generated OpenAPI contract (`paths`): a known
// path + method yields its 2xx JSON response body, so `api.get('/api/...')`
// needs no hand-written generic; an explicit `<T>` remains the escape hatch
// for non-contract paths and custom envelopes.
type JsonMedia<T> = T extends { content: { 'application/json': infer B } } ? B : never

type OperationAt<P extends keyof paths, M extends string> = M extends keyof paths[P]
  ? Exclude<paths[P][M & keyof paths[P]], undefined | never>
  : never

type SuccessResponseBody<Op> = Op extends { responses: infer R }
  ? {
      [K in keyof R]: K extends number
        ? `${K}` extends `2${string}`
          ? JsonMedia<R[K]>
          : never
        : K extends `2${string}`
          ? JsonMedia<R[K]>
          : never
    }[keyof R]
  : never

type ResponseForPath<P extends string, M extends string> = P extends keyof paths
  ? [OperationAt<P, M>] extends [never]
    ? unknown
    : [SuccessResponseBody<OperationAt<P, M>>] extends [never]
      ? void
      : SuccessResponseBody<OperationAt<P, M>>
  : unknown

export type ApiRequestOptions = Omit<ApiFetchOptions, 'method' | 'body'>

// Overloads rather than a conditional return type: callers that pass an
// explicit `<T>` (including generic wrappers such as `useApi`'s
// `api.get<T>(path)`) must see their T returned unchanged, while calls without
// a type argument infer the 2xx JSON body from the contract path.
function apiGet<P extends keyof paths>(path: P, options?: ApiRequestOptions): Promise<ResponseForPath<P, 'get'>>
function apiGet<T>(path: string, options?: ApiRequestOptions): Promise<T>
function apiGet(path: string, options?: ApiRequestOptions): Promise<unknown> {
  return apiFetch<unknown>(path, options)
}

function apiPost<P extends keyof paths>(
  path: P,
  body?: unknown,
  options?: ApiRequestOptions,
): Promise<ResponseForPath<P, 'post'>>
function apiPost<T>(path: string, body?: unknown, options?: ApiRequestOptions): Promise<T>
function apiPost(path: string, body?: unknown, options?: ApiRequestOptions): Promise<unknown> {
  return apiFetch<unknown>(path, { ...options, method: 'POST', body })
}

function apiPut<P extends keyof paths>(
  path: P,
  body?: unknown,
  options?: ApiRequestOptions,
): Promise<ResponseForPath<P, 'put'>>
function apiPut<T>(path: string, body?: unknown, options?: ApiRequestOptions): Promise<T>
function apiPut(path: string, body?: unknown, options?: ApiRequestOptions): Promise<unknown> {
  return apiFetch<unknown>(path, { ...options, method: 'PUT', body })
}

function apiPatch<P extends keyof paths>(
  path: P,
  body?: unknown,
  options?: ApiRequestOptions,
): Promise<ResponseForPath<P, 'patch'>>
function apiPatch<T>(path: string, body?: unknown, options?: ApiRequestOptions): Promise<T>
function apiPatch(path: string, body?: unknown, options?: ApiRequestOptions): Promise<unknown> {
  return apiFetch<unknown>(path, { ...options, method: 'PATCH', body })
}

function apiDelete<P extends keyof paths>(
  path: P,
  body?: unknown,
  options?: ApiRequestOptions,
): Promise<ResponseForPath<P, 'delete'>>
function apiDelete<T>(path: string, body?: unknown, options?: ApiRequestOptions): Promise<T>
function apiDelete(path: string, body?: unknown, options?: ApiRequestOptions): Promise<unknown> {
  return apiFetch<unknown>(path, { ...options, method: 'DELETE', body })
}

export const api = {
  get: apiGet,
  post: apiPost,
  put: apiPut,
  patch: apiPatch,
  delete: apiDelete,
}

export function __resetApiForTests(): void {
  csrfToken = null
  csrfBootstrap = null
  csrfHeal = null
  workspaceIdProvider = () => null
  providerGate = null
  providerGateResolve = null
}
