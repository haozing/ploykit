
import { apiFetch, type ApiFetchOptions } from '@ploykit/client'
import type { SiteConfig } from '@ploykit/hooks'

/**
 * Shared front-end Turnstile wiring layer (the component lives in auth/TurnstileWidget.tsx).
 *
 * Header injection note: @ploykit/client's `api.post(path, body)` does not accept custom headers,
 * while its underlying `apiFetch(path, options)` supports headers natively (all plumbing -- CSRF /
 * timeouts / workspace header -- is preserved). This function is the single implementation of
 * "POST with a Turnstile header", shared by the three auth forms (register / forgot password /
 * sign-in code send) so the three do not hand-assemble header strings and drift apart.
 */

/** Request header read by the server webx Turnstile middleware (the contract set in design doc §2.1). */
export const TURNSTILE_TOKEN_HEADER = 'X-Turnstile-Token'

/**
 * Extract the effective Turnstile site key from the public /config data.
 * Empty string / whitespace-only counts as not configured (returns null) -- same trim-to-empty
 * semantics as the GA4 batch's ga4_measurement_id.
 */
export function turnstileSiteKey(cfg: SiteConfig | undefined): string | null {
  const key = cfg?.turnstile_site_key?.trim()
  return key ? key : null
}

/**
 * Send a POST optionally carrying a Turnstile token.
 * With an empty token it behaves exactly like `api.post(path, body)` (products without a site key see
 * zero difference); with a non-empty token it attaches the X-Turnstile-Token header.
 */
export async function postTurnstileProtected<T>(
  path: string,
  body: unknown,
  token: string | null,
): Promise<T> {
  const options: ApiFetchOptions = { method: 'POST', body }
  if (token) options.headers = { [TURNSTILE_TOKEN_HEADER]: token }
  return apiFetch<T>(path, options)
}
